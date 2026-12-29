package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"example.com/ninevoxel/launcher/internal/logging"
)

// runtimeHTTPUserAgent 是运行时来源请求使用的应用标识。
//
// 使用启动器自己的标识，避免 Go 默认 User-Agent 被上游按机器人策略拦截。
const runtimeHTTPUserAgent = "NineVoxel-Launcher"

// validateHTTPSHost 校验地址是 HTTPS 且 host 与允许值完全一致。
func validateHTTPSHost(rawURL, allowedHost string) *AppError {
	parsed, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil || parsed == nil {
		return newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceRequestFailed)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceNotHTTPS)
	}
	if !strings.EqualFold(parsed.Hostname(), allowedHost) {
		return newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceHostNotAllowed)
	}
	return nil
}

// fetchSourceDocument 发起一次受限的 JSON GET 请求并返回响应体。
//
// 限制：https + 单一 host、响应体上限、非 200 明确失败、404 不重试。
func fetchSourceDocument(
	ctx context.Context,
	client *http.Client,
	rawURL, allowedHost, logMessage string,
	maxBytes int64,
) ([]byte, *AppError) {
	if appErr := validateHTTPSHost(rawURL, allowedHost); appErr != nil {
		return nil, appErr
	}
	request, buildErr := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if buildErr != nil {
		return nil, newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceRequestFailed)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", runtimeHTTPUserAgent)
	response, doErr := client.Do(request)
	if doErr != nil {
		if ctx.Err() != nil {
			return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceTimeout, true)
		}
		var redirectErr *sourceRedirectError
		if errors.As(doErr, &redirectErr) {
			return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceRedirectRejected, false)
		}
		runtimeLog().Warn(logMessage, logging.Fields{
			Event:     "runtime.source.fetch_failed",
			ErrorCode: ErrorCodeRuntimeSource,
		})
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode == http.StatusNotFound {
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceNotFound, false)
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	if response.StatusCode != http.StatusOK {
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceStatusFailed, false)
	}

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if readErr != nil {
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	if int64(len(body)) > maxBytes {
		return nil, newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceTooLarge, false)
	}
	return body, nil
}
