package version

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/source"
)

func setSourceMode(t *testing.T, mode source.Mode) {
	t.Helper()
	source.SetDefaultModeProvider(func() source.Mode { return mode })
	t.Cleanup(func() { source.SetDefaultModeProvider(func() source.Mode { return source.ModeOfficial }) })
}

func TestManifestMirrorSourceModeAndProviderCaches(t *testing.T) {
	root := setupTestDataRoot(t)
	body := defaultManifestJSON(t)
	var hosts []string
	rt := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Hostname())
		return jsonResponse(request, body), nil
	})
	originalOfficial := newManifestHTTPClient
	originalMirror := manifestMirrorClientFactory
	newManifestHTTPClient = func() *http.Client { return &http.Client{Transport: rt} }
	manifestMirrorClientFactory = func() *http.Client { return &http.Client{Transport: rt} }
	t.Cleanup(func() {
		newManifestHTTPClient = originalOfficial
		manifestMirrorClientFactory = originalMirror
	})

	setSourceMode(t, source.ModeBMCLAPI)
	status, appErr := svc.RefreshManifest()
	if appErr != nil {
		t.Fatal(appErr)
	}
	if status.SourceProvider != string(source.ProviderBMCLAPI) || !strings.Contains(status.SourceHost, "bmclapi2.bangbang93.com") {
		t.Fatalf("mirror status = %+v", status)
	}
	if len(hosts) != 1 || hosts[0] != "bmclapi2.bangbang93.com" {
		t.Fatalf("requests = %v", hosts)
	}
	if _, err := os.Stat(cachePathForProvider(root, source.ProviderBMCLAPI)); err != nil {
		t.Fatalf("BMCL cache missing: %v", err)
	}
	if _, err := os.Stat(cachePathForProvider(root, source.ProviderOfficial)); !os.IsNotExist(err) {
		t.Fatalf("official cache should not be written by BMCL mode: %v", err)
	}

	// 切回官方模式时必须读官方槽，而不是吞掉 BMCL 槽。
	setSourceMode(t, source.ModeOfficial)
	status, appErr = svc.RefreshManifest()
	if appErr != nil {
		t.Fatal(appErr)
	}
	if status.SourceProvider != string(source.ProviderOfficial) || status.SourceHost != "piston-meta.mojang.com" {
		t.Fatalf("official status = %+v", status)
	}
	if _, err := os.Stat(cachePathForProvider(root, source.ProviderOfficial)); err != nil {
		t.Fatalf("official cache missing: %v", err)
	}
}

func TestManifestAutoFallbackToMirror(t *testing.T) {
	_ = setupTestDataRoot(t)
	body := defaultManifestJSON(t)
	official := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, io.ErrUnexpectedEOF
	})
	bmcl := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		return jsonResponse(request, body), nil
	})
	originalOfficial := newManifestHTTPClient
	originalMirror := manifestMirrorClientFactory
	newManifestHTTPClient = func() *http.Client { return &http.Client{Transport: official} }
	manifestMirrorClientFactory = func() *http.Client { return &http.Client{Transport: bmcl} }
	t.Cleanup(func() {
		newManifestHTTPClient = originalOfficial
		manifestMirrorClientFactory = originalMirror
	})
	setSourceMode(t, source.ModeAuto)
	source.DefaultSelector().Reset()

	status, appErr := svc.RefreshManifest()
	if appErr != nil {
		t.Fatal(appErr)
	}
	if status.SourceProvider != string(source.ProviderBMCLAPI) {
		t.Fatalf("auto fallback should report BMCLAPI, got %+v", status)
	}
}

func TestVersionJSONCandidatePrioritization(t *testing.T) {
	locations := source.Locate("https://piston-meta.mojang.com/v1/packages/a/1.json", source.ModeAuto)
	ordered := prioritizeProviderLocations(locations, source.ProviderBMCLAPI)
	if len(ordered) != 2 || ordered[0].Provider != source.ProviderBMCLAPI {
		t.Fatalf("prioritized = %+v", ordered)
	}
	// 版本 JSON 候选仍必须通过官方 URL 白名单校验。
	entry := manifestVersion{id: "1", url: "https://evil.example/1.json", sha1: strings.Repeat("a", 40)}
	if _, _, err := downloadVersionJSONForManifest(t.Context(), entry, source.ProviderOfficial); err == nil {
		t.Fatal("evil URL should be rejected before requests")
	}
}

func TestVersionJSONMirrorUsesSameProviderManifestHash(t *testing.T) {
	setSourceMode(t, source.ModeBMCLAPI)
	body := []byte(`{"id":"1.21.1","type":"release","libraries":[]}`)
	var hosts []string
	rt := roundTripFunc(func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Hostname())
		if request.URL.Hostname() != "bmclapi2.bangbang93.com" {
			t.Fatalf("BMCLAPI mode should prefer mirror, got %s", request.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(string(body))),
			Header:     make(http.Header),
			Request:    request,
		}, nil
	})
	originalOfficial := ensureHTTPClientFactory
	originalMirror := ensureMirrorHTTPClientFactory
	ensureHTTPClientFactory = func() *http.Client { return &http.Client{Transport: rt} }
	ensureMirrorHTTPClientFactory = func() *http.Client { return &http.Client{Transport: rt} }
	t.Cleanup(func() {
		ensureHTTPClientFactory = originalOfficial
		ensureMirrorHTTPClientFactory = originalMirror
	})
	entry := manifestVersion{
		id: "1.21.1", url: "https://piston-meta.mojang.com/v1/packages/1/1.21.1.json",
		sha1: hashSHA1Hex(body), size: int64(len(body)),
	}
	raw, provider, err := downloadVersionJSONForManifest(context.Background(), entry, source.ProviderBMCLAPI)
	if err != nil || provider != source.ProviderBMCLAPI || string(raw) != string(body) {
		t.Fatalf("mirror version json = %q provider=%q err=%v", raw, provider, err)
	}
	if len(hosts) != 1 {
		t.Fatalf("hosts = %v", hosts)
	}
}
