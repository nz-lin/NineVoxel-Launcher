package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

// TestFetchZuluReleaseSelectsPlainJdk 验证从多个 latest 变体中挑选普通 JDK。
func TestFetchZuluReleaseSelectsPlainJdk(t *testing.T) {
	checksum := strings.Repeat("a", 64)
	client := runtimeTestClient(func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/metadata/v1/zulu/packages/":
			if got := req.URL.Query().Get("java_version"); got != "21" {
				t.Fatalf("java_version = %q，期望 21", got)
			}
			body, _ := json.Marshal([]map[string]any{
				{
					"package_uuid": "fx-uuid",
					"name":         "zulu21.52.203-ca-fx-jdk21.0.12.1-macosx_aarch64.tar.gz",
					"product":      "zulu",
					"java_version": []int{21, 0, 12, 1},
				},
				{
					"package_uuid": zuluTestUUID,
					"name":         "zulu21.54.109-ca-jdk21.0.13.0.3-macosx_aarch64.tar.gz",
					"product":      "zulu",
					"java_version": []int{21, 0, 13, 0, 3},
				},
			})
			return runtimeTestResponse(req, http.StatusOK, body), nil
		case req.Method == http.MethodHead:
			response := runtimeTestResponse(req, http.StatusOK, nil)
			response.ContentLength = 205779381
			return response, nil
		case req.URL.Path == "/metadata/v1/zulu/packages/"+zuluTestUUID:
			body, _ := json.Marshal(map[string]any{
				"package_uuid": zuluTestUUID,
				"name":         "zulu21.54.109-ca-jdk21.0.13.0.3-macosx_aarch64.tar.gz",
				"download_url": "https://cdn.azul.com/zulu/bin/zulu21.54.109-ca-jdk21.0.13.0.3-macosx_aarch64.tar.gz",
				"sha256_hash":  checksum,
				"size":         205779000,
				"java_version": []int{21, 0, 13, 0, 3},
			})
			return runtimeTestResponse(req, http.StatusOK, body), nil
		default:
			return runtimeTestResponse(req, http.StatusNotFound, nil), nil
		}
	})

	release, appErr := fetchZuluRelease(context.Background(), client, 21, "darwin", "arm64")
	if appErr != nil {
		t.Fatalf("获取 Zulu 版本失败：%v", appErr)
	}
	if release.Major != 21 || release.SHA256 != checksum || release.SizeBytes != 205779381 {
		t.Errorf("发布信息异常: %+v", release)
	}
	if !strings.Contains(release.FileName, "-ca-jdk") || strings.Contains(release.FileName, "-fx-") {
		t.Errorf("文件名 = %q，期望普通 JDK 包", release.FileName)
	}
	if release.FullVersion != "21.0.13.0.3" || release.ExecutableRel != "bin/java" {
		t.Errorf("版本/可执行文件字段异常: %+v", release)
	}
}

// TestFetchZuluReleaseRejectsBadChecksum 验证校验值非法时中止。
func TestFetchZuluReleaseRejectsBadChecksum(t *testing.T) {
	client := runtimeTestClient(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path == "/metadata/v1/zulu/packages/" {
			body, _ := json.Marshal([]map[string]any{{
				"package_uuid": zuluTestUUID,
				"name":         "zulu21.54.109-ca-jdk21.0.13.0.3-macosx_aarch64.tar.gz",
				"product":      "zulu",
			}})
			return runtimeTestResponse(req, http.StatusOK, body), nil
		}
		body, _ := json.Marshal(map[string]any{
			"download_url": "https://cdn.azul.com/zulu/bin/zulu21.54.109-ca-jdk21.0.13.0.3-macosx_aarch64.tar.gz",
			"sha256_hash":  "not-a-checksum",
			"size":         1,
		})
		return runtimeTestResponse(req, http.StatusOK, body), nil
	})
	_, appErr := fetchZuluRelease(context.Background(), client, 21, "darwin", "arm64")
	requireCode(t, appErr, ErrorCodeRuntimeSource)
}

// TestFetchZuluReleaseRejectsUnsupportedPlatform 验证不支持的平台组合被拒绝。
func TestFetchZuluReleaseRejectsUnsupportedPlatform(t *testing.T) {
	_, appErr := fetchZuluRelease(context.Background(), &http.Client{}, 21, "plan9", "mips64")
	requireCode(t, appErr, ErrorCodeRuntimeRequirement)
}

// TestZuluPlatformInfoCoversRequiredVersions 验证六平台 x 五个 Mojang Java 版本的映射。
func TestZuluPlatformInfoCoversRequiredVersions(t *testing.T) {
	versions := []int{8, 16, 17, 21, 25}
	for _, version := range versions {
		for _, host := range []struct {
			goos, goarch, wantArch string
		}{
			{"windows", "amd64", "x64"},
			{"linux", "amd64", "x64"},
			{"linux", "arm64", "aarch64"},
			{"darwin", "amd64", "x64"},
			{"darwin", "arm64", "aarch64"},
		} {
			_, arch, ok := zuluPlatformInfo(host.goos, host.goarch, version)
			if !ok || arch != host.wantArch {
				t.Fatalf("zuluPlatformInfo(%s,%s,%d) = %q/%v，期望 %q", host.goos, host.goarch, version, arch, ok, host.wantArch)
			}
		}
		wantWindowsArm := "x64"
		if version >= 17 {
			wantWindowsArm = "aarch64"
		}
		_, arch, ok := zuluPlatformInfo("windows", "arm64", version)
		if !ok || arch != wantWindowsArm {
			t.Fatalf("Windows ARM64 Java %d 架构 = %q/%v，期望 %q", version, arch, ok, wantWindowsArm)
		}
	}
	if _, _, ok := zuluPlatformInfo("plan9", "mips64", 21); ok {
		t.Fatal("不支持的平台不应通过")
	}
}

// TestSupportedRuntimeVersionsMatchMojangRuntime 验证手动安装列表固定为 25/21/17/16/8。
func TestSupportedRuntimeVersionsMatchMojangRuntime(t *testing.T) {
	got := GetSupportedRuntimeVersions()
	want := []int{25, 21, 17, 16, 8}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("Java 版本列表 = %v，期望 %v", got, want)
	}
	got[0] = 99
	if GetSupportedRuntimeVersions()[0] != 25 {
		t.Fatal("调用方修改返回值不应污染包级版本列表")
	}
}

// TestWindowsARM64AcceptsX64Java 验证 Windows ARM64 的 x64 回退架构兼容性。
func TestWindowsARM64AcceptsX64Java(t *testing.T) {
	if !isJavaArchCompatible("windows", "arm64", ArchX64) {
		t.Fatal("Windows ARM64 应允许 x64 Java 仿真")
	}
	if !isJavaArchCompatible("windows", "arm64", ArchAarch64) {
		t.Fatal("Windows ARM64 应允许原生 ARM64 Java")
	}
	if isJavaArchCompatible("linux", "arm64", ArchX64) {
		t.Fatal("Linux ARM64 不应允许 x64 Java")
	}
	if isJavaArchCompatible("windows", "arm64", ArchX86) {
		t.Fatal("Windows ARM64 的 32 位 x86 不应被当作可用 64 位 Java")
	}
}

// TestValidateZuluDownloadURL 验证归档地址 host 白名单。
func TestValidateZuluDownloadURL(t *testing.T) {
	cases := []struct {
		url  string
		ok   bool
		name string
	}{
		{url: "https://cdn.azul.com/zulu/bin/a.tar.gz", ok: true, name: "CDN"},
		{url: "https://api.azul.com/zulu/bin/a.tar.gz", ok: true, name: "API"},
		{url: "https://example.com/a.tar.gz", ok: false, name: "白名单外"},
		{url: "http://cdn.azul.com/a.tar.gz", ok: false, name: "非 HTTPS"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			appErr := validateZuluDownloadURL(testCase.url)
			if testCase.ok && appErr != nil {
				t.Fatalf("期望通过，实际失败：%v", appErr)
			}
			if !testCase.ok && appErr == nil {
				t.Fatal("期望拒绝，实际通过")
			}
		})
	}
}

// TestZuluVersionString 验证版本数组拼接。
func TestZuluVersionString(t *testing.T) {
	if got := zuluVersionString([]int{21, 0, 13, 0, 3}); got != "21.0.13.0.3" {
		t.Fatalf("版本串 = %q", got)
	}
	if got := zuluVersionString(nil); got != "" {
		t.Fatalf("空数组应返回空串，实际 %q", got)
	}
}

// TestRuntimeHomeDirectory 验证 macOS 的 Contents/Home 会被提升为运行时根。
func TestRuntimeHomeDirectory(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "Contents", "Home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatalf("创建测试目录失败：%v", err)
	}
	got := runtimeHomeDirectory(root)
	if goruntime.GOOS == "darwin" {
		if got != home {
			t.Fatalf("运行时根 = %q，期望 %q", got, home)
		}
		return
	}
	if got != root {
		t.Fatalf("非 macOS 不应提升目录，实际 %q", got)
	}
}
