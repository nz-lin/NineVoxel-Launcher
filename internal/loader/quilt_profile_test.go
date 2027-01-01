package loader

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFetchQuiltClientProfileNotFoundEverywhereIsReportedAsUnavailableCombination(t *testing.T) {
	const endpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2/profile/json"
	const metadataEndpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2"
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{Transport: metadataRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != endpoint && request.URL.String() != metadataEndpoint {
				t.Fatalf("request URL = %q, want %q or %q", request.URL, endpoint, metadataEndpoint)
			}
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       http.NoBody,
				Header:     make(http.Header),
				Request:    request,
			}, nil
		})}
	}
	t.Cleanup(func() { metadataHTTPClientFactory = original })

	_, appErr := fetchClientProfile(context.Background(), "", KindQuilt, "26.4.1", "0.30.2", testSelector)
	if appErr == nil {
		t.Fatal("expected the missing official client profile to fail")
	}
	if appErr.Code != ErrorCodeProfile || appErr.Retryable {
		t.Fatalf("error = %#v, want non-retryable profile-unavailable error", appErr)
	}
	for _, phrase := range []string{"Quilt 官方元数据", "26.4.1", "0.30.2", "其他 Quilt 版本"} {
		if !strings.Contains(appErr.Message, phrase) {
			t.Fatalf("message %q does not contain %q", appErr.Message, phrase)
		}
	}
}

func TestFetchQuiltClientProfileAssemblesFromOfficialLoaderMetadata(t *testing.T) {
	const metadataEndpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2"
	const metadataBody = `{
  "loader": {
    "maven": "org.quiltmc:quilt-loader:0.30.2",
    "version": "0.30.2",
    "build": 2,
    "separator": "."
  },
  "launcherMeta": {
    "version": 2,
    "libraries": {
      "client": [],
      "common": [
        {"name": "net.fabricmc:sponge-mixin:0.17.4+mixin.0.8.7", "url": "https://maven.fabricmc.net/"},
        {"name": "org.quiltmc:quilt-json5:1.0.4+final", "url": "https://maven.quiltmc.org/repository/release/"},
        {"name": "org.ow2.asm:asm:9.10.1", "url": "https://maven.fabricmc.net/"},
        {"name": "org.quiltmc:quilt-config:1.3.3", "url": "https://maven.quiltmc.org/repository/release/"}
      ],
      "server": [],
      "development": []
    },
    "mainClass": {
      "client": "org.quiltmc.loader.impl.launch.knot.KnotClient",
      "server": "org.quiltmc.loader.impl.launch.knot.KnotServer"
    },
    "min_java_version": 8
  }
}`
	// profile/json 缺失（map 里没有），加载器元数据 200。
	metadataTestClient(t, map[string]string{metadataEndpoint: metadataBody})

	body, appErr := fetchClientProfile(context.Background(), "", KindQuilt, "26.4.1", "0.30.2", testSelector)
	if appErr != nil {
		t.Fatalf("fetchClientProfile 应使用官方 launcherMeta 兜底：%v", appErr)
	}
	var profile profileDocument
	if err := json.Unmarshal(body, &profile); err != nil {
		t.Fatal(err)
	}
	if profile.ID != "quilt-loader-0.30.2-26.4.1" || profile.InheritsFrom != "26.4.1" {
		t.Fatalf("profile 身份字段异常：%+v", profile)
	}
	if profile.MainClass != "org.quiltmc.loader.impl.launch.knot.KnotClient" {
		t.Fatalf("主类 = %q", profile.MainClass)
	}
	var rawLibraryDocs []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	}
	for _, raw := range profile.Libraries {
		var library struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		}
		if err := json.Unmarshal(raw, &library); err != nil {
			t.Fatal(err)
		}
		rawLibraryDocs = append(rawLibraryDocs, library)
	}
	if len(rawLibraryDocs) != 5 {
		t.Fatalf("依赖库数量 = %d，期望 4 个 common + 1 个 loader jar", len(rawLibraryDocs))
	}
	last := rawLibraryDocs[len(rawLibraryDocs)-1]
	if last.Name != "org.quiltmc:quilt-loader:0.30.2" || last.URL != "https://maven.quiltmc.org/repository/release/" {
		t.Fatalf("最后一个库应为加载器 jar：%+v", last)
	}
	var document struct {
		Arguments struct {
			Game []json.RawMessage `json:"game"`
			JVM  []string          `json:"jvm"`
		} `json:"arguments"`
	}
	if err := json.Unmarshal(body, &document); err != nil {
		t.Fatal(err)
	}
	if len(document.Arguments.Game) != 0 {
		t.Fatalf("game 参数应为空数组：%+v", document.Arguments.Game)
	}
	jvm := document.Arguments.JVM
	if len(jvm) != 2 || jvm[0] != "-XX:+UnlockDiagnosticVMOptions" || jvm[1] != "-XX:-UseBASE64Intrinsics" {
		t.Fatalf("JVM 参数与官方 profile 模板不一致：%v", jvm)
	}
}

func TestAssembleQuiltProfileRejectsIncompleteMetadata(t *testing.T) {
	cases := map[string]string{
		"非 JSON":    `not-json`,
		"版本不匹配":     `{"loader":{"maven":"org.quiltmc:quilt-loader:0.30.1","version":"0.30.1"},"launcherMeta":{"version":2,"mainClass":{"client":"a"},"libraries":{"common":[{"name":"x:y:1","url":"https://maven.fabricmc.net/"}]}}}`,
		"不支持的元数据版本": `{"loader":{"maven":"org.quiltmc:quilt-loader:0.30.2","version":"0.30.2"},"launcherMeta":{"version":1,"mainClass":{"client":"a"},"libraries":{"common":[{"name":"x:y:1","url":"https://maven.fabricmc.net/"}]}}}`,
		"缺少客户端主类":   `{"loader":{"maven":"org.quiltmc:quilt-loader:0.30.2","version":"0.30.2"},"launcherMeta":{"version":2,"mainClass":{},"libraries":{"common":[{"name":"x:y:1","url":"https://maven.fabricmc.net/"}]}}}`,
		"缺少依赖库":     `{"loader":{"maven":"org.quiltmc:quilt-loader:0.30.2","version":"0.30.2"},"launcherMeta":{"version":2,"mainClass":{"client":"a"},"libraries":{"common":[]}}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := assembleQuiltProfileFromLoaderMetadata("26.4.1", "0.30.2", []byte(body)); err == nil {
				t.Fatal("不完整/不匹配的元数据不应生成 profile")
			}
		})
	}
}

func TestFetchQuiltClientProfileKeepsNetworkFailuresRetryable(t *testing.T) {
	const endpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2/profile/json"
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{Transport: metadataRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != endpoint {
				t.Fatalf("request URL = %q, want %q", request.URL, endpoint)
			}
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       http.NoBody,
				Header:     make(http.Header),
				Request:    request,
			}, nil
		})}
	}
	t.Cleanup(func() { metadataHTTPClientFactory = original })

	_, appErr := fetchClientProfile(context.Background(), "", KindQuilt, "26.4.1", "0.30.2", testSelector)
	if appErr == nil || appErr.Code != ErrorCodeProfile || !appErr.Retryable {
		t.Fatalf("error = %#v, want retryable profile fetch error", appErr)
	}
	if strings.Contains(appErr.Message, "暂未提供") {
		t.Fatalf("transient HTTP error was incorrectly reported as an unsupported combination: %q", appErr.Message)
	}
}

func TestFetchFabricClientProfileNotFoundRemainsGenericRetryableError(t *testing.T) {
	metadataTestClient(t, map[string]string{})
	_, appErr := fetchClientProfile(context.Background(), "", KindFabric, "26.4.1", "0.20.1", testSelector)
	if appErr == nil || appErr.Code != ErrorCodeProfile || !appErr.Retryable {
		t.Fatalf("error = %#v, want retryable Fabric profile fetch error", appErr)
	}
	if strings.Contains(appErr.Message, "Quilt") {
		t.Fatalf("Fabric error must not contain Quilt-specific guidance: %q", appErr.Message)
	}
}
