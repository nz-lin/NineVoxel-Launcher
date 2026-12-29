package launch

import (
	"path/filepath"
	"testing"
)

// TestBuildLaunchPlanPrioritizesForgePatchedClient 验证 Forge 26.1+ 的补丁客户端
// 必须先于原版客户端进入 classpath，且不能再作为普通库重复出现。
func TestBuildLaunchPlanPrioritizesForgePatchedClient(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "26.1", `{"id":"26.1","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "26.1", "26.1")
	const universalRel = "libraries/net/minecraftforge/forge/26.1-62.0.9/forge-26.1-62.0.9-universal.jar"
	const patchedRel = "libraries/net/minecraftforge/forge/26.1-62.0.9/forge-26.1-62.0.9-client.jar"
	writeLibraryJar(t, root, universalRel)
	writeLibraryJar(t, root, patchedRel)

	const versionID = "26.1-forge-62.0.9"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "net.minecraftforge.bootstrap.ForgeBootstrap",
		ClientJarID:  versionID,
		InheritChain: []string{"26.1"},
		Libraries: []libraryJSON{
			{Name: "net.minecraftforge:forge:26.1-62.0.9:universal"},
			{Name: "net.minecraftforge:forge:26.1-62.0.9:client"},
		},
	}

	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	if len(plan.ClassPathEntries) != 3 {
		t.Fatalf("classpath 应为补丁客户端、原版客户端、universal 共 3 项，实际 %v", plan.ClassPathEntries)
	}
	if got := filepath.Base(plan.ClassPathEntries[0]); got != "forge-26.1-62.0.9-client.jar" {
		t.Fatalf("首项应为 Forge 补丁客户端，实际 %q", got)
	}
	if got := filepath.Base(plan.ClassPathEntries[1]); got != "26.1.jar" {
		t.Fatalf("第二项应为原版客户端，实际 %q", got)
	}
	if got := filepath.Base(plan.ClassPathEntries[2]); got != "forge-26.1-62.0.9-universal.jar" {
		t.Fatalf("第三项应为 Forge universal，实际 %q", got)
	}
}

// TestBuildLaunchPlanUsesProductionClasspathForFML10 验证 FML 10 启动时
// 不把 NeoForge 私有制品放入 JVM classpath，让 GameLocator 走 production 路径。
func TestBuildLaunchPlanUsesProductionClasspathForFML10(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "26.4.1", `{"id":"26.4.1","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "26.4.1", "26.4.1")
	const universalRel = "libraries/net/neoforged/neoforge/26.4.1.7-beta/neoforge-26.4.1.7-beta-universal.jar"
	const patchedRel = "libraries/net/neoforged/minecraft-client-patched/26.4.1.7-beta/minecraft-client-patched-26.4.1.7-beta.jar"
	writeLibraryJar(t, root, universalRel)
	writeLibraryJar(t, root, patchedRel)

	const versionID = "neoforge-26.4.1.7-beta"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "net.neoforged.fml.startup.Client",
		ClientJarID:  versionID,
		InheritChain: []string{"26.4.1"},
	}

	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	if len(plan.ClassPathEntries) != 1 || filepath.Base(plan.ClassPathEntries[0]) != "26.4.1.jar" {
		t.Fatalf("FML 10 production 的 classpath 只应包含原版 jar，实际 %v", plan.ClassPathEntries)
	}
}

// TestBuildLaunchPlanFML10IgnoresClientAliasAndResourceJar 覆盖 21.9.16-beta：
// client.jar、universal.jar、client-extra.jar 都在磁盘上时也不能进入 classpath。
func TestBuildLaunchPlanFML10IgnoresClientAliasAndResourceJar(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "1.21.9", `{"id":"1.21.9","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "1.21.9", "1.21.9")
	for _, relative := range []string{
		"libraries/net/neoforged/neoforge/21.9.16-beta/neoforge-21.9.16-beta-client.jar",
		"libraries/net/neoforged/neoforge/21.9.16-beta/neoforge-21.9.16-beta-universal.jar",
		"libraries/net/minecraft/client/1.21.9-20250930.151910/client-1.21.9-20250930.151910-extra.jar",
	} {
		writeLibraryJar(t, root, relative)
	}

	const versionID = "neoforge-21.9.16-beta"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "net.neoforged.fml.startup.Client",
		ClientJarID:  versionID,
		InheritChain: []string{"1.21.9"},
	}
	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	if len(plan.ClassPathEntries) != 1 || filepath.Base(plan.ClassPathEntries[0]) != "1.21.9.jar" {
		t.Fatalf("21.9 的 FML 10 production classpath 只应包含原版 jar，实际 %v", plan.ClassPathEntries)
	}
}

// TestBuildLaunchPlanNeoForgeRuntimeJarsAreOptionalForDamagedInstalls 验证缺失的
// 运行期制品不会被凭空加入 classpath；启动前检查仍会暴露真实缺库。
func TestBuildLaunchPlanNeoForgeRuntimeJarsAreOptionalForDamagedInstalls(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "26.4.1", `{"id":"26.4.1","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "26.4.1", "26.4.1")
	const versionID = "neoforge-26.4.1.7-beta"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "net.neoforged.fml.startup.Client",
		ClientJarID:  versionID,
		InheritChain: []string{"26.4.1"},
	}
	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	if len(plan.ClassPathEntries) != 1 || filepath.Base(plan.ClassPathEntries[0]) != "26.4.1.jar" {
		t.Fatalf("缺补丁客户端时应退回原版客户端，实际 %v", plan.ClassPathEntries)
	}
}

// TestBuildLaunchPlanKeepsNeoForgeLegacyBootstrapRuntimeJars 验证 21.1–21.8
// 仍使用 BootstrapLauncher 的 NeoForge 版本保留补丁客户端与 universal 注入。
func TestBuildLaunchPlanKeepsNeoForgeLegacyBootstrapRuntimeJars(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "1.21.8", `{"id":"1.21.8","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "1.21.8", "1.21.8")
	const universalRel = "libraries/net/neoforged/neoforge/21.8.57/neoforge-21.8.57-universal.jar"
	const clientRel = "libraries/net/neoforged/neoforge/21.8.57/neoforge-21.8.57-client.jar"
	writeLibraryJar(t, root, universalRel)
	writeLibraryJar(t, root, clientRel)

	const versionID = "neoforge-21.8.57"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "cpw.mods.bootstraplauncher.BootstrapLauncher",
		ClientJarID:  versionID,
		InheritChain: []string{"1.21.8"},
	}
	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	if len(plan.ClassPathEntries) != 3 {
		t.Fatalf("classpath 应为原版、NeoForge client 别名、universal 共 3 项，实际 %v", plan.ClassPathEntries)
	}
	if got := filepath.Base(plan.ClassPathEntries[1]); got != "neoforge-21.8.57-client.jar" {
		t.Fatalf("第二项应为 NeoForge client 别名，实际 %q", got)
	}
}
