package loader

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/artifact"
)

func TestInstallerCoordinates(t *testing.T) {
	tests := []struct {
		kind      Kind
		mc        string
		version   string
		group     string
		coord     string
		fileName  string
		versionID string
	}{
		{KindForge, "1.20.1", "47.3.12", "", "1.20.1-47.3.12", "forge-1.20.1-47.3.12-installer.jar", "1.20.1-forge-47.3.12"},
		{KindNeoForge, "1.20.1", "47.1.106", "forge", "1.20.1-47.1.106", "forge-1.20.1-47.1.106-installer.jar", "1.20.1-forge-47.1.106"},
		{KindNeoForge, "1.21.1", "21.1.80", "neoforge", "21.1.80", "neoforge-21.1.80-installer.jar", "neoforge-21.1.80"},
		{KindNeoForge, "26.3", "26.3.0.101", "neoforge", "26.3.0.101", "neoforge-26.3.0.101-installer.jar", "neoforge-26.3.0.101"},
	}
	for _, test := range tests {
		group, coord, fileName, versionID, err := installerCoordinates(test.kind, test.mc, test.version)
		if err != nil || group != test.group || coord != test.coord || fileName != test.fileName || versionID != test.versionID {
			t.Errorf("installerCoordinates(%q, %q, %q) = %q, %q, %q, %q, %v", test.kind, test.mc, test.version, group, coord, fileName, versionID, err)
		}
	}
	if _, _, _, _, err := installerCoordinates(KindFabric, "1.21.4", "0.16.14"); err == nil {
		t.Fatal("Fabric must not resolve an installer")
	}
}

func TestForgeCatalogUnavailableRange(t *testing.T) {
	for _, mc := range []string{"1.1", "1.2.5", "1.4.7", "1.5", "1.5.1"} {
		if !forgeCatalogUnavailable(mc) {
			t.Errorf("Forge %s 没有官方安装器，应标记为不可用", mc)
		}
	}
	for _, mc := range []string{"1.5.2", "1.6.1", "1.10.2", "1.21.4", "26.1.2"} {
		if forgeCatalogUnavailable(mc) {
			t.Errorf("Forge %s 不应被静态预检拦截", mc)
		}
	}
}

func TestForgeInstallUnsupportedBlocksOnlyMissingInstallerVersions(t *testing.T) {
	if message, unsupported := forgeInstallUnsupported("1.5.1"); !unsupported || !strings.Contains(message, "没有可用的官方安装器") {
		t.Fatalf("Forge 1.5.1 应提示无官方安装器：message=%q unsupported=%v", message, unsupported)
	}
	if _, unsupported := forgeInstallUnsupported("1.5.2"); unsupported {
		t.Fatal("Forge 1.5.2 已有官方安装器，应由旧 FML 兼容流程支持")
	}
	if _, unsupported := forgeInstallUnsupported("1.6.1"); unsupported {
		t.Fatal("Forge 1.6.1 不应被能力预检拒绝")
	}
}

func TestLegacyFMLGameLibrariesFor152(t *testing.T) {
	t.Setenv("NINEVOXEL_LEGACY_FML_BASE_URL", "")
	if libraries := LegacyFMLGameLibraries("1.5.1"); len(libraries) != 0 {
		t.Fatalf("1.5.1 不应有旧 FML 资产：%+v", libraries)
	}
	libraries := LegacyFMLGameLibraries("1.5.2")
	if len(libraries) != 6 {
		t.Fatalf("Forge 1.5.2 应有 6 个旧 FML 兼容文件，实际 %d", len(libraries))
	}
	seen := map[string]bool{}
	for _, library := range libraries {
		if library.URL != legacyFMLBaseURL+library.Name ||
			!validProfileSHA1(library.SHA1) || library.Size <= 0 ||
			!strings.HasPrefix(library.TargetRelPath, "libraries/legacy-fml/1.5.2/") {
			t.Fatalf("旧 FML 资产定义不完整：%+v", library)
		}
		seen[library.Name] = true
	}
	for _, name := range []string{"argo-small-3.2.jar", "deobfuscation_data_1.5.2.zip", "scala-library.jar"} {
		if !seen[name] {
			t.Fatalf("缺少旧 FML 文件 %s", name)
		}
	}
}

func TestLegacyFMLGameLibrariesBaseURL(t *testing.T) {
	tests := []struct {
		name    string
		env     string
		wantURL string
	}{
		{name: "默认使用自建镜像", env: "", wantURL: "https://file.ninevoxel.ninezhou.com/fmllibs/"},
		{name: "自定义镜像自动补末尾斜杠", env: " https://mirror.example/fmllibs ", wantURL: "https://mirror.example/fmllibs/"},
		{name: "自定义镜像保留已有末尾斜杠", env: "https://mirror.example/files/", wantURL: "https://mirror.example/files/"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("NINEVOXEL_LEGACY_FML_BASE_URL", test.env)
			libraries := LegacyFMLGameLibraries("1.5.2")
			if len(libraries) != 6 {
				t.Fatalf("Forge 1.5.2 应有 6 个旧 FML 兼容文件，实际 %d", len(libraries))
			}
			for _, library := range libraries {
				if want := test.wantURL + library.Name; library.URL != want {
					t.Fatalf("旧 FML 文件 %s 下载地址 = %q，期望 %q", library.Name, library.URL, want)
				}
			}
		})
	}
}

func TestPrepareInstallerStopsUnavailableForgeBeforeNetwork(t *testing.T) {
	appErr := func() *Error {
		_, result := PrepareInstaller(context.Background(), KindForge, "1.5.1", "7.7.2.682", testSelector)
		return result
	}()
	if appErr == nil || appErr.Code != ErrorCodeUnavailable || appErr.Retryable {
		t.Fatalf("旧 Forge 预检应为不可重试的不可用错误，实际 %+v", appErr)
	}
}

func TestPrepareInstallerMapsOfficial404ToUnavailable(t *testing.T) {
	root := t.TempDir()
	originalRoot := installerDataRoot
	installerDataRoot = func() (string, *artifact.Error) { return root, nil }
	t.Cleanup(func() { installerDataRoot = originalRoot })
	metadataTestStatusClient(t, map[string]metadataReply{
		forgeMavenMetadataURL: {status: http.StatusOK, body: `<metadata><versioning><versions></versions></versioning></metadata>`},
	})
	_, appErr := PrepareInstaller(context.Background(), KindForge, "1.5.2", "7.8.1.738", testSelector)
	if appErr == nil || appErr.Code != ErrorCodeUnavailable || appErr.Retryable {
		t.Fatalf("官方 Maven 404 应标为不可用而非网络重试，实际 %+v", appErr)
	}
}

func TestParseSHA1(t *testing.T) {
	want := strings.Repeat("a", 40)
	for _, body := range []string{want, "  " + strings.ToUpper(want) + "  archive.jar\n", "sha1=" + want} {
		got, err := parseSHA1([]byte(body))
		if err != nil || got != want {
			t.Errorf("parseSHA1(%q) = %q, %v", body, got, err)
		}
	}
	for _, body := range []string{"", "not a checksum", strings.Repeat("g", 40)} {
		if _, err := parseSHA1([]byte(body)); err == nil {
			t.Errorf("accepted invalid checksum %q", body)
		}
	}
}

func TestPrepareInstallerResolvesLegacyForgePromotionAliases(t *testing.T) {
	cases := []struct {
		mc        string
		alias     string
		canonical string
		checksum  string
	}{
		{"1.7.10", "10.13.4.1614", "10.13.4.1614-1.7.10", strings.Repeat("a", 40)},
		{"1.8.9", "11.15.1.2318", "11.15.1.2318-1.8.9", strings.Repeat("b", 40)},
		{"1.9.4", "12.17.0.2317", "12.17.0.2317-1.9.4", strings.Repeat("c", 40)},
	}
	for _, item := range cases {
		t.Run(item.mc, func(t *testing.T) {
			root := t.TempDir()
			originalRoot := installerDataRoot
			installerDataRoot = func() (string, *artifact.Error) { return root, nil }
			t.Cleanup(func() { installerDataRoot = originalRoot })

			coordinate := item.mc + "-" + item.canonical
			installerURL := "https://maven.minecraftforge.net/net/minecraftforge/forge/" + coordinate +
				"/forge-" + coordinate + "-installer.jar"
			metadataTestStatusClient(t, map[string]metadataReply{
				forgeMavenMetadataURL: {status: http.StatusOK, body: `<metadata><versioning><versions><version>` +
					coordinate + `</version></versions></versioning></metadata>`},
				installerURL + ".sha1": {status: http.StatusOK, body: item.checksum},
				installerURL:           {status: http.StatusOK, size: 1234567},
			})

			for _, requested := range []string{item.alias, item.canonical} {
				installer, appErr := PrepareInstaller(context.Background(), KindForge, item.mc, requested, testSelector)
				if appErr != nil {
					t.Fatalf("PrepareInstaller(%q, testSelector) 失败：%v", requested, appErr)
				}
				if installer.LoaderVersion != item.canonical {
					t.Fatalf("LoaderVersion = %q，期望 %q", installer.LoaderVersion, item.canonical)
				}
				expectedVersionID := item.mc + "-forge-" + item.canonical
				if installer.VersionID != expectedVersionID || installer.Plan.VersionID != expectedVersionID {
					t.Fatalf("VersionID = %q / plan %q，期望 %q", installer.VersionID, installer.Plan.VersionID, expectedVersionID)
				}
				if len(installer.Plan.Items) != 1 {
					t.Fatalf("安装器下载项数量 = %d", len(installer.Plan.Items))
				}
				downloadItem := installer.Plan.Items[0]
				if downloadItem.SourceURI != installerURL {
					t.Fatalf("%q 解析后的 URL = %q，期望 %q", requested, downloadItem.SourceURI, installerURL)
				}
				if downloadItem.ExpectedSHA1 != item.checksum || downloadItem.ExpectedSize != 1234567 {
					t.Fatalf("下载校验信息 = %+v", downloadItem)
				}
				if downloadItem.ArtifactID != "forge/installer/"+item.canonical {
					t.Fatalf("ArtifactID = %q", downloadItem.ArtifactID)
				}
				if installer.InstallerPath == "" || !strings.HasPrefix(installer.InstallerPath, root) {
					t.Fatalf("InstallerPath = %q，应位于测试数据根 %q 下", installer.InstallerPath, root)
				}
			}
		})
	}
}
