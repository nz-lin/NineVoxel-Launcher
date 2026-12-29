package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyLoaderCompatibilityArgumentsForBootstrapLauncher(t *testing.T) {
	plan := &LaunchPlan{MainClass: bootstrapLauncherMainClass}
	applyLoaderCompatibilityArguments(plan, t.TempDir(), 17)
	if len(plan.JVMMajorArgs) != 2 ||
		plan.JVMMajorArgs[0].Value != "--add-exports" ||
		plan.JVMMajorArgs[1].Value != bootstrapLauncherModuleExport {
		t.Fatalf("应补上 BootstrapLauncher 模块导出参数：%+v", plan.JVMMajorArgs)
	}
	// 重复应用不应叠加第二份参数。
	applyLoaderCompatibilityArguments(plan, t.TempDir(), 17)
	if len(plan.JVMMajorArgs) != 2 {
		t.Fatalf("兼容参数不应重复追加：%+v", plan.JVMMajorArgs)
	}
	// Java 8 不认识 --add-exports，不应添加。
	java8 := &LaunchPlan{MainClass: bootstrapLauncherMainClass}
	applyLoaderCompatibilityArguments(java8, t.TempDir(), 8)
	if len(java8.JVMMajorArgs) != 0 {
		t.Fatalf("Java 8 不应添加 --add-exports：%+v", java8.JVMMajorArgs)
	}
}

func TestApplyLoaderCompatibilityArgumentsForForgeBootstrap(t *testing.T) {
	core := t.TempDir()
	plan := &LaunchPlan{MainClass: forgeBootstrapMainClass}
	applyLoaderCompatibilityArguments(plan, core, 17)
	if len(plan.JVMMajorArgs) != 1 ||
		plan.JVMMajorArgs[0].Value != "-DlibraryDirectory="+filepath.Join(core, "libraries") {
		t.Fatalf("应为 ForgeBootstrap 补 libraryDirectory：%+v", plan.JVMMajorArgs)
	}
	// 版本 JSON 已声明时保持原值，不覆盖。
	existing := &LaunchPlan{
		MainClass:    forgeBootstrapMainClass,
		JVMMajorArgs: []ArgumentPart{{Value: "-DlibraryDirectory=D:/already/declared"}},
	}
	applyLoaderCompatibilityArguments(existing, core, 17)
	if len(existing.JVMMajorArgs) != 1 || !strings.Contains(existing.JVMMajorArgs[0].Value, "already") {
		t.Fatalf("已有 libraryDirectory 不应被覆盖：%+v", existing.JVMMajorArgs)
	}
}

func TestResolveClientJarFallsBackToBaseVersionForOldForge(t *testing.T) {
	root := t.TempDir()
	const versionID = "1.7.2-forge-10.12.2.1161-mc172"
	writeVersionJSON(t, root, versionID, `{"id":"`+versionID+`","type":"release","mainClass":"net.minecraft.launchwrapper.Launch","libraries":[]}`)
	writeVersionJSON(t, root, "1.7.2", `{"id":"1.7.2","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "1.7.2", "1.7.2")
	merged := &mergedVersion{
		ID:          versionID,
		MainClass:   "net.minecraft.launchwrapper.Launch",
		ClientJarID: versionID,
	}
	path := resolveClientJarPath(root, merged)
	if filepath.Base(path) != "1.7.2.jar" {
		t.Fatalf("旧 Forge 应能找到原版客户端 jar，实际 %q", path)
	}
}

func TestAppendClientJarToIgnoreList(t *testing.T) {
	parts := []ArgumentPart{{Value: "-DignoreList=client-extra,${version_name}.jar"}}
	clientJar := filepath.Join("C:", "NineVoxel", "versions", "1.20.1", "1.20.1.jar")
	got := appendClientJarToIgnoreList(parts, clientJar)
	want := "-DignoreList=client-extra,${version_name}.jar,1.20.1.jar"
	if len(got) != 1 || got[0].Value != want {
		t.Fatalf("ignoreList 应补上真实客户端 jar 文件名，实际 %q", got[0].Value)
	}
	again := appendClientJarToIgnoreList(got, clientJar)
	if again[0].Value != want {
		t.Fatalf("重复调用不应追加第二份文件名，实际 %q", again[0].Value)
	}
}

func TestAppendNeoForgeIgnorePrefix(t *testing.T) {
	parts := []ArgumentPart{{Value: "-DignoreList=client-extra,${version_name}.jar"}}
	classPath := []string{
		filepath.Join("C:", "NineVoxel", "libraries", "net", "neoforged", "neoforge", "21.8.57", "neoforge-21.8.57-client.jar"),
	}
	got := appendNeoForgeIgnorePrefix(parts, classPath)
	want := "-DignoreList=client-extra,${version_name}.jar,neoforge-"
	if len(got) != 1 || got[0].Value != want {
		t.Fatalf("NeoForge 的 ignoreList 应补 neoforge- 前缀，实际 %q", got[0].Value)
	}
	again := appendNeoForgeIgnorePrefix(got, classPath)
	if again[0].Value != want {
		t.Fatalf("重复调用不应追加第二次，实际 %q", again[0].Value)
	}
	// Forge 的 classpath 不含 neoforge- 文件，不能改它的 ignoreList。
	forgeParts := []ArgumentPart{{Value: "-DignoreList=client-extra,forge-"}}
	forge := appendNeoForgeIgnorePrefix(forgeParts, []string{filepath.Join("libraries", "forge-1.20.1-47.1.0-universal.jar")})
	if forge[0].Value != "-DignoreList=client-extra,forge-" {
		t.Fatalf("Forge 的 ignoreList 不应被改动，实际 %q", forge[0].Value)
	}
	already := []ArgumentPart{{Value: "-DignoreList=client-extra,neoforge-"}}
	kept := appendNeoForgeIgnorePrefix(already, classPath)
	if kept[0].Value != "-DignoreList=client-extra,neoforge-" {
		t.Fatalf("已包含 neoforge- 前缀时不应改动，实际 %q", kept[0].Value)
	}
}

func TestFindNeoForgeClientResourceJar(t *testing.T) {
	root := t.TempDir()
	const resourceRelative = "libraries/net/minecraft/client/1.21.9-20250930.151910/client-1.21.9-20250930.151910-extra.jar"
	absolute := filepath.Join(root, filepath.FromSlash(resourceRelative))
	if err := os.MkdirAll(filepath.Dir(absolute), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(absolute, []byte("resource-jar"), 0o644); err != nil {
		t.Fatal(err)
	}
	merged := &mergedVersion{InheritChain: []string{"neoforge-21.9.16-beta", "1.21.9"}}
	got := findNeoForgeClientResourceJar(root, merged)
	if got == "" || filepath.Base(got) != "client-1.21.9-20250930.151910-extra.jar" {
		t.Fatalf("应找到 1.21.9 的 client-extra jar，实际 %q", got)
	}
	// 其它 Minecraft 版本的资源 jar 不能被选中。
	other := filepath.Join(root, "libraries", "net", "minecraft", "client", "1.21.8-20250717.133445", "client-1.21.8-20250717.133445-extra.jar")
	if err := os.MkdirAll(filepath.Dir(other), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	got = findNeoForgeClientResourceJar(root, merged)
	if got == "" || !strings.Contains(got, "1.21.9-20250930.151910") {
		t.Fatalf("应只匹配继承链中的 1.21.9，实际 %q", got)
	}
}

func TestLoaderVersionAtLeast(t *testing.T) {
	cases := []struct {
		value string
		want  bool
	}{
		{"21.8.57", false},
		{"21.9", true},
		{"21.9.16-beta", true},
		{"21.10.64", true},
		{"26.4.1.7-beta", true},
		{"20.6.144", false},
	}
	for _, testCase := range cases {
		if got := loaderVersionAtLeast(testCase.value, "21.9"); got != testCase.want {
			t.Fatalf("loaderVersionAtLeast(%q, 21.9) = %v，期望 %v", testCase.value, got, testCase.want)
		}
	}
}

func TestAppendLegacyFmlJvmProperties(t *testing.T) {
	clientJar := filepath.Join("C:", "NineVoxel", "versions", "1.6.4", "1.6.4.jar")
	parts := appendLegacyFmlJvmProperties(nil, "net.minecraft.launchwrapper.Launch", clientJar)
	if len(parts) != 3 {
		t.Fatalf("旧版 LaunchWrapper 应补 3 个属性，实际 %+v", parts)
	}
	if parts[0].Value != "-Dminecraft.client.jar="+clientJar ||
		parts[1].Value != "-Dfml.ignoreInvalidMinecraftCertificates=true" ||
		parts[2].Value != "-Dfml.ignorePatchDiscrepancies=true" {
		t.Fatalf("旧版 FML 属性内容不正确：%+v", parts)
	}
	again := appendLegacyFmlJvmProperties(parts, "net.minecraft.launchwrapper.Launch", clientJar)
	if len(again) != 3 {
		t.Fatalf("重复调用不应追加属性，实际 %+v", again)
	}
	// 现代主类不添加旧属性。
	modern := appendLegacyFmlJvmProperties(nil, "net.minecraft.client.main.Main", clientJar)
	if len(modern) != 0 {
		t.Fatalf("现代主类不应添加旧版 FML 属性：%+v", modern)
	}
	// 用户已指定忽略开关时保留其值。
	existing := appendLegacyFmlJvmProperties([]ArgumentPart{{Value: "-Dfml.ignorePatchDiscrepancies=false"}},
		"net.minecraft.launchwrapper.Launch", clientJar)
	found := false
	for _, part := range existing {
		if part.Value == "-Dfml.ignorePatchDiscrepancies=true" {
			t.Fatal("不应覆盖用户已指定的 fml.ignorePatchDiscrepancies")
		}
		if part.Value == "-Dfml.ignorePatchDiscrepancies=false" {
			found = true
		}
	}
	if !found {
		t.Fatal("用户属性应保留")
	}
}

func TestAppendLegacyForgeSortingTweak(t *testing.T) {
	forge172 := &mergedVersion{ID: "1.7.2-forge-10.12.2.1161-mc172", MainClass: "net.minecraft.launchwrapper.Launch"}
	got := appendLegacyForgeSortingTweak(nil, forge172)
	if len(got) != 2 || got[0].Value != "--tweakClass" ||
		got[1].Value != "com.ninezhou.ninevoxel.legacyfix.LegacySortBootstrap" {
		t.Fatalf("Forge 1.7.2 应追加安全排序 tweaker：%+v", got)
	}
	again := appendLegacyForgeSortingTweak(got, forge172)
	if len(again) != 2 {
		t.Fatalf("不应重复追加 tweaker：%+v", again)
	}
	for _, merged := range []*mergedVersion{
		{ID: "1.7.10-forge-10.13.4.1614", MainClass: "net.minecraft.launchwrapper.Launch"},
		{ID: "1.7.2-forge-10.12.2.1161-mc172", MainClass: "net.minecraft.client.main.Main"},
	} {
		if unchanged := appendLegacyForgeSortingTweak(nil, merged); len(unchanged) != 0 {
			t.Fatalf("不应改动 %s / %s：%+v", merged.ID, merged.MainClass, unchanged)
		}
	}
}
