package launch

import (
	"path/filepath"
	"testing"
)

func TestForgeNeedsModLauncherCompatibility(t *testing.T) {
	cases := []struct {
		mcVersion    string
		forgeVersion string
		want         bool
	}{
		{"1.16.3", "34.1.26", false},
		{"1.16.3", "34.1.27", true},
		{"1.16.3", "34.1.42", true},
		{"1.16.4", "35.1.4", true},
		{"1.16.4", "35.1.37", true},
		{"1.16.5", "36.2.25", true},
		{"1.16.5", "36.2.26", false},
		{"1.16.5", "36.2.42", false},
		{"1.15.2", "31.2.62", false},
	}
	for _, testCase := range cases {
		if got := ForgeNeedsModLauncherCompatibility(testCase.mcVersion, testCase.forgeVersion); got != testCase.want {
			t.Fatalf("ForgeNeedsModLauncherCompatibility(%q, %q) = %v，期望 %v",
				testCase.mcVersion, testCase.forgeVersion, got, testCase.want)
		}
	}
}

func TestModLauncherCompatibilityNeededReadsVersionMetadata(t *testing.T) {
	root := t.TempDir()
	const affected = "1.16.4-forge-35.1.37"
	writeVersionJSON(t, root, affected, `{"id":"`+affected+`","type":"release","mainClass":"cpw.mods.modlauncher.Launcher","libraries":[{"name":"cpw.mods:modlauncher:8.0.9"}]}`)
	if !ModLauncherCompatibilityNeeded(root, affected) {
		t.Fatal("Forge 1.16.4 + ModLauncher 8.0.9 应判定需要兼容替换")
	}
	const fixed = "1.16.5-forge-36.2.42"
	writeVersionJSON(t, root, fixed, `{"id":"`+fixed+`","type":"release","mainClass":"cpw.mods.modlauncher.Launcher","libraries":[{"name":"cpw.mods:modlauncher:8.1.3"}]}`)
	if ModLauncherCompatibilityNeeded(root, fixed) {
		t.Fatal("Forge 1.16.5 36.2.42 的 ModLauncher 8.1.3 不应再被替换")
	}
}

func TestBuildLaunchPlanReplacesOldModLauncherForAffectedForge(t *testing.T) {
	root := t.TempDir()
	writeVersionJSON(t, root, "1.16.4", `{"id":"1.16.4","type":"release","mainClass":"net.minecraft.client.main.Main"}`)
	writeClientJar(t, root, "1.16.4", "1.16.4")
	writeLibraryJar(t, root, ModLauncherCompatRelativePath)

	const versionID = "1.16.4-forge-35.1.37"
	merged := &mergedVersion{
		ID:           versionID,
		MainClass:    "cpw.mods.modlauncher.Launcher",
		ClientJarID:  "1.16.4",
		InheritChain: []string{"1.16.4"},
		Libraries: []libraryJSON{
			{Name: "cpw.mods:modlauncher:8.0.9"},
		},
	}
	plan, planErr := buildLaunchPlan(root, root, versionID, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建计划失败: %v", planErr)
	}
	foundOriginal := false
	foundCompat := false
	for _, entry := range plan.ClassPathEntries {
		switch filepath.Base(entry) {
		case "1.16.4.jar":
			foundOriginal = true
		case "modlauncher-8.1.3.jar":
			foundCompat = true
		case "modlauncher-8.0.9.jar":
			t.Fatalf("classpath 不应包含旧 ModLauncher：%v", plan.ClassPathEntries)
		}
	}
	if !foundOriginal || !foundCompat {
		t.Fatalf("classpath 应包含原版 jar 与 ModLauncher 8.1.3，实际 %v", plan.ClassPathEntries)
	}
}
