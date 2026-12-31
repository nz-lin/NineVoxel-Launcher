package loader

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeEmbeddedForgeInstaller(t *testing.T, profile, version map[string]any, extras map[string][]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "installer.jar")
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
	profileBody, _ := json.Marshal(profile)
	versionBody, _ := json.Marshal(version)
	write("install_profile.json", profileBody)
	write("version.json", versionBody)
	for name, body := range extras {
		write(name, body)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestPlanForgeInstallAcceptsEmbeddedMavenSpecZero 覆盖 Forge 1.12.2 的官方格式：
// spec 0、无 processors，加载器 jar 内嵌在 maven/，仍须按 version.json 声明的
// SHA-1 校验并进入计划产物；其它有 URL 的库保持正常下载。
func TestPlanForgeInstallAcceptsEmbeddedMavenSpecZero(t *testing.T) {
	const mc = "1.12.2"
	const versionID = "1.12.2-forge-14.23.5.2864"
	const artifactPath = "net/minecraftforge/forge/1.12.2-14.23.5.2864/forge-1.12.2-14.23.5.2864.jar"
	payload := []byte("embedded official forge universal")
	digest := sha1.Sum(payload)
	sha := hex.EncodeToString(digest[:])
	version := map[string]any{
		"id": versionID, "inheritsFrom": mc, "mainClass": "net.minecraft.launchwrapper.Launch",
		"libraries": []map[string]any{
			{
				"name": "net.minecraftforge:forge:1.12.2-14.23.5.2864",
				"downloads": map[string]any{"artifact": map[string]any{
					"path": artifactPath, "url": "", "sha1": sha, "size": len(payload),
				}},
			},
			{
				"name": "net.minecraft:launchwrapper:1.12",
				"downloads": map[string]any{"artifact": map[string]any{
					"path": "net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar",
					"url":  "https://libraries.minecraft.net/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar",
					"sha1": strings.Repeat("b", 40), "size": 1234,
				}},
			},
		},
	}
	profile := map[string]any{
		"spec": 0, "profile": "forge", "version": versionID, "minecraft": mc,
		"libraries": []any{},
	}
	root, vanillaJar := prepareRoot(t, mc)
	installer := writeEmbeddedForgeInstaller(t, profile, version, map[string][]byte{"maven/" + artifactPath: payload})
	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("1.12.2 内嵌 Maven 安装器应可规划：%s", planErr.Message)
	}
	defer CleanupTempDir(plan)
	if plan.VersionID != versionID || plan.LoaderVersion != "14.23.5.2864" || plan.MCVersion != mc {
		t.Fatalf("计划标识异常：%+v", plan)
	}
	if len(plan.Processors) != 0 || len(plan.ExtractedArtifacts) != 1 {
		t.Fatalf("内嵌库格式不应执行 processor 或漏记解出文件：processors=%d extracted=%v", len(plan.Processors), plan.ExtractedArtifacts)
	}
	if len(plan.Libraries) != 1 || plan.Libraries[0].ArtifactID != "loader-library/libraries/net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar" {
		t.Fatalf("应只下载声明了官方 URL 的库，不能重复下载内嵌 jar：%+v", plan.Libraries)
	}
	extracted, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(plan.ExtractedArtifacts[0])))
	if err != nil || string(extracted) != string(payload) {
		t.Fatalf("内嵌加载器 jar 未正确写入：%v", err)
	}
}

func TestPlanForgeInstallRejectsEmbeddedLibraryHashMismatch(t *testing.T) {
	const mc = "1.12.2"
	const versionID = "1.12.2-forge-14.23.5.2864"
	const artifactPath = "net/minecraftforge/forge/1.12.2-14.23.5.2864/forge-1.12.2-14.23.5.2864.jar"
	version := map[string]any{
		"id": versionID, "inheritsFrom": mc, "mainClass": "net.minecraft.launchwrapper.Launch",
		"libraries": []map[string]any{{
			"name": "net.minecraftforge:forge:1.12.2-14.23.5.2864",
			"downloads": map[string]any{"artifact": map[string]any{
				"path": artifactPath, "url": "", "sha1": strings.Repeat("f", 40), "size": 1,
			}},
		}},
	}
	profile := map[string]any{
		"spec": 0, "profile": "forge", "version": versionID, "minecraft": mc,
		"libraries": []any{},
	}
	root, vanillaJar := prepareRoot(t, mc)
	installer := writeEmbeddedForgeInstaller(t, profile, version, map[string][]byte{"maven/" + artifactPath: []byte("tampered")})
	_, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr == nil || !strings.Contains(planErr.Message, "校验失败") {
		t.Fatalf("声明的内嵌库 SHA-1 不符必须拒绝，实际 %v", planErr)
	}
	target := filepath.Join(root, "libraries", filepath.FromSlash(artifactPath))
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("校验失败不得提交缓存文件：%v", err)
	}
}
