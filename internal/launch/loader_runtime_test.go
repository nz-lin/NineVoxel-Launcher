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

// TestBuildLaunchPlanAddsNeoForgeRuntimeJars 验证 NeoForge 未在版本 JSON 中声明的
// 补丁客户端排在原版之后、universal 补在库末尾；该顺序让 FML 识别正式安装。
func TestBuildLaunchPlanAddsNeoForgeRuntimeJars(t *testing.T) {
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
	if len(plan.ClassPathEntries) != 3 {
		t.Fatalf("classpath 应为原版客户端、NeoForge 补丁客户端和 universal 共 3 项，实际 %v", plan.ClassPathEntries)
	}
	if got := filepath.Base(plan.ClassPathEntries[0]); got != "26.4.1.jar" {
		t.Fatalf("首项应为原版客户端，实际 %q", got)
	}
	if got := filepath.Base(plan.ClassPathEntries[1]); got != "minecraft-client-patched-26.4.1.7-beta.jar" {
		t.Fatalf("第二项应为 NeoForge 补丁客户端，实际 %q", got)
	}
	if got := filepath.Base(plan.ClassPathEntries[2]); got != "neoforge-26.4.1.7-beta-universal.jar" {
		t.Fatalf("第三项应为 NeoForge universal，实际 %q", got)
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

// TestBuildLaunchPlanAcceptsNeoForgeClientAlias 验证 21.9.x beta 这类直接产出
// neoforge-<version>-client.jar 的安装方式也能把补丁客户端排到原版之后。
func TestBuildLaunchPlanAcceptsNeoForgeClientAlias(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "1.21.9", `{"id":"1.21.9","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "1.21.9", "1.21.9")
	const universalRel = "libraries/net/neoforged/neoforge/21.9.16-beta/neoforge-21.9.16-beta-universal.jar"
	const clientRel = "libraries/net/neoforged/neoforge/21.9.16-beta/neoforge-21.9.16-beta-client.jar"
	writeLibraryJar(t, root, universalRel)
	writeLibraryJar(t, root, clientRel)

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
	if len(plan.ClassPathEntries) != 3 {
		t.Fatalf("classpath 应为原版、NeoForge client 别名、universal 共 3 项，实际 %v", plan.ClassPathEntries)
	}
	if got := filepath.Base(plan.ClassPathEntries[1]); got != "neoforge-21.9.16-beta-client.jar" {
		t.Fatalf("第二项应为 NeoForge client 别名，实际 %q", got)
	}
}
