package loader

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func legacyTestSHA1(body []byte) string {
	sum := sha1.Sum(body)
	return hex.EncodeToString(sum[:])
}

func legacyTestURLSHA1(url string) string {
	return legacyTestSHA1([]byte(url + ".sha1"))
}

func legacyTestResponse(request *http.Request, status int, body string, size int64) *http.Response {
	if size <= 0 && request.Method != http.MethodHead {
		size = int64(len(body))
	}
	return &http.Response{
		StatusCode:    status,
		Body:          io.NopCloser(strings.NewReader(body)),
		ContentLength: size,
		Header:        make(http.Header),
		Request:       request,
	}
}

// buildLegacyForgeInstaller 生成只含 install_profile.json 与内嵌 universal jar 的旧版安装器。
func buildLegacyForgeInstaller(t *testing.T, profile map[string]any, universalEntry string, universalBytes []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "forge-legacy-installer.jar")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	write := func(name string, body []byte) {
		entry, createErr := archive.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write(body); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	encodedProfile, _ := json.Marshal(profile)
	write("install_profile.json", encodedProfile)
	if universalEntry != "" {
		write(universalEntry, universalBytes)
	}
	if closeErr := archive.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if closeErr := file.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return path
}

// legacyProfile 构造与真实 1.7.10 安装器同形的 install + versionInfo 配置。
func legacyProfile(mc, loaderVersion, legacyID string, libraries []map[string]any) (profile map[string]any, entry, installPath, coordinate string) {
	coordinate = mc + "-" + loaderVersion
	installPath = "net.minecraftforge:forge:" + coordinate
	entry = "forge-" + coordinate + "-universal.jar"
	profile = map[string]any{
		"install": map[string]any{
			"profileName": "Forge",
			"target":      legacyID,
			"path":        installPath,
			"version":     "Forge " + loaderVersion,
			"filePath":    entry,
			"minecraft":   mc,
		},
		"versionInfo": map[string]any{
			"id":                 legacyID,
			"inheritsFrom":       mc,
			"mainClass":          "net.minecraft.launchwrapper.Launch",
			"minecraftArguments": "--username ${auth_player_name} --tweakClass cpw.mods.fml.common.launcher.FMLTweaker",
			"libraries":          libraries,
		},
	}
	return profile, entry, installPath, coordinate
}

func legacyMockMetadata(t *testing.T, universalArtifactURL string, universalBytes []byte) {
	t.Helper()
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		url := request.URL.String()
		if strings.HasSuffix(url, ".sha1") {
			value := legacyTestURLSHA1(url)
			if url == universalArtifactURL+".sha1" {
				value = legacyTestSHA1(universalBytes)
			}
			return legacyTestResponse(request, http.StatusOK, value, 0), nil
		}
		if request.Method == http.MethodHead {
			return legacyTestResponse(request, http.StatusOK, "", 2048), nil
		}
		return legacyTestResponse(request, http.StatusNotFound, "", 0), nil
	})
}

// TestPlanForgeInstallLegacyDoesNotProbeMissingChecksums 复现 1.7.2 等旧 Forge
// 的依赖：versionInfo 没有 SHA-1，且 lwjgl-platform 只有 natives 分类器。
// 规划阶段不得请求 .sha1，也不得为 natives 基库构造下载项。
func TestPlanForgeInstallLegacyDoesNotProbeMissingChecksums(t *testing.T) {
	const mc = "1.7.2"
	root, vanillaJar := prepareRoot(t, mc)
	installPath := "net.minecraftforge:forge:1.7.2-10.12.2.1161-mc172"
	libraries := []map[string]any{
		{"name": installPath, "url": "https://maven.minecraftforge.net/"},
		{"name": "net.minecraft:launchwrapper:1.9"},
		{"name": "org.lwjgl.lwjgl:lwjgl-platform:2.9.0", "natives": map[string]any{
			"windows": "natives-windows", "linux": "natives-linux", "osx": "natives-osx",
		}},
	}
	universalBytes := []byte("legacy-172-universal")
	profile, entry, _, _ := legacyProfile(mc, "10.12.2.1161-mc172", "1.7.2-Forge10.12.2.1161-mc172", libraries)
	installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
	sha1Requests := 0
	metadataTestHandler(t, func(request *http.Request) (*http.Response, error) {
		if strings.HasSuffix(request.URL.Path, ".sha1") {
			sha1Requests++
			return legacyTestResponse(request, http.StatusNotFound, "", 0), nil
		}
		if request.Method == http.MethodHead {
			return legacyTestResponse(request, http.StatusOK, "", 4096), nil
		}
		return legacyTestResponse(request, http.StatusNotFound, "", 0), nil
	})
	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("旧 Forge 无校验和依赖不应阻止规划：%s", planErr.Message)
	}
	defer CleanupTempDir(plan)
	if sha1Requests != 0 {
		t.Fatalf("旧库缺少元数据校验和时不应反查 .sha1，实际请求 %d 次", sha1Requests)
	}
	for _, item := range plan.Libraries {
		if strings.HasSuffix(item.TargetRelPath, "/lwjgl-platform-2.9.0.jar") {
			t.Fatalf("native-only 库不得构造不存在的基库下载项：%+v", item)
		}
	}
}

func TestLegacyLibraryRulesRespectCurrentPlatform(t *testing.T) {
	current := "linux"
	switch runtime.GOOS {
	case "windows":
		current = "windows"
	case "darwin":
		current = "osx"
	}
	if got, want := legacyLibraryApplies([]forgeLibraryRule{{
		Action: "allow", OS: &forgeLibraryRuleOS{Name: "osx"},
	}}), current == "osx"; got != want {
		t.Fatalf("仅 OSX 的规则判定错误：got=%v want=%v", got, want)
	}
	if got, want := legacyLibraryApplies([]forgeLibraryRule{
		{Action: "allow"},
		{Action: "disallow", OS: &forgeLibraryRuleOS{Name: current}},
	}), false; got != want {
		t.Fatalf("后置 disallow 应覆盖 allow：got=%v", got)
	}
	if legacyLibraryApplies([]forgeLibraryRule{{Action: "allow", Features: map[string]bool{"has_custom_resolution": true}}}) {
		t.Fatal("未提供的 feature 条件不得命中")
	}
	if legacyLibraryApplies([]forgeLibraryRule{{Action: "allow", OS: &forgeLibraryRuleOS{Name: current, Version: "^10\\.5\\.\\d$"}}}) {
		t.Fatal("无法判定的系统版本条件应保守不命中")
	}
	if !legacyLibraryApplies(nil) {
		t.Fatal("没有 rules 的库默认适用于当前平台")
	}
}

func TestPlanForgeInstallLegacyExtractsUniversalAndNormalizesLibraries(t *testing.T) {
	const mc = "1.7.10"
	const loaderVersion = "10.13.4.1614-1.7.10"
	universalBytes := []byte("legacy-universal-jar-payload")
	coordinate := mc + "-" + loaderVersion
	installPath := "net.minecraftforge:forge:" + coordinate
	universalArtifactURL := "https://maven.minecraftforge.net/net/minecraftforge/forge/" + coordinate + "/forge-" + coordinate + "-universal.jar"
	configSHA1 := strings.Repeat("c", 40)
	natives := map[string]any{"windows": "natives-windows", "linux": "natives-linux", "osx": "natives-osx"}
	libraries := []map[string]any{
		{"name": installPath, "url": "https://maven.minecraftforge.net/"},
		{"name": "net.minecraft:launchwrapper:1.12", "serverreq": true},
		{"name": "com.typesafe:config:1.2.1", "url": "https://maven.minecraftforge.net/", "checksums": []string{configSHA1, "7d7bc36df0989d72f2d5d057309675777acc528b"}},
		{"name": "org.lwjgl:lwjgl-platform:2.9.4", "natives": natives, "extract": map[string]any{"exclude": []string{"META-INF/"}}},
	}
	profile, entry, _, _ := legacyProfile(mc, loaderVersion, "1.7.10-Forge10.13.4.1614-1.7.10", libraries)
	installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
	root, vanillaJar := prepareRoot(t, mc)
	legacyMockMetadata(t, universalArtifactURL, universalBytes)

	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("旧版规划失败：%s", planErr.Message)
	}
	defer CleanupTempDir(plan)

	if !plan.Legacy || plan.LoaderVersion != loaderVersion || plan.MCVersion != mc {
		t.Fatalf("旧版计划元数据 = legacy:%v loader:%q mc:%q", plan.Legacy, plan.LoaderVersion, plan.MCVersion)
	}
	if plan.VersionID != "1.7.10-forge-10.13.4.1614-1.7.10" {
		t.Fatalf("VersionID = %q", plan.VersionID)
	}
	if len(plan.Processors) != 0 || len(plan.ProcessorJars) != 0 || plan.TempDir != "" {
		t.Fatalf("旧版计划不应包含 processor 或临时目录：%+v", plan)
	}

	universalRel := "libraries/net/minecraftforge/forge/" + coordinate + "/forge-" + coordinate + ".jar"
	if len(plan.ExtractedArtifacts) != 1 || plan.ExtractedArtifacts[0] != universalRel {
		t.Fatalf("ExtractedArtifacts = %v，期望 [%q]", plan.ExtractedArtifacts, universalRel)
	}
	universalAbs := filepath.Join(root, filepath.FromSlash(universalRel))
	if body, readErr := os.ReadFile(universalAbs); readErr != nil || string(body) != string(universalBytes) {
		t.Fatalf("解出的 universal jar = %q, %v", body, readErr)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(universalAbs), ".forge-universal-*"))
	if len(matches) != 0 {
		t.Fatalf("残留了临时解压文件：%v", matches)
	}

	// universal 已从安装器解出，不应再出现在下载计划里；声明了 natives 的库只
	// 取当前平台分类器，不能虚构不存在的基库。
	expectedItems := map[string]string{
		"libraries/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar":                                                     "https://libraries.minecraft.net/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar",
		"libraries/com/typesafe/config/1.2.1/config-1.2.1.jar":                                                                  "https://maven.minecraftforge.net/com/typesafe/config/1.2.1/config-1.2.1.jar",
		"libraries/org/lwjgl/lwjgl-platform/2.9.4/lwjgl-platform-2.9.4-" + legacyNativeClassifier(nativesMap(natives)) + ".jar": "https://libraries.minecraft.net/org/lwjgl/lwjgl-platform/2.9.4/lwjgl-platform-2.9.4-" + legacyNativeClassifier(nativesMap(natives)) + ".jar",
	}
	if len(plan.Libraries) != len(expectedItems) {
		t.Fatalf("下载项数量 = %d，期望 %d：%+v", len(plan.Libraries), len(expectedItems), plan.Libraries)
	}
	seenItems := map[string]bool{}
	for _, item := range plan.Libraries {
		if item.TargetRelPath == universalRel {
			t.Fatalf("universal jar 不应作为下载项：%+v", item)
		}
		wantURL, ok := expectedItems[item.TargetRelPath]
		if !ok {
			t.Fatalf("意外的下载项目标：%+v", item)
		}
		if item.SourceURI != wantURL {
			t.Fatalf("%s 的 URL = %q，期望 %q", item.TargetRelPath, item.SourceURI, wantURL)
		}
		if item.ExpectedSize <= 0 || item.TaskType != "library" {
			t.Fatalf("下载项缺少有效校验信息：%+v", item)
		}
		if item.TargetRelPath == "libraries/com/typesafe/config/1.2.1/config-1.2.1.jar" {
			if !validProfileSHA1(item.ExpectedSHA1) {
				t.Fatalf("元数据自带校验和应保留：%+v", item)
			}
		} else if item.ExpectedSHA1 != "" {
			t.Fatalf("旧版元数据未提供校验和的库不应反查或伪造哈希：%+v", item)
		}
		seenItems[item.TargetRelPath] = true
	}
	if len(seenItems) != len(expectedItems) {
		t.Fatalf("下载项去重异常：%v", seenItems)
	}

	var version map[string]any
	if err := json.Unmarshal(plan.VersionJSON, &version); err != nil {
		t.Fatalf("归一化后的版本 JSON 无法解析：%v", err)
	}
	if version["id"] != plan.VersionID || version["id"] != "1.7.10-forge-10.13.4.1614-1.7.10" {
		t.Fatalf("版本 JSON id = %v，期望规范目录名 %q", version["id"], plan.VersionID)
	}
	if version["inheritsFrom"] != mc || version["mainClass"] != "net.minecraft.launchwrapper.Launch" {
		t.Fatalf("版本 JSON 关键字段缺失：%v", version)
	}
	if arguments, _ := version["minecraftArguments"].(string); !strings.Contains(arguments, "FMLTweaker") {
		t.Fatalf("minecraftArguments 丢失：%v", version["minecraftArguments"])
	}
	versionLibraries, _ := version["libraries"].([]any)
	if len(versionLibraries) != len(libraries) {
		t.Fatalf("归一化后的 libraries 数量 = %d，期望 %d", len(versionLibraries), len(libraries))
	}
	byName := map[string]map[string]any{}
	for _, raw := range versionLibraries {
		object, _ := raw.(map[string]any)
		name, _ := object["name"].(string)
		byName[name] = object
	}
	universalDownloads, _ := byName[installPath]["downloads"].(map[string]any)
	universalArtifact, _ := universalDownloads["artifact"].(map[string]any)
	if universalArtifact == nil {
		t.Fatalf("universal 缺少 downloads.artifact：%v", byName[installPath])
	}
	if universalArtifact["path"] != "net/minecraftforge/forge/"+coordinate+"/forge-"+coordinate+".jar" ||
		universalArtifact["url"] != universalArtifactURL ||
		universalArtifact["sha1"] != legacyTestSHA1(universalBytes) ||
		int64(universalArtifact["size"].(float64)) != int64(len(universalBytes)) {
		t.Fatalf("universal 的下载声明 = %v", universalArtifact)
	}
	launchDownloads, _ := byName["net.minecraft:launchwrapper:1.12"]["downloads"].(map[string]any)
	launchArtifact, _ := launchDownloads["artifact"].(map[string]any)
	launchURL := "https://libraries.minecraft.net/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar"
	if launchArtifact["path"] != "net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar" ||
		launchArtifact["url"] != launchURL ||
		launchArtifact["sha1"] != "" ||
		int64(launchArtifact["size"].(float64)) != 2048 {
		t.Fatalf("launchwrapper 的下载声明 = %v", launchArtifact)
	}
	configDownloads, _ := byName["com.typesafe:config:1.2.1"]["downloads"].(map[string]any)
	configArtifact, _ := configDownloads["artifact"].(map[string]any)
	if configArtifact["sha1"] != configSHA1 {
		t.Fatalf("checksums 中的 SHA-1 未被采用：%v", configArtifact)
	}
	lwjglDownloads, _ := byName["org.lwjgl:lwjgl-platform:2.9.4"]["downloads"].(map[string]any)
	if _, hasBase := lwjglDownloads["artifact"]; hasBase {
		t.Fatalf("natives 库不得虚构基库 artifact：%v", lwjglDownloads)
	}
	classifiers, _ := lwjglDownloads["classifiers"].(map[string]any)
	classifier := legacyNativeClassifier(nativesMap(natives))
	classifierArtifact, _ := classifiers[classifier].(map[string]any)
	if classifierArtifact == nil || classifierArtifact["path"] != "org/lwjgl/lwjgl-platform/2.9.4/lwjgl-platform-2.9.4-"+classifier+".jar" {
		t.Fatalf("本机 natives classifier 未写入 version JSON：%v", classifiers)
	}
}

// TestPlanForgeInstallLegacyAcceptsVersionInfoIDMatchingInstallTarget 覆盖
// 1.6.1 官方安装器：versionInfo.id 为 Forge8.9.0.775，既无 MC 前缀也没有
// inheritsFrom，但与 install.target 一致，必须按安装目标确认而不是误判损坏。
func TestPlanForgeInstallLegacyAcceptsVersionInfoIDMatchingInstallTarget(t *testing.T) {
	const mc = "1.6.1"
	const loaderVersion = "8.9.0.775"
	const legacyID = "Forge8.9.0.775"
	universalBytes := []byte("forge-1.6.1-universal")
	installPath := "net.minecraftforge:minecraftforge:" + loaderVersion
	profile, entry, _, _ := legacyProfile(mc, loaderVersion, legacyID, []map[string]any{
		{"name": installPath},
	})
	profile["install"].(map[string]any)["path"] = installPath
	delete(profile["versionInfo"].(map[string]any), "inheritsFrom")
	installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
	root, vanillaJar := prepareRoot(t, mc)
	legacyMockMetadata(t, "", universalBytes)

	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("1.6.1 官方旧格式应可规划：%s", planErr.Message)
	}
	defer CleanupTempDir(plan)
	if !plan.Legacy || plan.LoaderVersion != loaderVersion ||
		plan.VersionID != "1.6.1-forge-8.9.0.775" || len(plan.ExtractedArtifacts) != 1 {
		t.Fatalf("旧 Forge 计划异常：%+v", plan)
	}
}

func nativesMap(natives map[string]any) map[string]string {
	result := make(map[string]string, len(natives))
	for key, value := range natives {
		text, _ := value.(string)
		result[key] = text
	}
	return result
}

func TestPlanForgeInstallLegacyUsesEmbeddedUniversalInsteadOfRemoteClassifierHash(t *testing.T) {
	const mc = "1.7.10"
	const loaderVersion = "10.13.4.1614-1.7.10"
	universalBytes := []byte("legacy-universal-jar-payload")
	libraries := []map[string]any{{"name": "net.minecraftforge:forge:" + mc + "-" + loaderVersion, "url": "https://maven.minecraftforge.net/"}}
	libraries[0]["checksums"] = []string{strings.Repeat("0", 40)}
	profile, entry, _, _ := legacyProfile(mc, loaderVersion, "1.7.10-Forge10.13.4.1614-1.7.10", libraries)
	installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
	root, vanillaJar := prepareRoot(t, mc)

	_, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("官方安装器内嵌 universal 不应再与远程 classifier 哈希比较: %v", planErr)
	}
	target := filepath.Join(root, "libraries", "net", "minecraftforge", "forge", mc+"-"+loaderVersion, "forge-"+mc+"-"+loaderVersion+".jar")
	if info, statErr := os.Stat(target); statErr != nil || info.Size() != int64(len(universalBytes)) {
		t.Fatalf("应从已校验的官方安装器提取内嵌 universal：%v", statErr)
	}
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(target), ".forge-universal-*"))
	if len(matches) != 0 {
		t.Fatalf("提取后残留临时文件：%v", matches)
	}
}

func TestPlanForgeInstallLegacyRejectsUnsafeOrInconsistentProfile(t *testing.T) {
	const mc = "1.7.10"
	const loaderVersion = "10.13.4.1614-1.7.10"
	universalBytes := []byte("legacy-universal-jar-payload")
	root, vanillaJar := prepareRoot(t, mc)
	cases := []struct {
		name    string
		mutate  func(profile map[string]any)
		message string
	}{
		{
			name: "path-traversal",
			mutate: func(profile map[string]any) {
				profile["install"].(map[string]any)["filePath"] = "../outside.jar"
			},
			message: "内嵌文件路径无效",
		},
		{
			name: "absolute-path",
			mutate: func(profile map[string]any) {
				profile["install"].(map[string]any)["filePath"] = "/tmp/outside.jar"
			},
			message: "内嵌文件路径无效",
		},
		{
			name: "minecraft-mismatch",
			mutate: func(profile map[string]any) {
				profile["versionInfo"].(map[string]any)["inheritsFrom"] = "1.8.9"
			},
			message: "与 Minecraft 版本不一致",
		},
		{
			name: "coordinate-minecraft-mismatch",
			mutate: func(profile map[string]any) {
				profile["install"].(map[string]any)["path"] = "net.minecraftforge:forge:1.8.9-11.15.1.2318-1.8.9"
			},
			message: "加载器版本与 Minecraft 版本不一致",
		},
		{
			name: "missing-universal-declaration",
			mutate: func(profile map[string]any) {
				profile["versionInfo"].(map[string]any)["libraries"] = []map[string]any{{"name": "net.minecraft:launchwrapper:1.12"}}
			},
			message: "缺少加载器本体",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			libraries := []map[string]any{{"name": "net.minecraftforge:forge:" + mc + "-" + loaderVersion, "checksums": []string{legacyTestSHA1(universalBytes)}}}
			profile, entry, _, _ := legacyProfile(mc, loaderVersion, "1.7.10-Forge10.13.4.1614-1.7.10", libraries)
			item.mutate(profile)
			installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
			_, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
			if planErr == nil || !strings.Contains(planErr.Message, item.message) {
				t.Fatalf("期望错误包含 %q，实际 %v", item.message, planErr)
			}
		})
	}
}

func TestPlanForgeInstallRejectsMalformedInstallProfile(t *testing.T) {
	root, vanillaJar := prepareRoot(t, "1.7.10")
	cases := []struct {
		name    string
		profile map[string]any
		message string
	}{
		{
			name:    "legacy-missing-versionInfo",
			profile: map[string]any{"install": map[string]any{"path": "net.minecraftforge:forge:1.7.10-10.13.4.1614-1.7.10", "filePath": "u.jar", "minecraft": "1.7.10"}},
			message: "格式异常",
		},
		{
			name:    "unknown-spec",
			profile: map[string]any{"spec": 2, "version": "1.7.10-forge-10.13.4.1614-1.7.10", "minecraft": "1.7.10"},
			message: "缺少版本描述",
		},
		{
			name:    "not-a-profile",
			profile: map[string]any{"hello": "world"},
			message: "格式异常",
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			installer := buildLegacyForgeInstaller(t, item.profile, "", nil)
			_, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
			if planErr == nil || !strings.Contains(planErr.Message, item.message) {
				t.Fatalf("期望错误包含 %q，实际 %v", item.message, planErr)
			}
		})
	}
}

func TestPlanForgeInstallLegacyRejectsNonForgeKind(t *testing.T) {
	const mc = "1.7.10"
	const loaderVersion = "10.13.4.1614-1.7.10"
	universalBytes := []byte("legacy-universal-jar-payload")
	libraries := []map[string]any{{"name": "net.minecraftforge:forge:" + mc + "-" + loaderVersion, "checksums": []string{legacyTestSHA1(universalBytes)}}}
	profile, entry, _, _ := legacyProfile(mc, loaderVersion, "1.7.10-Forge10.13.4.1614-1.7.10", libraries)
	installer := buildLegacyForgeInstaller(t, profile, entry, universalBytes)
	root, vanillaJar := prepareRoot(t, mc)
	_, planErr := PlanForgeInstall(context.Background(), KindNeoForge, root, installer, vanillaJar, testSelector)
	if planErr == nil || !strings.Contains(planErr.Message, "旧的安装格式") {
		t.Fatalf("NeoForge 不应走旧版 Forge 流程，实际 %v", planErr)
	}
}

func TestLegacyChecksumSHA1IgnoresMD5AndPicksSHA1(t *testing.T) {
	sha := strings.Repeat("a", 40)
	if got := legacyChecksumSHA1([]string{"7d7bc36df0989d72f2d5d057309675777", strings.ToUpper(sha)}); got != sha {
		t.Fatalf("legacyChecksumSHA1 = %q，期望 %q", got, sha)
	}
	if got := legacyChecksumSHA1([]string{"", "not-a-hash"}); got != "" {
		t.Fatalf("无效 checksums 应返回空串，实际 %q", got)
	}
}
