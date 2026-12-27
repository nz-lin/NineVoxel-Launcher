package content

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 本文件用本地 HTTP fixture 覆盖 Mod Hub 查询失败归因：
//   - 成功请求的 URL/method/query/facets/header 参数正确；
//   - 200 但非 JSON（代理劫持/门户页）给出 Content-Type + 响应前 2KB + 解码错误；
//   - 非 200 给出状态码与响应体描述，且不误报网络问题；
//   - 代理（带凭证）实际被使用，诊断中脱敏；
//   - 超时给出具体阶段；
//   - HTTP/2 异常自动切换 HTTP/1.1 重试，无法降级时给出明确错误。

type contentRoundTripFunc func(*http.Request) (*http.Response, error)

func (f contentRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func setTestHTTPClient(service *Service, client *http.Client) {
	service.clientMu.Lock()
	service.client = client
	service.clientMu.Unlock()
}

func TestHTTPClientConcurrentFirstUse(t *testing.T) {
	svc := &Service{}
	const workers = 64
	clients := make(chan *http.Client, workers)
	start := make(chan struct{})
	var ready sync.WaitGroup
	var wait sync.WaitGroup
	ready.Add(workers)
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			ready.Done()
			<-start
			clients <- svc.httpClient()
		}()
	}
	ready.Wait()
	close(start)
	wait.Wait()
	close(clients)

	var first *http.Client
	for client := range clients {
		if client == nil {
			t.Fatal("httpClient returned nil")
		}
		if first == nil {
			first = client
			continue
		}
		if client != first {
			t.Fatal("concurrent first calls returned different HTTP clients")
		}
	}
}

func diagnosticFiles(t *testing.T, root string) []modrinthRequestDiagnostic {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(root, "logs"))
	if err != nil {
		if os.IsNotExist(err) {
			return []modrinthRequestDiagnostic{}
		}
		t.Fatalf("读取诊断目录失败：%v", err)
	}
	result := make([]modrinthRequestDiagnostic, 0)
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), "modrinth-request-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(root, "logs", entry.Name()))
		if readErr != nil {
			t.Fatalf("读取诊断文件失败：%v", readErr)
		}
		var diagnostic modrinthRequestDiagnostic
		if unmarshalErr := json.Unmarshal(raw, &diagnostic); unmarshalErr != nil {
			t.Fatalf("诊断文件不是合法 JSON：%v", unmarshalErr)
		}
		result = append(result, diagnostic)
	}
	return result
}

func TestSearchProjectsLocalFixtureRequestParamsAndSuccess(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var mu sync.Mutex
	var seenMethod, seenPath, seenQuery, seenAccept, seenUserAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seenMethod, seenPath, seenQuery = r.Method, r.URL.Path, r.URL.RawQuery
		seenAccept, seenUserAgent = r.Header.Get("Accept"), r.Header.Get("User-Agent")
		mu.Unlock()
		writeJSONBody(t, w, modrinthSearchResponse{
			TotalHits: 1, Offset: 0, Limit: 20,
			Hits: []modrinthSearchHit{{
				ProjectID: "AANobbMI", Slug: "sodium", Title: "Sodium", Description: "Rendering engine",
				Author: "jellysquid3", ProjectType: "mod", Categories: []string{"fabric", "optimization"},
				Versions: []string{"1.21.1"}, Downloads: 270000000,
			}},
		})
	}))
	defer server.Close()

	svc := newService(fx.root, server.URL, server.Client())
	result, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium", Sort: "downloads"})
	if err != nil {
		t.Fatalf("本地 JSON fixture 查询应成功：%v", err)
	}
	if len(result.Hits) != 1 || result.Hits[0].ProjectID != "AANobbMI" || result.TotalHits != 1 {
		t.Fatalf("响应解码结果异常：%+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if seenMethod != http.MethodGet || seenPath != "/search" {
		t.Fatalf("请求 = %s %s，期望 GET /search", seenMethod, seenPath)
	}
	if seenAccept != "application/json" || !strings.Contains(seenUserAgent, "NineVoxelLauncher") {
		t.Fatalf("请求头异常：Accept=%q User-Agent=%q", seenAccept, seenUserAgent)
	}
	values, parseErr := url.ParseQuery(seenQuery)
	if parseErr != nil {
		t.Fatalf("query 无法解析：%v", parseErr)
	}
	if values.Get("query") != "Sodium" || values.Get("index") != "downloads" ||
		values.Get("limit") != "20" || values.Get("offset") != "0" {
		t.Fatalf("搜索参数异常：%s", seenQuery)
	}
	var facets [][]string
	if jsonErr := json.Unmarshal([]byte(values.Get("facets")), &facets); jsonErr != nil {
		t.Fatalf("facets 不是合法 JSON：%v (%s)", jsonErr, values.Get("facets"))
	}
	joined := values.Get("facets")
	for _, expected := range []string{"project_type:mod", "versions:1.21.1", "categories:fabric"} {
		if !strings.Contains(joined, expected) {
			t.Fatalf("facets 缺少 %q：%s", expected, joined)
		}
	}
	if files := diagnosticFiles(t, fx.root); len(files) != 0 {
		t.Fatalf("成功请求不应写失败诊断：%+v", files)
	}
}

func TestSearchProjectsHTML200DecodeErrorIsAttributed(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	html := "<html><head><title>Proxy Portal</title></head><body>" + strings.Repeat("blocked-by-proxy ", 180) + "END-MARKER</body></html>"
	if len(html) <= apiBodyPrefixLimit {
		t.Fatalf("fixture 应大于 2KB，实际 %d", len(html))
	}
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, html)
	}))
	defer server.Close()

	svc := newService(fx.root, server.URL, server.Client())
	_, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err == nil {
		t.Fatal("HTTP 200 的 HTML 页面必须报解码错误")
	}
	message := err.Error()
	for _, want := range []string{
		"HTTP 200", "无法解析为 JSON", "text/html", "响应前 2KB",
		"Proxy Portal", server.URL, "协议: HTTP/1.1",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("错误文案缺少 %q：%s", want, message)
		}
	}
	if strings.Contains(message, "END-MARKER") {
		t.Fatalf("错误文案只应包含前 2KB 片段，不应出现尾部标记：%s", message)
	}
	if strings.Contains(message, "[object Object]") || strings.Contains(message, "undefined") {
		t.Fatalf("错误文案出现不可读占位：%s", message)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("解码错误不应重试，实际请求 %d 次", got)
	}
	diagnostics := diagnosticFiles(t, fx.root)
	if len(diagnostics) != 1 {
		t.Fatalf("诊断文件数 = %d，期望 1", len(diagnostics))
	}
	diagnostic := diagnostics[0]
	if !strings.HasPrefix(diagnostic.URL, server.URL+"/search?") || !strings.Contains(diagnostic.URL, "query=Sodium") {
		t.Fatalf("诊断 URL 未记录实际请求：%s", diagnostic.URL)
	}
	if diagnostic.Method != http.MethodGet || diagnostic.Status != 200 || diagnostic.ContentType != "text/html; charset=utf-8" {
		t.Fatalf("诊断基本字段异常：%+v", diagnostic)
	}
	if !strings.HasPrefix(diagnostic.BodyPrefix, "<html>") || !diagnostic.BodyTruncated {
		t.Fatalf("诊断应保留响应前 2KB 并标记截断：truncated=%t len=%d", diagnostic.BodyTruncated, len(diagnostic.BodyPrefix))
	}
	if len(diagnostic.BodyPrefix) > apiBodyPrefixLimit {
		t.Fatalf("诊断 bodyPrefix 超过 2KB：%d", len(diagnostic.BodyPrefix))
	}
	if diagnostic.DecodeError == "" || diagnostic.ErrorStage != "JSON 解码" {
		t.Fatalf("诊断缺少解码错误：%+v", diagnostic)
	}
	if diagnostic.Protocol != "HTTP/1.1" || diagnostic.Proxy != "direct" || diagnostic.Transport == "" {
		t.Fatalf("诊断缺少协议/代理/传输信息：%+v", diagnostic)
	}
	if diagnostic.Query != "Sodium" || diagnostic.Facets == "" || diagnostic.Index == "" {
		t.Fatalf("诊断缺少查询参数：%+v", diagnostic)
	}
	if diagnostic.DiagnosticFile == "" {
		t.Fatalf("诊断应记录自身文件名：%+v", diagnostic)
	}
}

func TestSearchProjectsStatusErrorUsesBodyDetail(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"error":"forbidden","description":"Invalid User-Agent header"}`)
	}))
	defer server.Close()
	svc := newService(fx.root, server.URL, server.Client())
	_, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err == nil {
		t.Fatal("HTTP 403 必须返回错误")
	}
	message := err.Error()
	for _, want := range []string{"HTTP 403", "Invalid User-Agent header", "协议: HTTP/1.1", "/search"} {
		if !strings.Contains(message, want) {
			t.Fatalf("错误文案缺少 %q：%s", want, message)
		}
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("403 不应重试，实际 %d 次", got)
	}
	diagnostics := diagnosticFiles(t, fx.root)
	if len(diagnostics) != 1 || diagnostics[0].Status != 403 {
		t.Fatalf("403 诊断异常：%+v", diagnostics)
	}
}

func TestSearchProjectsUsesProxyAndRedactsCredentials(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var proxyHits int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&proxyHits, 1)
		if r.URL.Host != "api.modrinth.test" || r.URL.Path != "/v2/search" {
			t.Errorf("代理收到的目标异常：%s %s", r.Method, r.URL.String())
		}
		if r.Header.Get("Accept") != "application/json" {
			t.Errorf("代理请求缺少 Accept：%v", r.Header)
		}
		writeJSONBody(t, w, modrinthSearchResponse{TotalHits: 0})
	}))
	defer proxy.Close()
	proxyURL, parseErr := url.Parse(proxy.URL)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	proxyURL.User = url.UserPassword("proxy-user", "proxy-pass")
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL)}
	client := &http.Client{Transport: transport}
	svc := newService(fx.root, "http://api.modrinth.test/v2", client)

	result, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err != nil {
		t.Fatalf("经代理访问本地 fixture 应成功：%v", err)
	}
	if result.TotalHits != 0 {
		t.Fatalf("结果异常：%+v", result)
	}
	if atomic.LoadInt32(&proxyHits) != 1 {
		t.Fatalf("应用请求未经过代理：%d", proxyHits)
	}

	// 让代理返回 HTML，验证诊断里的代理标识脱敏、响应与 URL 仍然具体。
	htmlProxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html>proxy error page</html>")
	}))
	defer htmlProxy.Close()
	htmlProxyURL, _ := url.Parse(htmlProxy.URL)
	htmlProxyURL.User = url.UserPassword("proxy-user", "proxy-pass")
	svc2 := newService(fx.root, "http://api.modrinth.test/v2", &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(htmlProxyURL)}})
	_, err = svc2.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err == nil {
		t.Fatal("代理返回 HTML 应报解码错误")
	}
	message := err.Error()
	if strings.Contains(message, "proxy-pass") || strings.Contains(message, "proxy-user") {
		t.Fatalf("错误文案泄漏代理凭证：%s", message)
	}
	if !strings.Contains(message, strings.TrimPrefix(htmlProxy.URL, "http://")) {
		t.Fatalf("错误文案未包含实际代理主机：%s", message)
	}
	diagnostics := diagnosticFiles(t, fx.root)
	foundProxy := false
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Proxy, strings.TrimPrefix(htmlProxy.URL, "http://")) {
			foundProxy = true
			if strings.Contains(diagnostic.Proxy, "proxy-pass") || strings.Contains(diagnostic.Proxy, "proxy-user") {
				t.Fatalf("诊断文件泄漏代理凭证：%s", diagnostic.Proxy)
			}
			if diagnostic.Protocol != "HTTP/1.1" || diagnostic.Status != 200 {
				t.Fatalf("代理诊断协议/状态异常：%+v", diagnostic)
			}
		}
	}
	if !foundProxy {
		t.Fatalf("诊断未记录实际代理：%+v", diagnostics)
	}
}

func TestSearchProjectsTimeoutRecordsStage(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var requests int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
	}))
	defer server.Close()
	svc := newService(fx.root, server.URL, server.Client())
	svc.apiTimeout = 40 * time.Millisecond
	_, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err == nil {
		t.Fatal("超时请求必须返回错误")
	}
	message := err.Error()
	for _, want := range []string{"超时", "阶段=", "GET ", "协议: "} {
		if !strings.Contains(message, want) {
			t.Fatalf("超时文案缺少 %q：%s", want, message)
		}
	}
	diagnostics := diagnosticFiles(t, fx.root)
	if len(diagnostics) == 0 {
		t.Fatal("超时应写诊断")
	}
	foundTimeout := false
	for _, diagnostic := range diagnostics {
		if diagnostic.Timeout {
			foundTimeout = true
			if diagnostic.TimeoutStage == "" || diagnostic.ErrorStage == "" {
				t.Fatalf("超时诊断缺少阶段：%+v", diagnostic)
			}
		}
	}
	if !foundTimeout {
		t.Fatalf("没有 timeout=true 的诊断：%+v", diagnostics)
	}
	if got := atomic.LoadInt32(&requests); got == 0 {
		t.Fatal("本地 fixture 没有收到请求")
	}
}

func TestSearchProjectsAutoFallsBackToHTTP11OnHTTP2Anomaly(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.ProtoMajor != 1 {
			t.Errorf("fallback 请求应使用 HTTP/1.1，实际 %s", r.Proto)
		}
		writeJSONBody(t, w, modrinthSearchResponse{TotalHits: 1, Hits: []modrinthSearchHit{{ProjectID: "AANobbMI", Title: "Sodium"}}})
	}))
	defer server.Close()

	primary := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("net/http: HTTP/2 stream error: PROTOCOL_ERROR")
		},
	}}
	fallback := server.Client()
	original := buildHTTP11FallbackClient
	buildHTTP11FallbackClient = func(base *http.Client) (*http.Client, bool) {
		if base != primary {
			t.Errorf("fallback 应基于主客户端克隆：%p", base)
		}
		return fallback, true
	}
	t.Cleanup(func() { buildHTTP11FallbackClient = original })

	svc := newService(fx.root, server.URL, primary)
	result, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err != nil {
		t.Fatalf("HTTP/2 异常后应自动降级成功：%v", err)
	}
	if len(result.Hits) != 1 || result.Hits[0].ProjectID != "AANobbMI" {
		t.Fatalf("fallback 结果异常：%+v", result)
	}
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatalf("fallback 请求次数 = %d，期望 1", hits)
	}
	diagnostics := diagnosticFiles(t, fx.root)
	sawFallback := false
	sawOriginalError := false
	for _, diagnostic := range diagnostics {
		if diagnostic.FallbackToHTTP11 && diagnostic.ErrorStage == "fallback-ok" {
			sawFallback = true
		}
		if strings.Contains(strings.ToLower(diagnostic.Error), "http/2") {
			sawOriginalError = true
		}
	}
	if !sawFallback || !sawOriginalError {
		t.Fatalf("诊断应记录原始 HTTP/2 错误与 fallback 成功：%+v", diagnostics)
	}
}

func TestSearchProjectsHTTP2ErrorWithoutFallbackIsExplicit(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	client := &http.Client{Transport: contentRoundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("net/http: HTTP/2 stream error: COMPRESSION_ERROR")
	})}
	svc := newService(fx.root, "https://api.modrinth.test/v2", client)
	_, err := svc.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "mod", Query: "Sodium"})
	if err == nil {
		t.Fatal("HTTP/2 异常必须返回错误")
	}
	message := err.Error()
	if !strings.Contains(message, "HTTP/2") || !strings.Contains(message, "COMPRESSION_ERROR") {
		t.Fatalf("无法降级时必须给出明确 HTTP/2 错误：%s", message)
	}
	if strings.Contains(message, "请检查网络或代理设置") && !strings.Contains(message, "阶段=") {
		t.Fatalf("不应再退化成笼统的网络提示：%s", message)
	}
	diagnostics := diagnosticFiles(t, fx.root)
	if len(diagnostics) != 1 {
		t.Fatalf("诊断文件数 = %d，期望 1", len(diagnostics))
	}
	if diagnostics[0].Status != 0 || diagnostics[0].Error == "" || diagnostics[0].ErrorStage == "" {
		t.Fatalf("传输错误诊断不完整：%+v", diagnostics[0])
	}
}

func TestDefaultHTTP11FallbackDisablesHTTP2AndKeepsProxy(t *testing.T) {
	proxyURL, _ := url.Parse("http://127.0.0.1:7898")
	base := &http.Client{Transport: &http.Transport{
		ForceAttemptHTTP2: true,
		Proxy:             http.ProxyURL(proxyURL),
	}}
	fallback, ok := defaultHTTP11FallbackClient(base)
	if !ok || fallback == nil {
		t.Fatal("默认实现应能克隆 *http.Transport")
	}
	transport, ok := fallback.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("fallback Transport 类型异常：%T", fallback.Transport)
	}
	if transport.ForceAttemptHTTP2 {
		t.Fatal("fallback 仍允许 HTTP/2")
	}
	if transport.TLSNextProto == nil {
		t.Fatal("fallback 必须设置非 nil TLSNextProto 禁用 HTTP/2 升级")
	}
	if transport.Proxy == nil {
		t.Fatal("fallback 丢失了 Proxy 配置")
	}
	request, _ := http.NewRequest(http.MethodGet, "https://api.modrinth.com/v2/search", nil)
	selected, err := transport.Proxy(request)
	if err != nil || selected == nil || selected.String() != "http://127.0.0.1:7898" {
		t.Fatalf("fallback 代理配置异常：%v %v", selected, err)
	}
	// 自定义 RoundTripper 无法安全克隆，必须明确返回 false。
	if _, ok := defaultHTTP11FallbackClient(&http.Client{Transport: contentRoundTripFunc(func(*http.Request) (*http.Response, error) { return nil, nil })}); ok {
		t.Fatal("自定义 RoundTripper 不应被假装可克隆")
	}
}
