package runtime

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// 本文件是动态镜像源与下载前探测/测速的单元测试。
//
// 所有 HTTP 交互都交给注入的假 RoundTripper / 假探测函数，不访问真实网络。

// TestAdoptiumMirrorRegistryURLs 验证三家镜像的 URL 模板、host 与非法入参拒绝。
func TestAdoptiumMirrorRegistryURLs(t *testing.T) {
	release := &AdoptiumRelease{
		Major:    25,
		OS:       "windows",
		Arch:     "x64",
		FileName: "OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
	}
	wantURLs := map[string]string{
		"tuna": "https://mirrors.tuna.tsinghua.edu.cn/Adoptium/25/jdk/x64/windows/OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
		"nju":  "https://mirrors.nju.edu.cn/adoptium/25/jdk/x64/windows/OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
		"ustc": "https://mirrors.ustc.edu.cn/adoptium/releases/temurin25-binaries/LatestRelease/OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
	}
	if len(adoptiumMirrorRegistry) != len(wantURLs) {
		t.Fatalf("镜像注册表数量 = %d，期望 %d", len(adoptiumMirrorRegistry), len(wantURLs))
	}
	for _, mirror := range adoptiumMirrorRegistry {
		mirror := mirror
		t.Run(mirror.ID, func(t *testing.T) {
			if mirror.Name == "" {
				t.Error("镜像 Name 不能为空")
			}
			if adoptiumDownloadHosts[strings.ToLower(mirror.Host)] != true {
				t.Errorf("镜像 host %q 未进入下载白名单", mirror.Host)
			}
			rawURL, appErr := mirror.BuildURL(release)
			if appErr != nil {
				t.Fatalf("生成镜像地址失败: %v", appErr)
			}
			if want := wantURLs[mirror.ID]; rawURL != want {
				t.Errorf("镜像地址 = %q，期望 %q", rawURL, want)
			}
			if appErr := validateAdoptiumDownloadURL(rawURL); appErr != nil {
				t.Errorf("注册表生成的地址应通过白名单校验: %v", appErr)
			}
			if host := downloadHostOfURL(rawURL); host != mirror.Host {
				t.Errorf("镜像地址 host = %q，期望 %q", host, mirror.Host)
			}
		})
	}

	// USTC 模板只依赖大版本与文件名，不按 arch/os 分目录；
	// 即使同一版本换平台，路径也应保持一致。
	ustc := adoptiumUSTCMirrorURL
	linuxRelease := &AdoptiumRelease{
		Major:    25,
		OS:       "linux",
		Arch:     "aarch64",
		FileName: "OpenJDK25U-jdk_aarch64_linux_hotspot_25.0.5_1.tar.gz",
	}
	ustcURL, appErr := ustc(linuxRelease)
	if appErr != nil {
		t.Fatalf("生成 USTC 地址失败: %v", appErr)
	}
	if !strings.Contains(ustcURL, "/temurin25-binaries/LatestRelease/") || strings.Contains(ustcURL, "/jdk/") {
		t.Errorf("USTC 特殊路径异常: %q", ustcURL)
	}

	// 非法文件名 / 非法大版本 / nil release 必须拒绝。
	for _, bad := range []*AdoptiumRelease{
		nil,
		{Major: 25, FileName: "../evil.zip"},
		{Major: 25, FileName: "a/b.zip"},
		{Major: 25, FileName: "a\\b.zip"},
		{Major: 25, FileName: ""},
	} {
		if _, appErr := adoptiumUSTCMirrorURL(bad); appErr == nil {
			t.Errorf("USTC 模板应拒绝非法 release %+v", bad)
		}
	}
	if _, appErr := adoptiumUSTCMirrorURL(&AdoptiumRelease{Major: 0, FileName: "a.zip"}); appErr == nil {
		t.Error("USTC 模板应拒绝非法大版本")
	}
	if _, appErr := adoptiumMirrorRegistry[0].BuildURL(&AdoptiumRelease{Major: 0, Arch: "x64", OS: "windows", FileName: "a.zip"}); appErr == nil {
		t.Error("路径型镜像应拒绝非法大版本")
	}
}

// TestAdoptiumDownloadHostWhitelist 验证所有镜像 host 被允许，任意其它来源被拒绝。
func TestAdoptiumDownloadHostWhitelist(t *testing.T) {
	allowed := make([]string, 0, len(adoptiumMirrorRegistry)+3)
	for _, mirror := range adoptiumMirrorRegistry {
		allowed = append(allowed, mirror.Host)
	}
	allowed = append(allowed, adoptiumOfficialHost, adoptiumRedirectHost, adoptiumReleaseAssetsHost)
	for _, host := range allowed {
		rawURL := "https://" + host + "/x.zip"
		if appErr := validateAdoptiumDownloadURL(rawURL); appErr != nil {
			t.Errorf("白名单 host %q 应通过校验: %v", host, appErr)
		}
		request, reqErr := http.NewRequest(http.MethodGet, rawURL, nil)
		if reqErr != nil {
			t.Fatalf("构造请求失败: %v", reqErr)
		}
		if redirectErr := checkAdoptiumRedirect(request, nil); redirectErr != nil {
			t.Errorf("白名单 host %q 的重定向应被接受: %v", host, redirectErr)
		}
	}
	// 显式默认端口 443 也属于同一固定 host。
	if appErr := validateAdoptiumDownloadURL("https://mirrors.nju.edu.cn:443/adoptium/x.zip"); appErr != nil {
		t.Errorf("默认 443 端口应被接受: %v", appErr)
	}

	rejected := []string{
		"http://mirrors.nju.edu.cn/adoptium/x.zip",
		"https://example.com/x.zip",
		"https://mirrors.nju.edu.cn.evil.example/adoptium/x.zip",
		"https://evil.example@mirrors.nju.edu.cn/adoptium/x.zip",
		"https://mirrors.nju.edu.cn:8443/adoptium/x.zip",
	}
	for _, rawURL := range rejected {
		if appErr := validateAdoptiumDownloadURL(rawURL); appErr == nil {
			t.Errorf("非白名单/非 HTTPS 地址应被拒绝: %s", rawURL)
		}
		request, reqErr := http.NewRequest(http.MethodGet, rawURL, nil)
		if reqErr != nil {
			// 某些畸形 URL 在构造阶段就失败，同样视为拒绝。
			continue
		}
		if redirectErr := checkAdoptiumRedirect(request, nil); redirectErr == nil {
			t.Errorf("重定向应拒绝地址: %s", rawURL)
		}
	}

	// 导出函数 BuildMirrorURL 允许传入任意 https base 生成字符串以保持兼容，
	// 但该字符串不来自注册表，网络请求前的白名单校验必须拒绝它。
	arbitraryURL, buildErr := BuildMirrorURL("https://example.com/whatever", 21, "x64", "windows", "a.zip")
	if buildErr != nil {
		t.Fatalf("BuildMirrorURL 兼容行为异常: %v", buildErr)
	}
	if appErr := validateAdoptiumDownloadURL(arbitraryURL); appErr == nil {
		t.Errorf("非注册表 host 的地址不得通过下载校验: %s", arbitraryURL)
	}
}

// probeTestClient 构造只走假 RoundTripper 的客户端。
func probeTestClient(handler func(*http.Request) (*http.Response, error)) *http.Client {
	return &http.Client{Transport: adoptiumRoundTripper(handler)}
}

// TestProbeAdoptiumMirrorHTTP 验证 Range 采样的状态码/大小/Content-Range 判定。
func TestProbeAdoptiumMirrorHTTP(t *testing.T) {
	mirror := adoptiumMirrorRegistry[0]
	release := &AdoptiumRelease{
		Major:     25,
		OS:        "windows",
		Arch:      "x64",
		FileName:  "OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
		SizeBytes: 1_000_000,
	}
	rawURL, err := mirror.BuildURL(release)
	if err != nil {
		t.Fatalf("生成镜像地址失败: %v", err)
	}
	sample := bytes.Repeat([]byte("a"), int(adoptiumMirrorProbeSampleBytes))

	partialResponse := func(req *http.Request, body []byte, total int64) *http.Response {
		response := adoptiumTestResponse(req, http.StatusPartialContent, body)
		response.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(body)-1, total))
		return response
	}
	fullResponse := func(req *http.Request, body []byte, contentLength int64) *http.Response {
		response := adoptiumTestResponse(req, http.StatusOK, body)
		response.ContentLength = contentLength
		return response
	}

	cases := []struct {
		name       string
		release    *AdoptiumRelease
		handler    func(*http.Request) (*http.Response, error)
		wantOK     bool
		wantReason string
	}{
		{
			name:    "206 总大小一致通过并测量",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				if got := req.Header.Get("Range"); got != "bytes=0-262143" {
					t.Errorf("Range = %q，期望 bytes=0-262143", got)
				}
				if got := req.Header.Get("Accept-Encoding"); got != "identity" {
					t.Errorf("Accept-Encoding = %q，期望 identity", got)
				}
				return partialResponse(req, sample, release.SizeBytes), nil
			},
			wantOK: true,
		},
		{
			name:    "206 较短但合法的区间也可用",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				body := sample[:1024]
				response := adoptiumTestResponse(req, http.StatusPartialContent, body)
				response.Header.Set("Content-Range", "bytes 0-1023/1000000")
				return response, nil
			},
			wantOK: true,
		},
		{
			name:    "206 总大小不符剔除（镜像滞后）",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				return partialResponse(req, sample, release.SizeBytes+1), nil
			},
			wantOK:     false,
			wantReason: adoptiumMirrorProbeReasonSizeMismatch,
		},
		{
			name:    "206 Content-Range 总大小未知剔除",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				response := adoptiumTestResponse(req, http.StatusPartialContent, sample)
				response.Header.Set("Content-Range", "bytes 0-262143/*")
				return response, nil
			},
			wantOK:     false,
			wantReason: adoptiumMirrorProbeReasonRangeInvalid,
		},
		{
			name:    "206 声明长度超过实际响应体剔除",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				response := adoptiumTestResponse(req, http.StatusPartialContent, []byte("short"))
				response.Header.Set("Content-Range", "bytes 0-262143/1000000")
				return response, nil
			},
			wantOK:     false,
			wantReason: adoptiumMirrorProbeReasonReadFailed,
		},
		{
			name:    "404 剔除",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				return adoptiumTestResponse(req, http.StatusNotFound, nil), nil
			},
			wantOK:     false,
			wantReason: "http_404",
		},
		{
			name:    "503 剔除",
			release: release,
			handler: func(req *http.Request) (*http.Response, error) {
				return adoptiumTestResponse(req, http.StatusServiceUnavailable, nil), nil
			},
			wantOK:     false,
			wantReason: "http_503",
		},
		{
			name: "200 忽略 Range 且 Content-Length 一致通过",
			release: &AdoptiumRelease{
				Major: 25, OS: "windows", Arch: "x64",
				FileName: "OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip", SizeBytes: 1024,
			},
			handler: func(req *http.Request) (*http.Response, error) {
				body := bytes.Repeat([]byte("b"), 1024)
				return fullResponse(req, body, 1024), nil
			},
			wantOK: true,
		},
		{
			name:       "200 Content-Length 不符剔除",
			release:    release,
			handler:    func(req *http.Request) (*http.Response, error) { return fullResponse(req, []byte("tiny"), 4), nil },
			wantOK:     false,
			wantReason: adoptiumMirrorProbeReasonSizeMismatch,
		},
		{
			name:       "200 大小未知剔除",
			release:    release,
			handler:    func(req *http.Request) (*http.Response, error) { return fullResponse(req, sample, -1), nil },
			wantOK:     false,
			wantReason: adoptiumMirrorProbeReasonSizeUnknown,
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			client := probeTestClient(testCase.handler)
			result := probeAdoptiumMirrorHTTP(context.Background(), client, mirror, rawURL, testCase.release)
			if result.OK != testCase.wantOK {
				t.Fatalf("OK = %v，期望 %v（reason=%q）", result.OK, testCase.wantOK, result.Reason)
			}
			if !testCase.wantOK {
				if result.Reason != testCase.wantReason {
					t.Errorf("失败原因 = %q，期望 %q", result.Reason, testCase.wantReason)
				}
				return
			}
			if result.SampleBytes <= 0 || result.ThroughputBytesPerSecond <= 0 || result.EstimatedDuration <= 0 {
				t.Errorf("成功探测应给出采样字节/吞吐/预计耗时，实际 %+v", result)
			}
			if result.Host != mirror.Host || result.URL != rawURL {
				t.Errorf("探测结果 host/url 异常: %+v", result)
			}
		})
	}

	// 非白名单地址不得发起探测。
	blockedClient := probeTestClient(func(req *http.Request) (*http.Response, error) {
		t.Error("非白名单地址不应触发 HTTP 请求")
		return adoptiumTestResponse(req, http.StatusOK, nil), nil
	})
	result := probeAdoptiumMirrorHTTP(context.Background(), blockedClient, mirror, "https://example.com/x.zip", release)
	if result.OK || result.Reason != adoptiumMirrorProbeReasonURLNotAllowed {
		t.Errorf("非白名单地址探测结果 = %+v，期望 url_not_allowed", result)
	}
}

// TestMirrorRequestsUseLauncherUserAgent 验证探测与实际下载使用同一启动器标识。
//
// 国内镜像会拦截 Go 默认的 "Go-http-client"（实测清华 403、南大 429）；若只在
// 某一条路径设置 User-Agent，会出现「探测成功但下载失败」或镜像全部被误剔除。
func TestMirrorRequestsUseLauncherUserAgent(t *testing.T) {
	release := &AdoptiumRelease{
		Major:       25,
		OS:          "windows",
		Arch:        "x64",
		FileName:    "OpenJDK25U-jdk_x64_windows_hotspot_25.0.5.1_1.zip",
		SizeBytes:   4,
		OfficialURL: "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5.1%2B1/OpenJDK25U-jdk_x64_windows_hotspot_25.0.5.1_1.zip",
	}
	mirror := adoptiumMirrorRegistry[0]
	rawURL, buildErr := mirror.BuildURL(release)
	if buildErr != nil {
		t.Fatalf("生成镜像地址失败: %v", buildErr)
	}
	requests := make([]string, 0, 2)
	client := probeTestClient(func(req *http.Request) (*http.Response, error) {
		if got := req.Header.Get("User-Agent"); got != runtimeHTTPUserAgent {
			t.Errorf("User-Agent = %q，期望 %q", got, runtimeHTTPUserAgent)
		}
		requests = append(requests, req.Header.Get("Range"))
		if req.Header.Get("Range") != "" {
			response := adoptiumTestResponse(req, http.StatusPartialContent, []byte("a"))
			response.Header.Set("Content-Range", "bytes 0-0/4")
			return response, nil
		}
		return adoptiumTestResponse(req, http.StatusOK, []byte("data")), nil
	})

	probe := probeAdoptiumMirrorHTTP(context.Background(), client, mirror, rawURL, release)
	if !probe.OK {
		t.Fatalf("探测应成功，实际 %+v", probe)
	}

	writer := &cancelTestStagingWriter{}
	host, archiveErr := fetchSourceArchiveInto(context.Background(), client, rawURL, writer, release.SizeBytes, nil)
	if archiveErr != nil {
		t.Fatalf("下载归档失败: %v", archiveErr)
	}
	if host != mirror.Host || writer.buf.String() != "data" {
		t.Fatalf("归档下载结果异常: host=%q body=%q", host, writer.buf.String())
	}
	if len(requests) != 2 || requests[0] == "" || requests[1] != "" {
		t.Fatalf("应依次发出 Range 探测与完整下载请求，实际 Range=%v", requests)
	}
}

// fakeProbeResults 生成按镜像 ID 决定的假探测函数，并记录调用次数。
func fakeProbeResults(calls *atomic.Int32, durations map[string]time.Duration) adoptiumMirrorProbeFunc {
	return func(_ context.Context, _ *http.Client, mirror adoptiumMirror, rawURL string, _ *AdoptiumRelease) adoptiumMirrorProbeResult {
		if calls != nil {
			calls.Add(1)
		}
		result := adoptiumMirrorProbeResult{
			MirrorID:   mirror.ID,
			MirrorName: mirror.Name,
			Host:       mirror.Host,
			URL:        rawURL,
		}
		duration, ok := durations[mirror.ID]
		if !ok {
			result.Reason = "http_404"
			return result
		}
		result.OK = true
		result.HeaderLatency = duration / 10
		result.EstimatedDuration = duration
		result.ThroughputBytesPerSecond = 1
		result.SampleBytes = 1
		return result
	}
}

// TestRankAdoptiumMirrorsAndOfficialFallback 验证按预计耗时排序、剔除失败项并保留官方兜底。
func TestRankAdoptiumMirrorsAndOfficialFallback(t *testing.T) {
	resetAdoptiumMirrorProbeCacheForTest()
	t.Cleanup(resetAdoptiumMirrorProbeCacheForTest)
	oldProbe := adoptiumProbeMirror
	t.Cleanup(func() { adoptiumProbeMirror = oldProbe })

	release := &AdoptiumRelease{
		Major: 25, OS: "windows", Arch: "x64",
		FileName:    "OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
		SizeBytes:   1_000_000,
		OfficialURL: "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25.0.5%2B1/OpenJDK25U-jdk_x64_windows_hotspot_25.0.5_1.zip",
	}
	var calls atomic.Int32
	adoptiumProbeMirror = fakeProbeResults(&calls, map[string]time.Duration{
		"tuna": 2 * time.Second,
		"nju":  time.Second,
	})

	got := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, true)
	wantHosts := []string{
		adoptiumMirrorNJUHost,
		adoptiumMirrorHost,
		adoptiumOfficialHost,
	}
	if len(got) != len(wantHosts) {
		t.Fatalf("排序后候选数量 = %d，期望 %d：%v", len(got), len(wantHosts), got)
	}
	for index, host := range wantHosts {
		if actual := downloadHostOfURL(got[index]); actual != host {
			t.Errorf("候选[%d] host = %q，期望 %q", index, actual, host)
		}
	}
	if got[len(got)-1] != release.OfficialURL {
		t.Errorf("末个候选 = %q，期望官方兜底地址", got[len(got)-1])
	}
	for _, candidate := range got {
		if downloadHostOfURL(candidate) == adoptiumMirrorUSTCHost {
			t.Errorf("探测失败的 USTC 不应出现在短名单: %v", got)
		}
	}
	if calls.Load() != int32(len(adoptiumMirrorRegistry)) {
		t.Errorf("探测调用次数 = %d，期望 %d", calls.Load(), len(adoptiumMirrorRegistry))
	}
}

// TestRankAdoptiumCandidatesMirrorDisabledUsesOfficialOnly 验证关闭镜像时不探测、只用官方。
func TestRankAdoptiumCandidatesMirrorDisabledUsesOfficialOnly(t *testing.T) {
	resetAdoptiumMirrorProbeCacheForTest()
	t.Cleanup(resetAdoptiumMirrorProbeCacheForTest)
	oldProbe := adoptiumProbeMirror
	t.Cleanup(func() { adoptiumProbeMirror = oldProbe })

	var calls atomic.Int32
	adoptiumProbeMirror = fakeProbeResults(&calls, map[string]time.Duration{"tuna": time.Second})
	release := &AdoptiumRelease{
		Major: 25, OS: "windows", Arch: "x64", FileName: "x.zip", SizeBytes: 1,
		OfficialURL: "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25/x.zip",
	}
	got := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, false)
	if len(got) != 1 || got[0] != release.OfficialURL {
		t.Fatalf("关闭镜像时候选 = %v，期望只含官方地址", got)
	}
	if calls.Load() != 0 {
		t.Errorf("关闭镜像时不应探测，实际探测 %d 次", calls.Load())
	}
}

// TestRankAdoptiumCandidatesAllProbesFailReturnsOfficial 验证全部探测失败时仍走官方源。
func TestRankAdoptiumCandidatesAllProbesFailReturnsOfficial(t *testing.T) {
	resetAdoptiumMirrorProbeCacheForTest()
	t.Cleanup(resetAdoptiumMirrorProbeCacheForTest)
	oldProbe := adoptiumProbeMirror
	t.Cleanup(func() { adoptiumProbeMirror = oldProbe })

	adoptiumProbeMirror = fakeProbeResults(nil, map[string]time.Duration{})
	release := &AdoptiumRelease{
		Major: 25, OS: "windows", Arch: "x64", FileName: "y.zip", SizeBytes: 2,
		OfficialURL: "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25/y.zip",
	}
	got := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, true)
	if len(got) != 1 || got[0] != release.OfficialURL {
		t.Fatalf("全部探测失败时候选 = %v，期望只含官方地址", got)
	}
}

// TestAdoptiumMirrorProbeCache 验证按文件名+大小缓存、TTL 过期与副本隔离。
func TestAdoptiumMirrorProbeCache(t *testing.T) {
	resetAdoptiumMirrorProbeCacheForTest()
	t.Cleanup(resetAdoptiumMirrorProbeCacheForTest)
	oldProbe := adoptiumProbeMirror
	oldNow := adoptiumMirrorProbeNow
	t.Cleanup(func() {
		adoptiumProbeMirror = oldProbe
		adoptiumMirrorProbeNow = oldNow
	})

	current := time.Unix(1_700_000_000, 0)
	adoptiumMirrorProbeNow = func() time.Time { return current }
	var preferNJU atomic.Bool
	var calls atomic.Int32
	adoptiumProbeMirror = func(_ context.Context, _ *http.Client, mirror adoptiumMirror, rawURL string, _ *AdoptiumRelease) adoptiumMirrorProbeResult {
		calls.Add(1)
		result := adoptiumMirrorProbeResult{
			MirrorID: mirror.ID, MirrorName: mirror.Name, Host: mirror.Host, URL: rawURL,
			OK: true, HeaderLatency: time.Millisecond, SampleBytes: 1, ThroughputBytesPerSecond: 1,
		}
		preferred := mirror.ID == "tuna"
		if preferNJU.Load() {
			preferred = mirror.ID == "nju"
		}
		if preferred {
			result.EstimatedDuration = time.Second
		} else {
			result.EstimatedDuration = 2 * time.Second
		}
		return result
	}
	release := &AdoptiumRelease{
		Major: 25, OS: "windows", Arch: "x64", FileName: "cached.zip", SizeBytes: 4096,
		OfficialURL: "https://github.com/adoptium/temurin25-binaries/releases/download/jdk-25/cached.zip",
	}

	first := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, true)
	if calls.Load() != int32(len(adoptiumMirrorRegistry)) {
		t.Fatalf("首次探测调用次数 = %d，期望 %d", calls.Load(), len(adoptiumMirrorRegistry))
	}
	if len(first) == 0 || downloadHostOfURL(first[0]) != adoptiumMirrorHost {
		t.Fatalf("首次排序第一 = %v，期望 TUNA", first)
	}

	// TTL 内命中缓存：不再探测，且返回副本被修改不会污染缓存。
	first[0] = "https://example.com/tampered.zip"
	second := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, true)
	if calls.Load() != int32(len(adoptiumMirrorRegistry)) {
		t.Errorf("TTL 内不应重新探测，调用次数 = %d", calls.Load())
	}
	if len(second) == 0 || downloadHostOfURL(second[0]) != adoptiumMirrorHost {
		t.Errorf("缓存命中时排序被污染或结果异常: %v", second)
	}

	// 不同大小是不同缓存键，应重新探测。
	otherSize := *release
	otherSize.SizeBytes++
	adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, &otherSize, true)
	if calls.Load() != int32(2*len(adoptiumMirrorRegistry)) {
		t.Errorf("不同大小应使用不同缓存键，调用次数 = %d", calls.Load())
	}

	// TTL 过期后重新探测，并能反映新的排序。
	current = current.Add(adoptiumMirrorProbeCacheTTL + time.Second)
	preferNJU.Store(true)
	third := adoptiumRankedDownloadCandidates(context.Background(), &http.Client{}, release, true)
	if calls.Load() != int32(3*len(adoptiumMirrorRegistry)) {
		t.Errorf("TTL 过期后应重新探测，调用次数 = %d", calls.Load())
	}
	if len(third) == 0 || downloadHostOfURL(third[0]) != adoptiumMirrorNJUHost {
		t.Errorf("TTL 过期后排序第一 = %v，期望 NJU", third)
	}
}

// TestInstallRuntimeFromSourceFallsBackOnMirrorChecksumMismatch 验证第一个镜像返回
// 同大小但 SHA-256 错误的内容时，会清理该候选并回退到官方正确归档。
func TestInstallRuntimeFromSourceFallsBackOnMirrorChecksumMismatch(t *testing.T) {
	requireAdoptiumPlatform(t)

	executableRel := "bin/java"
	if runtime.GOOS == "windows" {
		executableRel = "bin/java.exe"
	}
	archive := adoptiumTestZip(t, map[string]string{
		"jdk-21.0.13+9/" + executableRel: "java",
		"jdk-21.0.13+9/lib/modules":      "modules",
	})
	link := "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13%2B9/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13_9.zip"
	metadata := adoptiumTestAssetsBody(t, link, adoptiumTestSHA256(archive), int64(len(archive)))
	badArchive := append([]byte(nil), archive...)
	badArchive[0] ^= 0xFF
	if int64(len(badArchive)) != int64(len(archive)) {
		t.Fatal("测试坏归档应保持与正确归档相同大小")
	}

	var mu sync.Mutex
	var actualDownloadHosts []string
	fixture := newAdoptiumTestFixture(t, &adoptiumTestServer{
		handler: func(req *http.Request) (*http.Response, error) {
			host := req.URL.Hostname()
			if host == adoptiumAPIHost {
				return adoptiumTestResponse(req, http.StatusOK, metadata), nil
			}
			if req.Header.Get("Range") != "" {
				// 仅 TUNA 探测通过，保证排序稳定为「TUNA → 官方」。
				if host == adoptiumMirrorHost {
					response := adoptiumTestResponse(req, http.StatusPartialContent, archive)
					response.Header.Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(archive)-1, len(archive)))
					return response, nil
				}
				return adoptiumTestResponse(req, http.StatusNotFound, nil), nil
			}
			mu.Lock()
			actualDownloadHosts = append(actualDownloadHosts, host)
			mu.Unlock()
			if host == adoptiumMirrorHost {
				// 同大小、坏内容：必须靠 SHA-256 发现并回退。
				return adoptiumTestResponse(req, http.StatusOK, badArchive), nil
			}
			if host == adoptiumOfficialHost {
				return adoptiumTestResponse(req, http.StatusOK, archive), nil
			}
			return adoptiumTestResponse(req, http.StatusNotFound, nil), nil
		},
	})
	fixture.mirrorEnabled = true

	accepted, appErr := InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	if appErr != nil {
		t.Fatalf("首镜像 SHA 不符时应回退官方并安装成功，实际失败: %v", appErr)
	}
	if accepted.State != runtimeEventStateCompleted {
		t.Errorf("安装状态 = %q，期望 completed", accepted.State)
	}
	mu.Lock()
	gotHosts := strings.Join(actualDownloadHosts, ",")
	mu.Unlock()
	wantHosts := strings.Join([]string{adoptiumMirrorHost, adoptiumOfficialHost}, ",")
	if gotHosts != wantHosts {
		t.Fatalf("实际下载 host 顺序 = %q，期望 %q", gotHosts, wantHosts)
	}
	if len(fixture.events) == 0 || fixture.events[len(fixture.events)-1].State != runtimeEventStateCompleted {
		t.Errorf("末次事件应为 completed，实际 %+v", fixture.events)
	}
	// 首个候选写满后被校验判定为坏文件，进度必须先回退到 0 再在官方源上重新累计。
	sawPositiveDownloading := false
	sawRollback := false
	for _, event := range fixture.events {
		if event.State != runtimeEventStateDownloading {
			continue
		}
		if event.Progress > 0 {
			sawPositiveDownloading = true
		} else if sawPositiveDownloading && event.Progress == 0 {
			sawRollback = true
		}
	}
	if !sawPositiveDownloading || !sawRollback {
		t.Errorf("坏候选失败后应回退进度并重新上报；事件 = %+v", fixture.events)
	}

	finalDir := filepath.Join(fixture.runtimeDir(), "adoptium-"+currentPlatformName()+"-"+currentArch()+"-21.0.13")
	if _, err := os.Stat(filepath.Join(finalDir, filepath.FromSlash(executableRel))); err != nil {
		t.Fatalf("回退安装后找不到可执行文件: %v", err)
	}
	rows, rowsErr := installedRuntimeRows(context.Background())
	if rowsErr != nil {
		t.Fatalf("读取已安装 Runtime 失败: %v", rowsErr)
	}
	if len(rows) != 1 {
		t.Fatalf("安装成功后应有 1 行记录，实际 %d", len(rows))
	}
	if entries, err := os.ReadDir(fixture.runtimeDir()); err == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), runtimeStagingPrefix) {
				t.Errorf("回退安装后 staging 未清理: %s", entry.Name())
			}
		}
	}
}

// TestInstallRuntimeFromSourceAllMirrorsAndOfficialFail 验证全部探测失败仍回退官方，
// 且官方也失败时返回错误、清理 staging、发出 failed 终态、不落库。
func TestInstallRuntimeFromSourceAllMirrorsAndOfficialFail(t *testing.T) {
	requireAdoptiumPlatform(t)

	link := "https://github.com/adoptium/temurin21-binaries/releases/download/jdk-21.0.13%2B9/OpenJDK21U-jdk_x64_windows_hotspot_21.0.13_9.zip"
	metadata := adoptiumTestAssetsBody(t, link, strings.Repeat("a", 64), 4096)
	var mu sync.Mutex
	var archiveHosts []string
	fixture := newAdoptiumTestFixture(t, &adoptiumTestServer{
		handler: func(req *http.Request) (*http.Response, error) {
			host := req.URL.Hostname()
			if host == adoptiumAPIHost {
				return adoptiumTestResponse(req, http.StatusOK, metadata), nil
			}
			if req.Header.Get("Range") == "" {
				mu.Lock()
				archiveHosts = append(archiveHosts, host)
				mu.Unlock()
			}
			return adoptiumTestResponse(req, http.StatusNotFound, nil), nil
		},
	})
	fixture.mirrorEnabled = true

	_, appErr := InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	requireCode(t, appErr, ErrorCodeRuntimeSource)
	if !appErr.Retryable {
		t.Error("全部候选 404 应保持可重试的外部来源错误语义")
	}
	mu.Lock()
	gotHosts := strings.Join(archiveHosts, ",")
	mu.Unlock()
	if gotHosts != adoptiumOfficialHost {
		t.Fatalf("全部镜像探测失败后实际下载 host = %q，期望仅官方 %q", gotHosts, adoptiumOfficialHost)
	}
	if len(fixture.events) == 0 {
		t.Fatal("失败安装应发出进度事件")
	}
	last := fixture.events[len(fixture.events)-1]
	if last.State != runtimeEventStateFailed || last.ErrorCode != ErrorCodeRuntimeSource {
		t.Errorf("末次事件 = %+v，期望 failed / %s", last, ErrorCodeRuntimeSource)
	}
	rows, rowsErr := installedRuntimeRows(context.Background())
	if rowsErr != nil {
		t.Fatalf("读取已安装 Runtime 失败: %v", rowsErr)
	}
	if len(rows) != 0 {
		t.Errorf("安装失败后不应写入数据库，实际 %d 行", len(rows))
	}
	if entries, err := os.ReadDir(fixture.runtimeDir()); err == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), runtimeStagingPrefix) {
				t.Errorf("安装失败后 staging 未清理: %s", entry.Name())
			}
		}
	}
}
