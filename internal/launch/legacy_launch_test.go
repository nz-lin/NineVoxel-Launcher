package launch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func prepareLegacyNatives(t *testing.T, root string) string {
	t.Helper()
	nativesDir := joinGamePath(root, dirNatives)
	if err := os.MkdirAll(nativesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nativesDir, "lwjgl64.dll"), []byte("native"), 0o644); err != nil {
		t.Fatal(err)
	}
	return nativesDir
}

func findArgumentValueAfter(t *testing.T, parts []ArgumentPart, key string) string {
	t.Helper()
	for index := 0; index+1 < len(parts); index++ {
		if parts[index].Value == key {
			return parts[index+1].Value
		}
	}
	t.Fatalf("未找到参数 %q，实际 %v", key, argumentValues(parts))
	return ""
}

func countJavaLibraryPathArgs(parts []ArgumentPart) int {
	count := 0
	for _, part := range parts {
		if strings.HasPrefix(part.Value, "-Djava.library.path=") {
			count++
		}
	}
	return count
}

// TestLegacyLaunchInjectsJavaLibraryPathAndOfflineSession 覆盖 1.4.7/1.5.2/1.6.4
// 形态：没有 arguments.jvm、旧式 minecraftArguments 含 ${auth_session}。
func TestLegacyLaunchInjectsJavaLibraryPathAndOfflineSession(t *testing.T) {
	root := t.TempDir()
	id := "1.6.4"
	writeVersionJSON(t, root, id, `{"id":"1.6.4","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, id, id)
	nativesDir := prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID:                 id,
		MainClass:          "net.minecraft.client.main.Main",
		ClientJarID:        id,
		MinecraftArguments: "--username ${auth_player_name} --session ${auth_session} --version ${version_name} --gameDir ${game_directory}",
	}
	identity := AccountIdentity{Username: "OfflineSteve", UUID: "0123456789abcdef0123456789abcdef"}

	plan, planErr := buildLaunchPlanWithIdentity(root, root, id, merged, nil, nil, identity)
	if planErr != nil {
		t.Fatalf("构建旧版启动计划失败: %v", planErr)
	}
	if !plan.SafeToLaunch || len(plan.UnresolvedPlaceholders) != 0 {
		t.Fatalf("旧版计划应可启动且无未解析占位符: safe=%v unresolved=%v warnings=%v", plan.SafeToLaunch, plan.UnresolvedPlaceholders, plan.Warnings)
	}
	if got := countJavaLibraryPathArgs(plan.JVMMajorArgs); got != 1 {
		t.Fatalf("旧版应恰好补充一条 java.library.path，实际 %d: %v", got, argumentValues(plan.JVMMajorArgs))
	}
	wantFlag := "-Djava.library.path=" + nativesDir
	if plan.JVMMajorArgs[0].Value != wantFlag || plan.JVMMajorArgs[0].Source != argumentSourceLauncher {
		t.Fatalf("JVM 基线首项 = %+v，期望 %q（launcher 来源）", plan.JVMMajorArgs[0], wantFlag)
	}
	if got := findArgumentValueAfter(t, plan.GameArguments, "--username"); got != identity.Username {
		t.Fatalf("用户名参数 = %q，期望 %q", got, identity.Username)
	}
	if got := findArgumentValueAfter(t, plan.GameArguments, "--session"); got != "-" {
		t.Fatalf("离线 auth_session = %q，期望非空离线占位 \"-\"", got)
	}
}

// TestLegacyAuthSessionOnlineFormatAndPreviewRedaction 验证在线旧版会话格式及
// 位置参数形式在预览中不会被泄露。1.4.7/1.5.2 的第二个位置参数没有 --session 前缀。
func TestLegacyAuthSessionOnlineFormatAndPreviewRedaction(t *testing.T) {
	root := t.TempDir()
	id := "1.5.2"
	writeVersionJSON(t, root, id, `{"id":"1.5.2","type":"release","mainClass":"net.minecraft.launchwrapper.Launch"}`)
	writeClientJar(t, root, id, id)
	prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID:                 id,
		MainClass:          "net.minecraft.launchwrapper.Launch",
		ClientJarID:        id,
		MinecraftArguments: "${auth_player_name} ${auth_session} --gameDir ${game_directory} --assetsDir ${game_assets}",
	}
	const token = "secret-access-token-987"
	identity := AccountIdentity{
		Username:    "OnlineAlex",
		UUID:        "01234567-89ab-cdef-0123-456789abcdef",
		AccessToken: token,
		UserType:    "msa",
	}
	plan, planErr := buildLaunchPlanWithIdentity(root, root, id, merged, nil, nil, identity)
	if planErr != nil {
		t.Fatalf("构建在线旧版启动计划失败: %v", planErr)
	}
	if !plan.SafeToLaunch || len(plan.UnresolvedPlaceholders) != 0 {
		t.Fatalf("在线旧版计划应可启动: safe=%v unresolved=%v warnings=%v", plan.SafeToLaunch, plan.UnresolvedPlaceholders, plan.Warnings)
	}
	wantSession := "token:" + token + ":0123456789abcdef0123456789abcdef"
	gotSession := findArgumentValueAfter(t, plan.GameArguments, identity.Username)
	if gotSession != wantSession {
		t.Fatalf("auth_session 位置参数 = %q，期望 %q", gotSession, wantSession)
	}
	if got := findArgumentValueAfter(t, plan.GameArguments, "--gameDir"); got != root {
		t.Fatalf("位置参数错位：--gameDir 的值 = %q，期望 %q", got, root)
	}

	// 旧入口预览（buildLaunchPlanPreview）必须把含敏感占位符的整个参数遮盖。
	preview := buildLaunchPlanPreview(plan, id)
	foundRedacted := false
	for _, part := range preview.GameArguments {
		if strings.Contains(part.Value, token) || strings.Contains(part.Value, "token:") {
			t.Fatalf("启动计划预览泄露会话令牌: %+v", preview.GameArguments)
		}
		if part.Value == "***" && part.Redacted {
			foundRedacted = true
		}
	}
	if !foundRedacted {
		t.Fatalf("启动计划预览应把敏感会话参数显示为 ***: %+v", preview.GameArguments)
	}
	// 面向界面的摘要路径同样必须遮盖，包括没有 --session 前缀的位置参数。
	summary := summarizeArgumentParts(plan.GameArguments)
	foundSummaryRedacted := false
	for _, part := range summary {
		if strings.Contains(part.Value, token) || strings.Contains(part.Value, "token:") {
			t.Fatalf("参数摘要泄露会话令牌: %+v", summary)
		}
		if part.Value == "***" && part.Redacted {
			foundSummaryRedacted = true
		}
	}
	if !foundSummaryRedacted {
		t.Fatalf("参数摘要应遮盖敏感会话参数: %+v", summary)
	}
}

// TestModernExplicitJavaLibraryPathIsNotDuplicated 验证现代版本 arguments.jvm
// 已提供 natives 路径时不再重复补一条。
func TestModernExplicitJavaLibraryPathIsNotDuplicated(t *testing.T) {
	root := t.TempDir()
	id := "1.13.2"
	writeVersionJSON(t, root, id, `{"id":"1.13.2","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, id, id)
	nativesDir := prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID:          id,
		MainClass:   "net.minecraft.client.main.Main",
		ClientJarID: id,
		JVMMajorArguments: []json.RawMessage{
			json.RawMessage(`"-Djava.library.path=${natives_directory}"`),
			json.RawMessage(`"-Xmx1G"`),
		},
	}
	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建现代启动计划失败: %v", planErr)
	}
	if got := countJavaLibraryPathArgs(plan.JVMMajorArgs); got != 1 {
		t.Fatalf("现代版本已有 library.path 时不应重复注入，实际 %d: %v", got, argumentValues(plan.JVMMajorArgs))
	}
	wantFlag := "-Djava.library.path=" + nativesDir
	if plan.JVMMajorArgs[0].Value != wantFlag || plan.JVMMajorArgs[0].Source != argumentSourceArgumentsJVM {
		t.Fatalf("现代版本原生参数被改写: %+v，期望 %q（arguments.jvm 来源）", plan.JVMMajorArgs[0], wantFlag)
	}
	if len(plan.JVMMajorArgs) != 2 || plan.JVMMajorArgs[1].Value != "-Xmx1G" {
		t.Fatalf("现代版本其余 JVM 参数不应改变: %+v", plan.JVMMajorArgs)
	}
}

// TestCustomJvmArgumentsWithoutLibraryPathGetSupplemented 验证“按结果补齐”
// 而不是按版本号判断：有 JVM 参数但遗漏 library.path 的旧式/自定义版本仍能启动。
func TestCustomJvmArgumentsWithoutLibraryPathGetSupplemented(t *testing.T) {
	root := t.TempDir()
	id := "1.12.2-forge-custom"
	writeVersionJSON(t, root, id, `{"id":"1.12.2-forge-custom","type":"release","mainClass":"net.minecraft.launchwrapper.Launch"}`)
	writeClientJar(t, root, id, id)
	nativesDir := prepareLegacyNatives(t, root)
	merged := &mergedVersion{
		ID:          id,
		MainClass:   "net.minecraft.launchwrapper.Launch",
		ClientJarID: id,
		JVMMajorArguments: []json.RawMessage{
			json.RawMessage(`"-Xmx1G"`),
		},
		Libraries: []libraryJSON{{
			Name:      "org.lwjgl.lwjgl:lwjgl-platform:2.9.1",
			Natives:   map[string]string{"windows": "natives-windows"},
			Downloads: &libraryDownloadsJSON{Classifiers: map[string]*downloadArtifactJSON{"natives-windows": {Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1-natives-windows.jar"}}},
		}},
	}
	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建自定义版本启动计划失败: %v", planErr)
	}
	if got := countJavaLibraryPathArgs(plan.JVMMajorArgs); got != 1 {
		t.Fatalf("有 JVM 参数但缺少 library.path 时应补一条，实际 %d: %v", got, argumentValues(plan.JVMMajorArgs))
	}
	wantFlag := "-Djava.library.path=" + nativesDir
	if plan.JVMMajorArgs[0].Value != wantFlag || plan.JVMMajorArgs[1].Value != "-Xmx1G" {
		t.Fatalf("补入的原生路径应在已有 JVM 参数之前且不改写原参数: %+v", plan.JVMMajorArgs)
	}
	if !plan.SafeToLaunch {
		t.Fatalf("补齐实际 natives 路径后应可启动: %+v", plan.Warnings)
	}
}
