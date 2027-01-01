package loader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
)

type metadataRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn metadataRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return fn(request)
}

func metadataTestClient(t *testing.T, responses map[string]string) {
	t.Helper()
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{
			Transport: metadataRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				body, ok := responses[request.URL.String()]
				status := http.StatusOK
				if !ok {
					status = http.StatusNotFound
				}
				return &http.Response{
					StatusCode: status,
					Body:       io.NopCloser(strings.NewReader(body)),
					Header:     make(http.Header),
					Request:    request,
				}, nil
			}),
		}
	}
	t.Cleanup(func() {
		metadataHTTPClientFactory = original
	})
}

// metadataTestHandler 用一个可编程的 RoundTripper 替换加载器元数据 HTTP 客户端。
func metadataTestHandler(t *testing.T, handler func(*http.Request) (*http.Response, error)) {
	t.Helper()
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{Transport: metadataRoundTripFunc(handler)}
	}
	t.Cleanup(func() {
		metadataHTTPClientFactory = original
	})
}

type metadataReply struct {
	status int
	body   string
	size   int64
	err    error
}

func metadataTestStatusClient(t *testing.T, replies map[string]metadataReply) {
	t.Helper()
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		reply, ok := replies[request.URL.String()]
		if !ok {
			reply = metadataReply{status: http.StatusNotFound}
		}
		if reply.err != nil {
			return nil, reply.err
		}
		status := reply.status
		if status == 0 {
			status = http.StatusOK
		}
		size := reply.size
		if size <= 0 && request.Method != http.MethodHead {
			size = int64(len(reply.body))
		}
		return &http.Response{
			StatusCode:    status,
			Body:          io.NopCloser(strings.NewReader(reply.body)),
			ContentLength: size,
			Header:        make(http.Header),
			Request:       request,
		}, nil
	})
}

func TestFetchMetadataDocumentFetchesWhenCachePathCannotBeResolved(t *testing.T) {
	const endpoint = "https://meta.fabricmc.net/v2/versions/loader/1.21.1"
	const responseBody = `[{"version":"0.16.14","stable":true}]`
	metadataTestClient(t, map[string]string{endpoint: responseBody})

	body, stale, err := fetchMetadataDocument(
		context.Background(),
		"relative-data-root",
		KindFabric,
		"1.21.1",
		"catalog",
		endpoint,
		metadataMaxListBytes,
	)
	if err != nil {
		t.Fatalf("fetchMetadataDocument returned cache path error: %v", err)
	}
	if stale || string(body) != responseBody {
		t.Fatalf("fetchMetadataDocument = %q, stale=%v", body, stale)
	}
}

func TestFetchMetadataDocumentIgnoresCacheWriteFailure(t *testing.T) {
	const endpoint = "https://meta.fabricmc.net/v2/versions/loader/1.21.1"
	const responseBody = `[{"version":"0.16.14","stable":true}]`
	metadataTestClient(t, map[string]string{endpoint: responseBody})

	root := t.TempDir()
	cacheRel, relErr := metadataCacheRel(KindFabric, "1.21.1", endpoint)
	if relErr != nil {
		t.Fatal(relErr)
	}
	// A directory at the cache file path makes the final rename fail while the
	// path itself is still valid and safely resolvable inside the data root.
	cachePath := filepath.Join(root, filepath.FromSlash(cacheRel))
	if mkdirErr := os.MkdirAll(cachePath, 0755); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}

	body, stale, err := fetchMetadataDocument(
		context.Background(),
		root,
		KindFabric,
		"1.21.1",
		"catalog",
		endpoint,
		metadataMaxListBytes,
	)
	if err != nil {
		t.Fatalf("fetchMetadataDocument returned cache write error: %v", err)
	}
	if stale || string(body) != responseBody {
		t.Fatalf("fetchMetadataDocument = %q, stale=%v", body, stale)
	}
}

func TestParseForgePromotionsSupportsNestedAndLegacyDocuments(t *testing.T) {
	nested, err := parseForgePromotions([]byte(`{"homepage":"https://example.invalid","promos":{"26.3-recommended":"66.1.0","26.3-latest":"66.1.5"}}`))
	if err != nil || nested["26.3-recommended"] != "66.1.0" || nested["26.3-latest"] != "66.1.5" {
		t.Fatalf("nested promotions = %#v, %v", nested, err)
	}

	legacy, err := parseForgePromotions([]byte(`{"26.3-recommended":"66.1.0"}`))
	if err != nil || legacy["26.3-recommended"] != "66.1.0" {
		t.Fatalf("legacy promotions = %#v, %v", legacy, err)
	}

	if _, err := parseForgePromotions([]byte(`{"promos":"invalid"}`)); err == nil {
		t.Fatal("accepted invalid promotions document")
	}
}

func TestListForgeVersionsUsesNestedPromotions(t *testing.T) {
	const promotionsURL = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	const metadataURL = "https://maven.minecraftforge.net/net/minecraftforge/forge/maven-metadata.xml"
	metadataTestClient(t, map[string]string{
		promotionsURL: `{"homepage":"https://example.invalid","promos":{"26.3-recommended":"66.1.0","26.3-latest":"66.1.5"}}`,
		metadataURL: `<metadata><versioning><versions>` +
			`<version>26.3-66.0.0</version>` +
			`<version>26.3-66.1.5</version>` +
			`<version>26.3-66.1.0</version>` +
			`<version>1.21.1-52.0.0</version>` +
			`</versions></versioning></metadata>`,
	})

	versions, stale, err := listForgeVersions(context.Background(), t.TempDir(), "26.3", testSelector)
	if err != nil {
		t.Fatal(err)
	}
	if stale || len(versions) != 3 {
		t.Fatalf("versions = %+v, stale=%v", versions, stale)
	}
	if versions[0].Version != "66.1.5" || versions[1].Version != "66.1.0" || versions[2].Version != "66.0.0" {
		t.Fatalf("unexpected order: %+v", versions)
	}
	if !versions[1].Recommended || versions[0].Recommended {
		t.Fatalf("recommended version = %+v", versions)
	}
}

func TestListNeoForgeVersionsKeepsModernInstallerCoordinate(t *testing.T) {
	const metadataURL = "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml"
	metadataTestClient(t, map[string]string{
		metadataURL: `<metadata><versioning><versions>` +
			`<version>26.3.0.99-beta</version>` +
			`<version>26.3.0.100</version>` +
			`<version>26.3.0.101</version>` +
			`<version>26.1.2.126</version>` +
			`</versions></versioning></metadata>`,
	})

	versions, stale, err := listNeoForgeVersions(context.Background(), t.TempDir(), "26.3", testSelector)
	if err != nil {
		t.Fatal(err)
	}
	if stale || len(versions) != 3 {
		t.Fatalf("versions = %+v, stale=%v", versions, stale)
	}
	if versions[0].Version != "26.3.0.101" || versions[1].Version != "26.3.0.100" || versions[2].Version != "26.3.0.99-beta" {
		t.Fatalf("unexpected versions: %+v", versions)
	}
	if !versions[0].Recommended {
		t.Fatalf("recommended version = %+v", versions)
	}
}

func TestListNeoForgeYearVersionsRequireExactMinecraftVersion(t *testing.T) {
	metadataTestClient(t, map[string]string{
		"https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml": `<metadata><versioning><versions>` +
			`<version>26.4.1.7-beta</version><version>26.4.0.55</version>` +
			`<version>26.1.2.130</version><version>26.1.1.15-beta</version><version>26.1.0.42</version>` +
			`<version>21.11.48</version></versions></versioning></metadata>`,
	})
	for _, tc := range []struct {
		mc   string
		want []string
	}{
		{"26.4", []string{"26.4.0.55"}},
		{"26.4.1", []string{"26.4.1.7-beta"}},
		{"26.1", []string{"26.1.0.42"}},
		{"26.1.1", []string{"26.1.1.15-beta"}},
		{"26.1.2", []string{"26.1.2.130"}},
		{"26.1.3", nil},
	} {
		versions, _, err := listNeoForgeVersions(context.Background(), t.TempDir(), tc.mc, testSelector)
		if err != nil {
			t.Fatalf("%s: %v", tc.mc, err)
		}
		got := make([]string, 0, len(versions))
		for _, version := range versions {
			got = append(got, version.Version)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Fatalf("%s 得到 %v，期望 %v", tc.mc, got, tc.want)
		}
	}
}

// ===== 加载器不支持版本的归一化 =====

func profileLoaderCatalogEndpoint(kind Kind, minecraftVersion string) string {
	if kind == KindQuilt {
		return "https://meta.quiltmc.org/v3/versions/loader/" + minecraftVersion
	}
	return "https://meta.fabricmc.net/v2/versions/loader/" + minecraftVersion
}

func TestListProfileLoaderVersionsNormalizesUnsupportedMinecraft(t *testing.T) {
	cases := []struct {
		name   string
		kind   Kind
		status int
		body   string
	}{
		{"fabric-400", KindFabric, http.StatusBadRequest, "[]"},
		{"fabric-404", KindFabric, http.StatusNotFound, ""},
		{"quilt-404", KindQuilt, http.StatusNotFound, ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			const minecraftVersion = "1.6.4"
			endpoint := profileLoaderCatalogEndpoint(item.kind, minecraftVersion)
			metadataTestStatusClient(t, map[string]metadataReply{
				endpoint: {status: item.status, body: item.body},
			})
			versions, stale, err := listProfileLoaderVersions(context.Background(), t.TempDir(), item.kind, minecraftVersion, testSelector)
			if err != nil {
				t.Fatalf("不支持的版本应返回空列表而不是错误：%v", err)
			}
			if versions == nil {
				t.Fatal("空列表必须是非 nil 切片，前端依赖 versions.length 判断")
			}
			if len(versions) != 0 || stale {
				t.Fatalf("versions = %+v, stale=%v", versions, stale)
			}
		})
	}
}

func TestListProfileLoaderVersionsKeepsServerAndNetworkErrors(t *testing.T) {
	cases := []struct {
		name   string
		kind   Kind
		reply  metadataReply
		expect string
	}{
		{"fabric-500", KindFabric, metadataReply{status: http.StatusInternalServerError}, "500"},
		{"quilt-503", KindQuilt, metadataReply{status: http.StatusServiceUnavailable}, "503"},
		{"fabric-timeout", KindFabric, metadataReply{err: errors.New("dial timeout")}, "无法连接"},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			const minecraftVersion = "1.6.4"
			endpoint := profileLoaderCatalogEndpoint(item.kind, minecraftVersion)
			metadataTestStatusClient(t, map[string]metadataReply{endpoint: item.reply})
			versions, stale, err := listProfileLoaderVersions(context.Background(), t.TempDir(), item.kind, minecraftVersion, testSelector)
			if err == nil {
				t.Fatalf("服务/网络故障必须返回错误，实际 versions=%+v stale=%v", versions, stale)
			}
			if !strings.Contains(err.Error(), item.expect) {
				t.Fatalf("错误 %q 应包含 %q", err.Error(), item.expect)
			}
		})
	}
}

func TestListVersionsReturnsEmptyArrayForUnsupportedProfileLoader(t *testing.T) {
	cases := []struct {
		name   string
		loader string
		kind   Kind
		status int
		body   string
	}{
		{"fabric", "fabric", KindFabric, http.StatusBadRequest, "[]"},
		{"quilt", "quilt", KindQuilt, http.StatusNotFound, ""},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			const minecraftVersion = "1.6.4"
			root := t.TempDir()
			originalRoot := metadataDataRoot
			metadataDataRoot = func() (string, *artifact.Error) { return root, nil }
			t.Cleanup(func() { metadataDataRoot = originalRoot })
			metadataTestStatusClient(t, map[string]metadataReply{
				profileLoaderCatalogEndpoint(item.kind, minecraftVersion): {status: item.status, body: item.body},
			})

			result, appErr := ListVersions(context.Background(), VersionListRequest{
				Loader: item.loader, MinecraftVersion: minecraftVersion,
			}, testSelector)
			if appErr != nil {
				t.Fatalf("ListVersions 不应报错：%v", appErr)
			}
			if result.Versions == nil || len(result.Versions) != 0 {
				t.Fatalf("versions = %#v，期望非 nil 空切片", result.Versions)
			}
			if result.Recommended != "" || result.Stale {
				t.Fatalf("unexpected result: %+v", result)
			}
			encoded, marshalErr := json.Marshal(result)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			if !strings.Contains(string(encoded), `"versions":[]`) {
				t.Fatalf("JSON 中 versions 必须是 []：%s", encoded)
			}
		})
	}
}

func TestListVersionsKeepsRetryableErrorForServerFailure(t *testing.T) {
	const minecraftVersion = "1.6.4"
	root := t.TempDir()
	originalRoot := metadataDataRoot
	metadataDataRoot = func() (string, *artifact.Error) { return root, nil }
	t.Cleanup(func() { metadataDataRoot = originalRoot })
	metadataTestStatusClient(t, map[string]metadataReply{
		profileLoaderCatalogEndpoint(KindFabric, minecraftVersion): {status: http.StatusBadGateway},
	})
	_, appErr := ListVersions(context.Background(), VersionListRequest{Loader: "fabric", MinecraftVersion: minecraftVersion}, testSelector)
	if appErr == nil || appErr.Code != ErrorCodeMetadata || !appErr.Retryable {
		t.Fatalf("5xx 应是可重试的元数据错误，实际 %+v", appErr)
	}
}

func TestListProfileLoaderVersionsKeepsStaleCacheOnUnsupportedStatus(t *testing.T) {
	const minecraftVersion = "1.6.4"
	const cached = `[{"version":"0.15.0","stable":true}]`
	kind := KindFabric
	endpoint := profileLoaderCatalogEndpoint(kind, minecraftVersion)
	root := t.TempDir()
	cacheRel, relErr := metadataCacheRel(kind, minecraftVersion, endpoint)
	if relErr != nil {
		t.Fatal(relErr)
	}
	cachePath := filepath.Join(root, filepath.FromSlash(cacheRel))
	if mkErr := os.MkdirAll(filepath.Dir(cachePath), 0o755); mkErr != nil {
		t.Fatal(mkErr)
	}
	if writeErr := os.WriteFile(cachePath, []byte(cached), 0o644); writeErr != nil {
		t.Fatal(writeErr)
	}
	old := time.Now().Add(-2 * metadataTTL)
	if touchErr := os.Chtimes(cachePath, old, old); touchErr != nil {
		t.Fatal(touchErr)
	}
	metadataTestStatusClient(t, map[string]metadataReply{
		endpoint: {status: http.StatusBadRequest, body: "[]"},
	})

	versions, stale, err := listProfileLoaderVersions(context.Background(), root, kind, minecraftVersion, testSelector)
	if err != nil {
		t.Fatalf("不支持的响应不应让陈旧缓存失效：%v", err)
	}
	if !stale || len(versions) != 1 || versions[0].Version != "0.15.0" {
		t.Fatalf("应返回陈旧缓存的版本：versions=%+v stale=%v", versions, stale)
	}
}

// ===== Forge promotions 版本名归一化 =====

func TestListForgeVersionsNormalizesLegacyPromotionAliases(t *testing.T) {
	cases := []struct {
		mc        string
		promotion string
	}{
		{"1.7.10", "10.13.4.1614"},
		{"1.8.9", "11.15.1.2318"},
		{"1.9.4", "12.17.0.2317"},
	}
	const promotionsURL = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	for _, item := range cases {
		t.Run(item.mc, func(t *testing.T) {
			canonical := item.promotion + "-" + item.mc
			coordinate := item.mc + "-" + canonical
			metadataTestStatusClient(t, map[string]metadataReply{
				promotionsURL: {status: http.StatusOK, body: fmt.Sprintf(
					`{"promos":{"%s-recommended":"%s","%s-latest":"%s"}}`,
					item.mc, item.promotion, item.mc, item.promotion,
				)},
				forgeMavenMetadataURL: {status: http.StatusOK, body: `<metadata><versioning><versions>` +
					`<version>` + coordinate + `</version>` +
					`<version>` + item.mc + `-1.0.0</version>` +
					`</versions></versioning></metadata>`},
			})
			versions, stale, err := listForgeVersions(context.Background(), t.TempDir(), item.mc, testSelector)
			if err != nil {
				t.Fatal(err)
			}
			if stale || len(versions) != 2 {
				t.Fatalf("versions = %+v, stale=%v", versions, stale)
			}
			found := false
			for _, version := range versions {
				if version.Version == item.promotion {
					t.Fatalf("不应把无法安装的短名 %q 作为独立版本返回：%+v", item.promotion, versions)
				}
				if version.Version == canonical {
					found = true
					if !version.Recommended || !version.Stable {
						t.Fatalf("真实 coordinate 应标为推荐且稳定：%+v", version)
					}
				}
			}
			if !found {
				t.Fatalf("缺少真实 Maven 版本 %q：%+v", canonical, versions)
			}
		})
	}
}

func TestListForgeVersionsResolvesRecommendedAndLatestSeparately(t *testing.T) {
	const mc = "1.8.9"
	const recommendedCanonical = "11.15.1.2318-1.8.9"
	const latest = "11.15.0.1662"
	metadataTestStatusClient(t, map[string]metadataReply{
		"https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json": {status: http.StatusOK, body: `{"promos":{` +
			`"1.8.9-recommended":"11.15.1.2318","1.8.9-latest":"` + latest + `"}}`},
		forgeMavenMetadataURL: {status: http.StatusOK, body: `<metadata><versioning><versions>` +
			`<version>1.8.9-` + recommendedCanonical + `</version>` +
			`<version>1.8.9-` + latest + `</version>` +
			`</versions></versioning></metadata>`},
	})
	versions, _, err := listForgeVersions(context.Background(), t.TempDir(), mc, testSelector)
	if err != nil {
		t.Fatal(err)
	}
	recommendedCount := 0
	seenLatest := false
	for _, version := range versions {
		if version.Version == recommendedCanonical {
			recommendedCount++
			if !version.Recommended {
				t.Fatalf("推荐版本应标 Recommended：%+v", version)
			}
		} else if version.Version == latest {
			seenLatest = true
			if version.Recommended {
				t.Fatalf("latest 不应覆盖 recommended：%+v", version)
			}
		} else if version.Version == "11.15.1.2318" {
			t.Fatalf("latest/recommended 的短别名不应合成独立版本：%+v", versions)
		}
	}
	if recommendedCount != 1 || !seenLatest {
		t.Fatalf("versions = %+v", versions)
	}
}

func TestListForgeVersionsDoesNotInventMissingPromotionWithMetadata(t *testing.T) {
	metadataTestStatusClient(t, map[string]metadataReply{
		"https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json": {status: http.StatusOK, body: `{"promos":{"1.20.1-recommended":"47.3.99","1.20.1-latest":"47.3.99"}}`},
		forgeMavenMetadataURL: {status: http.StatusOK, body: `<metadata><versioning><versions><version>1.20.1-47.3.12</version></versions></versioning></metadata>`},
	})
	versions, _, err := listForgeVersions(context.Background(), t.TempDir(), "1.20.1", testSelector)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Version != "47.3.12" || !versions[0].Recommended {
		t.Fatalf("元数据可用时不应添加不存在的 promotion：%+v", versions)
	}
}

func TestListForgeVersionsOmitsUnsupportedLegacyVersions(t *testing.T) {
	metadataTestStatusClient(t, map[string]metadataReply{})
	for _, mc := range []string{"1.1", "1.4.7", "1.5.1"} {
		versions, stale, err := listForgeVersions(context.Background(), t.TempDir(), mc, testSelector)
		if err != nil || stale || len(versions) != 0 {
			t.Fatalf("Forge %s 不应出现在可选目录：versions=%+v stale=%v err=%v", mc, versions, stale, err)
		}
	}
}

func TestListForgeVersionsKeepsPromotionsOnlyFallbackWhenMetadataFails(t *testing.T) {
	metadataTestStatusClient(t, map[string]metadataReply{
		"https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json": {status: http.StatusOK, body: `{"promos":{"1.7.10-recommended":"10.13.4.1614"}}`},
		forgeMavenMetadataURL: {status: http.StatusBadGateway},
	})
	versions, _, err := listForgeVersions(context.Background(), t.TempDir(), "1.7.10", testSelector)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 1 || versions[0].Version != "10.13.4.1614" || !versions[0].Recommended {
		t.Fatalf("metadata 失败时应保留 promotions-only 兜底：%+v", versions)
	}
}

func TestMatchForgeLoaderVersion(t *testing.T) {
	coordinates := []string{
		"1.7.10-10.13.4.1614-1.7.10",
		"1.9.4-12.17.0.2317-1.9.4",
		"1.9.4-12.17.0.2051",
		"1.20.1-47.3.12",
	}
	cases := []struct {
		mc, value, want string
	}{
		{"1.7.10", "10.13.4.1614", "10.13.4.1614-1.7.10"},
		{"1.7.10", "10.13.4.1614-1.7.10", "10.13.4.1614-1.7.10"},
		{"1.7.10", "1.7.10-10.13.4.1614-1.7.10", "10.13.4.1614-1.7.10"},
		{"1.9.4", "12.17.0.2317", "12.17.0.2317-1.9.4"},
		{"1.9.4", "12.17.0.2051", "12.17.0.2051"},
		{"1.9.4", "12.17.0.2317-1.9.4", "12.17.0.2317-1.9.4"},
		{"1.20.1", "47.3.12", "47.3.12"},
		{"1.20.1", "47.3.99", ""},
		{"1.20.1", "", ""},
		{"1.20.1", "../47.3.12", ""},
	}
	for _, item := range cases {
		if got := matchForgeLoaderVersion(coordinates, item.mc, item.value); got != item.want {
			t.Errorf("matchForgeLoaderVersion(%q, %q) = %q, want %q", item.mc, item.value, got, item.want)
		}
	}
}
