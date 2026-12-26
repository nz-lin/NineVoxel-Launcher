package content

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/httpclient"
	"example.com/ninevoxel/launcher/internal/logging"
)

// 本文件承载 Modrinth 请求失败的真实归因。
//
// 旧实现把所有传输错误都折叠成「无法连接 Modrinth，请检查网络或代理设置」，
// 既无法区分代理 HTTP/2 卡顿、TLS 失败、响应体不是 JSON 还是字段结构变化，
// 也无法在验收时对照 curl 成功定位应用侧差异。现在每次失败都会记录：
// 实际 URL、方法、状态码、Content-Type、响应前 2KB、JSON 解码错误、代理、
// HTTP 协议、TLS 错误、超时阶段，以及 facets/query 参数。

// contentLog 是内容服务的结构化日志入口。
var contentLog = logging.Default.WithComponent("content")

// apiRequestTimeout 返回本次 Modrinth API 单次尝试的超时；测试可注入更短值。
func (s *Service) apiRequestTimeout() time.Duration {
	if s.apiTimeout > 0 {
		return s.apiTimeout
	}
	return contentAPITimeout
}

// modrinthRequestDiagnostic 是一次 Modrinth API 请求失败时的完整诊断。
type modrinthRequestDiagnostic struct {
	Time             string `json:"time"`
	URL              string `json:"url"`
	Method           string `json:"method"`
	Attempt          int    `json:"attempt"`
	Proxy            string `json:"proxy"`
	Transport        string `json:"transport"`
	Protocol         string `json:"protocol,omitempty"`
	Status           int    `json:"status,omitempty"`
	ContentType      string `json:"contentType,omitempty"`
	BodyPrefix       string `json:"bodyPrefix,omitempty"`
	BodyTruncated    bool   `json:"bodyTruncated,omitempty"`
	DecodeError      string `json:"decodeError,omitempty"`
	TLSError         string `json:"tlsError,omitempty"`
	ErrorStage       string `json:"errorStage"`
	Timeout          bool   `json:"timeout"`
	TimeoutStage     string `json:"timeoutStage,omitempty"`
	Error            string `json:"error,omitempty"`
	FallbackToHTTP11 bool   `json:"fallbackToHttp11,omitempty"`
	Query            string `json:"query,omitempty"`
	Facets           string `json:"facets,omitempty"`
	Index            string `json:"index,omitempty"`
	RetryAfter       string `json:"retryAfter,omitempty"`
	DiagnosticFile   string `json:"diagnosticFile,omitempty"`
}

// apiBodyPrefixLimit 是诊断里保留的响应体前缀大小（2 KiB）。
const apiBodyPrefixLimit = 2 << 10

// newModrinthDiagnostic 构造带请求上下文的诊断（URL、方法、代理、query 参数）。
func newModrinthDiagnostic(fullURL string, query url.Values, attempt int) modrinthRequestDiagnostic {
	diagnostic := modrinthRequestDiagnostic{
		Time:    time.Now().Format(time.RFC3339Nano),
		URL:     fullURL,
		Method:  http.MethodGet,
		Attempt: attempt,
		Proxy:   "direct",
		Query:   strings.TrimSpace(query.Get("query")),
		Facets:  query.Get("facets"),
		Index:   query.Get("index"),
	}
	return diagnostic
}

// transportDescription 描述实际使用的传输层（默认路径强制 HTTP/1.1）。
func transportDescription(client *http.Client) string {
	if client == nil {
		return "unknown"
	}
	var transport *http.Transport
	switch value := client.Transport.(type) {
	case nil:
		return "http.DefaultTransport"
	case *http.Transport:
		transport = value
	default:
		return "custom RoundTripper"
	}
	if transport.TLSNextProto != nil {
		return "HTTP/1.1（已禁用 HTTP/2 升级）"
	}
	if transport.ForceAttemptHTTP2 {
		return "HTTP/2 自动升级（ForceAttemptHTTP2）"
	}
	return "默认传输"
}

// clientAllowsHTTP2 判断该客户端是否可能协商 HTTP/2（用于决定是否需要降级重试）。
func clientAllowsHTTP2(client *http.Client) bool {
	if client == nil {
		return false
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok {
		return false
	}
	// UseHTTP11 会写入非 nil 的 TLSNextProto 关闭自动 HTTP/2。
	if transport.TLSNextProto != nil {
		return false
	}
	return true
}

// isTransportErrorStage 判断诊断阶段是否属于传输层失败（而非 HTTP 状态码/解码）。
func isTransportErrorStage(stage string) bool {
	switch stage {
	case "", "HTTP 状态码", "JSON 解码", "构造请求":
		return false
	default:
		return true
	}
}

// defaultHTTP11FallbackClient 克隆客户端并强制 HTTP/1.1，作为 HTTP/2 异常的自动降级。
//
// 自定义 RoundTripper（测试注入或特殊认证）无法安全克隆，返回 false，由调用方
// 给出明确的 HTTP/2 错误而不是静默降级。
func defaultHTTP11FallbackClient(base *http.Client) (*http.Client, bool) {
	if base == nil {
		return nil, false
	}
	transport, ok := base.Transport.(*http.Transport)
	if !ok {
		return nil, false
	}
	clone := httpclient.UseHTTP11(transport.Clone())
	fallback := *base
	fallback.Transport = clone
	return &fallback, true
}

// buildHTTP11FallbackClient 是降级客户端的注入点，测试可以替换验证自动 fallback。
var buildHTTP11FallbackClient = defaultHTTP11FallbackClient

// isHTTP2Anomaly 判断传输错误是否具有 HTTP/2 异常特征。
func isHTTP2Anomaly(err error) bool {
	if err == nil {
		return false
	}
	return isHTTP2AnomalyText(err.Error())
}

// isHTTP2AnomalyText 判断错误文本是否具有 HTTP/2 异常特征。
func isHTTP2AnomalyText(text string) bool {
	text = strings.ToLower(text)
	for _, marker := range []string{
		"http2", "http/2", "goaway", "stream error", "frame too large",
		"protocol error", "received rst_stream",
	} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// proxyLabel 返回脱敏后的代理标识（scheme://host:port）。
func proxyLabel(proxyURL *url.URL) string {
	if proxyURL == nil {
		return "direct"
	}
	copied := *proxyURL
	copied.User = nil
	return copied.String()
}

// resolveRequestProxy 在发送前调用传输层的 Proxy 函数，得到本次请求实际选用的代理。
func resolveRequestProxy(client *http.Client, request *http.Request) string {
	if client == nil {
		return "direct"
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy == nil {
		return "direct"
	}
	proxyURL, err := transport.Proxy(request)
	if err != nil {
		return "proxy-resolve-error: " + err.Error()
	}
	return proxyLabel(proxyURL)
}

// classifyAPIRequestError 把传输层错误归类到具体阶段，并识别 TLS 与超时。
func classifyAPIRequestError(err error, requestCtx context.Context, viaProxy bool) (stage, tlsText string, timedOut bool) {
	if err == nil {
		return "", "", false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(requestCtx.Err(), context.DeadlineExceeded) {
		return "等待响应（超时）", "", true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		timedOut = true
	}

	var certVerify *tls.CertificateVerificationError
	var unknownAuthority x509.UnknownAuthorityError
	var hostnameErr x509.HostnameError
	var certInvalid x509.CertificateInvalidError
	var recordHeader tls.RecordHeaderError
	if errors.As(err, &certVerify) || errors.As(err, &unknownAuthority) || errors.As(err, &hostnameErr) || errors.As(err, &certInvalid) || errors.As(err, &recordHeader) {
		return "TLS 握手", err.Error(), timedOut
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "DNS 解析", "", timedOut
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) {
		if opErr.Op == "dial" {
			if viaProxy {
				return "代理连接（dial）", "", timedOut
			}
			return "建立连接（dial）", "", timedOut
		}
		if opErr.Op == "proxyconnect" {
			return "代理 CONNECT", "", timedOut
		}
	}
	lower := strings.ToLower(err.Error())
	if strings.Contains(lower, "tls") || strings.Contains(lower, "x509") || strings.Contains(lower, "handshake") || strings.Contains(lower, "certificate") {
		return "TLS 握手", err.Error(), timedOut
	}
	if strings.Contains(lower, "proxyconnect") || strings.Contains(lower, "proxy connect") {
		return "代理 CONNECT", "", timedOut
	}
	if timedOut || strings.Contains(lower, "timeout") || strings.Contains(lower, "deadline exceeded") {
		stage = "等待响应（超时）"
		if viaProxy {
			stage += "，经代理"
		}
		return stage, "", true
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		lowerOp := strings.ToLower(urlErr.Op)
		if strings.Contains(lowerOp, "proxyconnect") {
			return "代理 CONNECT", "", timedOut
		}
		if strings.Contains(lowerOp, "dial") {
			if viaProxy {
				return "代理连接（dial）", "", timedOut
			}
			return "建立连接（dial）", "", timedOut
		}
		if strings.Contains(lowerOp, "read") || strings.Contains(lowerOp, "write") {
			if viaProxy {
				return "代理响应（" + urlErr.Op + "）", "", timedOut
			}
			return "读写响应（" + urlErr.Op + "）", "", timedOut
		}
	}
	if strings.Contains(lower, "connection reset") || strings.Contains(lower, "eof") {
		if viaProxy {
			return "代理连接被重置/提前关闭", "", timedOut
		}
		return "连接被重置/提前关闭", "", timedOut
	}
	if viaProxy {
		return "经代理发送请求", "", timedOut
	}
	return "发送请求", "", timedOut
}

// truncateBodyPrefix 截取响应体前 2KB（按字节，UTF-8 安全由调用方清理）。
func truncateBodyPrefix(body []byte) (string, bool) {
	if len(body) <= apiBodyPrefixLimit {
		return string(body), false
	}
	return string(body[:apiBodyPrefixLimit]), true
}

// writeModrinthDiagnostic 把完整诊断落到 <dataRoot>/logs 下。
//
// 返回相对数据根的路径；写入失败返回空字符串（不影响错误返回）。
func (s *Service) writeModrinthDiagnostic(diagnostic modrinthRequestDiagnostic) string {
	root := strings.TrimSpace(s.root)
	if root == "" {
		// 生产装配的 Service 不预置 root：首次失败时才解析数据根，与实例服务一致。
		resolved, err := s.dataRoot()
		if err != nil || strings.TrimSpace(resolved) == "" {
			return ""
		}
		root = resolved
	}
	logsDir := filepath.Join(root, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return ""
	}
	name := fmt.Sprintf("modrinth-request-%s.json", time.Now().Format("20060102-150405.000000000"))
	absolute := filepath.Join(logsDir, name)
	// 文件里也记录自身的相对路径，便于用户把日志片段与完整诊断对应起来。
	diagnostic.DiagnosticFile = "logs/" + name
	encoded, err := json.MarshalIndent(diagnostic, "", "  ")
	if err != nil {
		return ""
	}
	if err := os.WriteFile(absolute, encoded, 0o644); err != nil {
		return ""
	}
	return diagnostic.DiagnosticFile
}

// logModrinthDiagnostic 把关键字段写入结构化日志（脱敏由日志模块统一执行）。
func logModrinthDiagnostic(diagnostic modrinthRequestDiagnostic, retryable bool) {
	safePrefix := logging.Redact(diagnostic.BodyPrefix)
	if len([]rune(safePrefix)) > 400 {
		safePrefix = string([]rune(safePrefix)[:400]) + "…"
	}
	contentLog.Warn("Modrinth API 请求失败", logging.Fields{
		Event:     "content.modrinth.request.failed",
		ErrorCode: "CONTENT_NETWORK_001",
		Attributes: map[string]string{
			"url":            diagnostic.URL,
			"method":         diagnostic.Method,
			"attempt":        fmt.Sprintf("%d", diagnostic.Attempt),
			"proxy":          diagnostic.Proxy,
			"transport":      diagnostic.Transport,
			"protocol":       diagnostic.Protocol,
			"status":         fmt.Sprintf("%d", diagnostic.Status),
			"contentType":    diagnostic.ContentType,
			"bodyPrefix":     safePrefix,
			"decodeError":    diagnostic.DecodeError,
			"tlsError":       diagnostic.TLSError,
			"errorStage":     diagnostic.ErrorStage,
			"timeout":        fmt.Sprintf("%t", diagnostic.Timeout),
			"fallback":       fmt.Sprintf("%t", diagnostic.FallbackToHTTP11),
			"query":          diagnostic.Query,
			"facets":         diagnostic.Facets,
			"index":          diagnostic.Index,
			"retryable":      fmt.Sprintf("%t", retryable),
			"diagnosticFile": diagnostic.DiagnosticFile,
		},
	})
}

// cleanupBodyExcerpt 把响应片段压成单行可读文本，供错误文案使用。
func cleanupBodyExcerpt(value string) string {
	cleaned := strings.Join(strings.Fields(value), " ")
	return truncateRunes(cleaned, 240)
}

// modrinthDiagnosticMessage 生成面向用户的具体错误文案。
func modrinthDiagnosticMessage(diagnostic modrinthRequestDiagnostic) string {
	context := fmt.Sprintf("GET %s；代理: %s；协议: %s；传输: %s",
		diagnostic.URL, diagnostic.Proxy, emptyAs(diagnostic.Protocol, "未收到响应"), diagnostic.Transport)
	switch {
	case diagnostic.DecodeError != "":
		return fmt.Sprintf("查询 Modrinth 失败：HTTP %d 响应无法解析为 JSON（解码错误: %s；Content-Type: %s；响应前 2KB: %s；%s）",
			diagnostic.Status, diagnostic.DecodeError, emptyAs(diagnostic.ContentType, "（空）"),
			cleanupBodyExcerpt(diagnostic.BodyPrefix), context)
	case diagnostic.Status != 0 && diagnostic.Status != http.StatusOK:
		detail := modrinthStatusDetail(diagnostic.BodyPrefix)
		if detail != "" {
			return fmt.Sprintf("查询 Modrinth 失败：HTTP %d %s（%s）", diagnostic.Status, emptyAs(strings.TrimSpace(detail), http.StatusText(diagnostic.Status)), context)
		}
		return fmt.Sprintf("查询 Modrinth 失败：HTTP %d（%s）", diagnostic.Status, context)
	case diagnostic.Timeout:
		return fmt.Sprintf("查询 Modrinth 超时：阶段=%s；%s；%s",
			emptyAs(diagnostic.ErrorStage, diagnostic.TimeoutStage), context, emptyAs(diagnostic.Error, "未返回响应"))
	case diagnostic.TLSError != "":
		return fmt.Sprintf("查询 Modrinth 失败：TLS 错误（阶段=%s；%s；%s；TLS: %s）",
			diagnostic.ErrorStage, context, diagnostic.Error, truncateRunes(diagnostic.TLSError, 260))
	case isHTTP2AnomalyText(diagnostic.Error) || diagnostic.FallbackToHTTP11:
		return fmt.Sprintf("查询 Modrinth 失败：HTTP/2 异常（阶段=%s；%s；%s；已尝试 HTTP/1.1 fallback）",
			diagnostic.ErrorStage, context, emptyAs(diagnostic.Error, "无底层错误"))
	default:
		return fmt.Sprintf("查询 Modrinth 失败：阶段=%s；%s；%s",
			emptyAs(diagnostic.ErrorStage, "未知阶段"), context, emptyAs(diagnostic.Error, "无底层错误"))
	}
}

// emptyAs 在值为空时使用兜底文本。
func emptyAs(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// modrinthStatusDetail 从非 200 响应体提取可读描述（JSON error/description 或纯文本前缀）。
func modrinthStatusDetail(body string) string {
	var apiErr modrinthError
	if json.Unmarshal([]byte(body), &apiErr) == nil {
		detail := strings.TrimSpace(apiErr.Description)
		if detail == "" {
			detail = strings.TrimSpace(apiErr.Error)
		}
		if detail != "" {
			return detail
		}
	}
	return cleanupBodyExcerpt(body)
}

// modrinthAPIError 封装诊断与可读文案；Error() 即界面可见错误。
type modrinthAPIError struct {
	message string
	diag    modrinthRequestDiagnostic
}

func (e *modrinthAPIError) Error() string {
	if e == nil {
		return ""
	}
	message := e.message
	if e.diag.DiagnosticFile != "" {
		message += "；诊断: " + e.diag.DiagnosticFile
	}
	return message
}

// readLimitedBody 读取响应体并保留前 2KB 诊断前缀。
func readLimitedBody(reader io.Reader, limit int64) ([]byte, string, bool, error) {
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if int64(len(body)) > limit {
		return nil, "", false, errors.New("响应体超过上限")
	}
	prefix, truncated := truncateBodyPrefix(body)
	return body, prefix, truncated, err
}
