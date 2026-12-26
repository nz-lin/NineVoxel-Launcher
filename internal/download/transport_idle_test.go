package download

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type blockingResponseBody struct {
	closed chan struct{}
}

func (b *blockingResponseBody) Read([]byte) (int, error) {
	<-b.closed
	return 0, io.ErrClosedPipe
}

func (b *blockingResponseBody) Close() error { return nil }

// TestTransferTimesOutAfterZeroByteStall 验证响应已返回 200 但响应体 0 字节
// 长时间无进展时会按空闲超时失败（可重试），不会无限等待。
func TestTransferTimesOutAfterZeroByteStall(t *testing.T) {
	oldIdle := transferIdleTimeout
	transferIdleTimeout = 120 * time.Millisecond
	t.Cleanup(func() { transferIdleTimeout = oldIdle })

	body := &blockingResponseBody{closed: make(chan struct{})}
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		go func() {
			<-request.Context().Done()
			close(body.closed)
		}()
		return &http.Response{
			StatusCode: http.StatusOK, ContentLength: 100, Body: body,
			Header: make(http.Header), Request: request,
		}, nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{RoundTripper: roundTripper, Sink: &fakeStagingSink{}})
	start := time.Now()
	result := transport.Transfer(context.Background(), Task{
		SourceURI:    "https://libraries.minecraft.net/com/example/stalled.jar",
		ExpectedSize: 100,
	})
	if result.Err == nil {
		t.Fatal("0 字节停滞应超时失败")
	}
	if !result.Retryable || result.ErrorCode != ErrorCodeNetwork {
		t.Fatalf("停滞超时应为可重试网络错误，实际 code=%s retryable=%v", result.ErrorCode, result.Retryable)
	}
	if result.Err == nil || !strings.Contains(result.Err.Error(), "超时") || strings.Contains(result.Err.Error(), messageCancelled) {
		t.Fatalf("超时原因不应报告为用户取消，实际 %v", result.Err)
	}
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("空闲超时未及时生效，耗时 %v", elapsed)
	}
}
