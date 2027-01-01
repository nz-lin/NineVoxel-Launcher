package loader

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/source"
)

func setLoaderSourceMode(t *testing.T, mode source.Mode) {
	t.Helper()
	testSelector.SetModeProvider(func() source.Mode { return mode })
	t.Cleanup(func() { testSelector.SetModeProvider(func() source.Mode { return source.ModeOfficial }) })
}

func TestLoaderCatalogsUseBMCLAPIMirrorInBMCLMode(t *testing.T) {
	setLoaderSourceMode(t, source.ModeBMCLAPI)
	var hosts []string
	responses := map[string]struct {
		status int
		body   string
	}{
		"https://bmclapi2.bangbang93.com/fabric-meta/v2/versions/loader/1.21.1": {200, `[{"version":"0.16.10","stable":true}]`},
		"https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/maven-metadata.xml": {200,
			`<metadata><versioning><versions><version>1.20.1-47.3.0</version><version>1.20.1-47.2.0</version></versions></versioning></metadata>`},
		"https://bmclapi2.bangbang93.com/forge/promos": {200, `[{"name":"1.20.1-recommended","build":{"version":"47.3.0"}},{"name":"1.20.1-latest","build":null}]`},
		"https://bmclapi2.bangbang93.com/maven/net/neoforged/neoforge/maven-metadata.xml": {200,
			`<metadata><versioning><versions><version>21.1.1</version><version>21.1.2</version></versions></versioning></metadata>`},
	}
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Hostname())
		reply, ok := responses[request.URL.String()]
		if !ok {
			reply = struct {
				status int
				body   string
			}{http.StatusNotFound, ""}
		}
		return &http.Response{
			StatusCode: reply.status,
			Body:       io.NopCloser(strings.NewReader(reply.body)),
			Header:     make(http.Header),
			Request:    request,
		}, nil
	})

	root := t.TempDir()
	versions, stale, provider, err := listProfileLoaderVersionsWithSource(context.Background(), root, KindFabric, "1.21.1", testSelector)
	if err != nil || stale || provider != source.ProviderBMCLAPI || len(versions) != 1 || versions[0].Version != "0.16.10" {
		t.Fatalf("fabric mirror = %+v stale=%v provider=%q err=%v", versions, stale, provider, err)
	}

	forgeVersions, _, forgeProvider, err := listForgeVersionsWithSource(context.Background(), root, "1.20.1", testSelector)
	if err != nil || forgeProvider != source.ProviderBMCLAPI {
		t.Fatalf("forge mirror provider=%q err=%v", forgeProvider, err)
	}
	if len(forgeVersions) != 2 || forgeVersions[0].Recommended == false {
		t.Fatalf("forge mirror versions = %+v", forgeVersions)
	}

	neoVersions, _, neoProvider, err := listNeoForgeVersionsWithSource(context.Background(), root, "1.21.1", testSelector)
	foundVersion := false
	for _, version := range neoVersions {
		if version.Version == "21.1.1" {
			foundVersion = true
		}
	}
	if err != nil || neoProvider != source.ProviderBMCLAPI || len(neoVersions) != 2 || !foundVersion {
		t.Fatalf("neoforge mirror = %+v provider=%q err=%v", neoVersions, neoProvider, err)
	}
	for _, host := range hosts {
		if host != "bmclapi2.bangbang93.com" {
			t.Fatalf("BMCLAPI mode should not request official host: %v", hosts)
		}
	}
}

func TestLoaderChecksumMirror404FallsBackToOfficial(t *testing.T) {
	setLoaderSourceMode(t, source.ModeBMCLAPI)
	official := "https://maven.minecraftforge.net/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-installer.jar.sha1"
	bmcl := "https://bmclapi2.bangbang93.com/maven/net/minecraftforge/forge/1.7.10-10.13.4.1614-1.7.10/forge-installer.jar.sha1"
	var hosts []string
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Hostname())
		status := http.StatusNotFound
		body := ""
		if request.URL.String() == official {
			status = http.StatusOK
			body = strings.Repeat("f", 40)
		}
		if request.URL.String() != official && request.URL.String() != bmcl {
			t.Fatalf("unexpected request %s", request.URL.String())
		}
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(body)),
			Header: make(http.Header), Request: request,
		}, nil
	})
	body, provider, stale, err := fetchRuntimeMetadataDocument(
		context.Background(), t.TempDir(), KindForge, "1.7.10", "installer-checksum-test",
		official, 4096, source.CategoryChecksum, acceptSHA1Body,
		testSelector,
	)
	if err != nil || stale || provider != source.ProviderOfficial || string(body) != strings.Repeat("f", 40) {
		t.Fatalf("checksum fallback body=%q provider=%q stale=%v err=%v", body, provider, stale, err)
	}
	if len(hosts) != 2 || hosts[0] != "bmclapi2.bangbang93.com" || hosts[1] != "maven.minecraftforge.net" {
		t.Fatalf("checksum request hosts = %v", hosts)
	}
}

func TestLoaderMirrorInvalidJSONFallsBackToOfficial(t *testing.T) {
	setLoaderSourceMode(t, source.ModeBMCLAPI)
	official := "https://meta.fabricmc.net/v2/versions/loader/1.21.1"
	bmcl := "https://bmclapi2.bangbang93.com/fabric-meta/v2/versions/loader/1.21.1"
	var hosts []string
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		hosts = append(hosts, request.URL.Hostname())
		status := http.StatusOK
		body := `[{"version":"0.16.10","stable":true}]`
		if request.URL.String() == bmcl {
			body = "<html>WAF</html>"
		}
		if request.URL.String() != official && request.URL.String() != bmcl {
			status = http.StatusNotFound
		}
		return &http.Response{
			StatusCode: status, Body: io.NopCloser(strings.NewReader(body)),
			Header: make(http.Header), Request: request,
		}, nil
	})
	versions, stale, provider, err := listProfileLoaderVersionsWithSource(context.Background(), t.TempDir(), KindFabric, "1.21.1", testSelector)
	if err != nil || stale || provider != source.ProviderOfficial || len(versions) != 1 || versions[0].Version != "0.16.10" {
		t.Fatalf("invalid mirror fallback = %+v provider=%q err=%v", versions, provider, err)
	}
	if len(hosts) != 2 || hosts[0] != "bmclapi2.bangbang93.com" || hosts[1] != "meta.fabricmc.net" {
		t.Fatalf("hosts = %v", hosts)
	}
}

func TestParseBMCLForgePromotionsSkipsNullBuild(t *testing.T) {
	promotions, err := parseBMCLForgePromotions([]byte(`[
		{"name":"1.7.10-recommended","build":{"version":"10.13.4.1614"}},
		{"name":"1.7.10-latest","build":null},
		{"name":"","build":{"version":"x"}}
	]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(promotions) != 1 || promotions["1.7.10-recommended"] != "10.13.4.1614" {
		t.Fatalf("promotions = %#v", promotions)
	}
}
