package launch

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/lwjgl2arm64"
)

func TestBuildLaunchPlanUsesArm64LWJGL2Jars(t *testing.T) {
	root := t.TempDir()
	versionDir := filepath.Join(root, "versions", "1.7.10")
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{
  "id": "1.7.10",
  "type": "release",
  "mainClass": "net.minecraft.client.main.Main",
  "assets": "1.7.10",
  "minecraftArguments": "--username ${auth_player_name}",
  "libraries": [
    {"name": "org.lwjgl.lwjgl:lwjgl:2.9.1"},
    {"name": "org.lwjgl.lwjgl:lwjgl_util:2.9.1"},
    {"name": "org.lwjgl.lwjgl:lwjgl-platform:2.9.1", "natives": {"osx": "natives-osx"}},
    {"name": "net.java.jinput:jinput:2.0.5"},
    {"name": "net.java.jinput:jinput-platform:2.0.5", "natives": {"osx": "natives-osx"}},
    {"name": "org.apache.commons:commons-lang3:3.1"}
  ]
}`
	if err := os.WriteFile(filepath.Join(versionDir, "1.7.10.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "1.7.10.jar"), []byte("client"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 只放替换后的 3 个主 jar + commons-lang3，不放任何旧 x86 jar。
	relJars := []string{
		"org/lwjgl/lwjgl/lwjgl/2.9.4+legacyfabric.18/lwjgl-2.9.4+legacyfabric.18.jar",
		"org/lwjgl/lwjgl/lwjgl_util/2.9.4+legacyfabric.18/lwjgl_util-2.9.4+legacyfabric.18.jar",
		"net/java/jinput/jinput/2.0.9/jinput-2.0.9.jar",
		"org/apache/commons/commons-lang3/3.1/commons-lang3-3.1.jar",
	}
	for _, rel := range relJars {
		absolute := filepath.Join(root, "libraries", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(absolute, []byte("jar"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	outcome := loadMergedVersion(root, "1.7.10")
	if outcome.merged == nil {
		t.Fatalf("合并版本加载失败: %s", outcome.reason)
	}
	overlay := &lwjgl2Arm64OverlayContext{
		RootDir:    root,
		NativesDir: filepath.Join(root, "natives"),
	}
	plan, planErr := buildLaunchPlanInternal(root, root, "1.7.10", outcome.merged, nil, nil, AccountIdentity{}, overlay)
	if planErr != nil {
		t.Fatalf("构建启动计划失败: %s", planErr.Message)
	}
	argText := strings.Join(plan.ClassPathEntries, string(os.PathListSeparator))
	for _, want := range []string{"lwjgl-2.9.4+legacyfabric.18.jar", "lwjgl_util-2.9.4+legacyfabric.18.jar", "jinput-2.0.9.jar", "commons-lang3-3.1.jar"} {
		if !strings.Contains(argText, want) {
			t.Errorf("启动参数缺少 %s\n实际参数: %s", want, argText)
		}
	}
	for _, notWant := range []string{"lwjgl-2.9.1.jar", "jinput-2.0.5.jar"} {
		if strings.Contains(argText, notWant) {
			t.Errorf("启动参数仍包含旧库 %s", notWant)
		}
	}
}

func TestLegacyLWJGL2Arm64DYLDEnv(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("legacyLWJGL2Arm64DYLDEnv 仅在 macOS 注入 DYLD_LIBRARY_PATH")
	}
	home := t.TempDir()
	binDir := filepath.Join(home, "jre", "bin")
	serverDir := filepath.Join(home, "jre", "lib", "server")
	libDir := filepath.Join(home, "jre", "lib")
	for _, dir := range []string{binDir, serverDir, libDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	javaPath := filepath.Join(binDir, "java")
	if err := os.WriteFile(javaPath, []byte("#!/bin/sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	nativesDir := t.TempDir()

	// 无 arm64 标记文件时原样返回。
	baseEnv := []string{"PATH=/usr/bin", "DYLD_LIBRARY_PATH=/custom"}
	if got := legacyLWJGL2Arm64DYLDEnv(baseEnv, javaPath, nativesDir); len(got) != 2 || got[1] != "DYLD_LIBRARY_PATH=/custom" {
		t.Fatalf("无标记文件时不应修改环境: %v", got)
	}

	// 写入非空标记后注入 jre/lib/server + jre/lib + natives，并保留已有路径且不重复键。
	marker := filepath.Join(nativesDir, lwjgl2arm64.LegacyLWJGLNativesDirMarker)
	if err := os.WriteFile(marker, []byte("dylib"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := legacyLWJGL2Arm64DYLDEnv(baseEnv, javaPath, nativesDir)
	var dyldValues []string
	for _, item := range got {
		if strings.HasPrefix(item, "DYLD_LIBRARY_PATH=") {
			dyldValues = append(dyldValues, strings.TrimPrefix(item, "DYLD_LIBRARY_PATH="))
		}
	}
	if len(dyldValues) != 1 {
		t.Fatalf("DYLD_LIBRARY_PATH 键数量 = %d，期望 1", len(dyldValues))
	}
	parts := strings.Split(dyldValues[0], string(os.PathListSeparator))
	resolvedServer, _ := filepath.EvalSymlinks(serverDir)
	resolvedLib, _ := filepath.EvalSymlinks(libDir)
	resolvedNatives, _ := filepath.EvalSymlinks(nativesDir)
	wantPrefix := []string{resolvedServer, resolvedLib, nativesDir}
	_ = resolvedNatives
	if len(parts) < 3 || strings.Join(parts[:3], "|") != strings.Join(wantPrefix, "|") {
		t.Fatalf("DYLD_LIBRARY_PATH 前缀顺序不符: %v，期望前缀 %v", parts, wantPrefix)
	}
	if parts[len(parts)-1] != "/custom" {
		t.Fatalf("原有 DYLD_LIBRARY_PATH 未保留: %v", parts)
	}
}
