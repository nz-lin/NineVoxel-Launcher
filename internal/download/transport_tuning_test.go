package download

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/source"
)

func TestTransportReportsLargeBodyProgress(t *testing.T) {
	body := strings.Repeat("x", int(transferProgressReportInterval)+transferCopyBufferSize*2+1)
	roundTripper := &stubRoundTripper{fn: func(*http.Request) (*http.Response, error) {
		return stubResponse(200, body, int64(len(body)), nil), nil
	}}
	transport := newTestTransport(roundTripper, &fakeStagingSink{}, nil)
	var reports []int64
	task := Task{
		SourceURI: officialLibraryURL, ExpectedSize: int64(len(body)),
		onProgress: func(downloaded int64) { reports = append(reports, downloaded) },
	}
	result := transport.Transfer(context.Background(), task)
	if result.Err != nil || result.Downloaded != int64(len(body)) {
		t.Fatalf("大响应传输失败: result=%+v", result)
	}
	if len(reports) < 2 || reports[0] < transferProgressReportInterval || reports[len(reports)-1] != int64(len(body)) {
		t.Fatalf("应在约 1MiB 边界及完成时报告累计进度，实际 %v", reports)
	}
	for index := 1; index < len(reports); index++ {
		if reports[index] <= reports[index-1] {
			t.Fatalf("进度必须严格递增: %v", reports)
		}
	}
}

func TestMirrorFailureCoolsDownThenRetries(t *testing.T) {
	now := time.Unix(1000, 0)
	selector := source.NewSelector(source.SelectorOptions{
		ModeProvider:    func() source.Mode { return source.ModeBMCLAPI },
		Now:             func() time.Time { return now },
		BMCLAPIInterval: -1,
	})
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == defaultMirrorHost {
			return stubResponse(503, "", 0, nil), nil
		}
		return stubResponse(200, strings.Repeat("o", 20), 20, nil), nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper: roundTripper, Registry: NewSourceRegistry(true),
		Selector: selector,
		Sink:     &fakeStagingSink{}, Now: func() time.Time { return now },
	})
	task := Task{SourceURI: officialLibraryURL, ExpectedSize: 20}
	if result := transport.Transfer(context.Background(), task); result.Err != nil {
		t.Fatalf("首次镜像失败后应回退官方: %v", result.Err)
	}
	if got := roundTripper.count(); got != 2 {
		t.Fatalf("首次应尝试镜像与官方，共2次请求，实际 %d", got)
	}

	// 冷却期内后续文件直接优先官方，不再每个文件先撞一次坏镜像。
	if result := transport.Transfer(context.Background(), task); result.Err != nil {
		t.Fatalf("冷却期官方传输失败: %v", result.Err)
	}
	if got := roundTripper.count(); got != 3 || roundTripper.request(2).URL.Hostname() != "libraries.minecraft.net" {
		t.Fatalf("冷却期内应直接请求官方，实际请求数=%d 最后一次=%s", got, roundTripper.request(got-1).URL.Hostname())
	}

	now = now.Add(2*time.Minute + time.Second)
	if result := transport.Transfer(context.Background(), task); result.Err != nil {
		t.Fatalf("冷却结束后重试镜像、回退官方应成功: %v", result.Err)
	}
	if got := roundTripper.count(); got != 5 || roundTripper.request(3).URL.Hostname() != defaultMirrorHost {
		t.Fatalf("冷却结束后应重新给镜像机会，实际请求数=%d", got)
	}
}

func TestMirrorSuccessClearsCooldown(t *testing.T) {
	now := time.Unix(2000, 0)
	selector := source.NewSelector(source.SelectorOptions{
		ModeProvider:    func() source.Mode { return source.ModeBMCLAPI },
		Now:             func() time.Time { return now },
		BMCLAPIInterval: -1,
	})
	locations := []source.Location{
		{URL: "https://" + defaultMirrorHost + "/x", Provider: source.ProviderBMCLAPI},
		{URL: "https://libraries.minecraft.net/x", Provider: source.ProviderOfficial},
	}
	selector.MarkFailure(source.ProviderBMCLAPI, source.CategoryFile, 0)
	ordered := selector.Order(locations, source.CategoryFile)
	if got := ordered[0].Provider; got != source.ProviderOfficial {
		t.Fatalf("冷却期应把镜像置后，实际首项 %s", got)
	}
	selector.MarkSuccess(source.ProviderBMCLAPI, source.CategoryFile)
	ordered = selector.Order(locations, source.CategoryFile)
	if got := ordered[0].Provider; got != source.ProviderBMCLAPI {
		t.Fatalf("恢复健康后应恢复镜像优先，实际首项 %s", got)
	}
}
