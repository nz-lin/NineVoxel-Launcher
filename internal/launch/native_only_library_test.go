package launch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLibraryIsNativeOnly 验证只有 natives 分类器、没有主制品的库被识别，
// 而普通库、缺少 downloads 的历史库以及 classifier 非 natives 的库不误判。
func TestLibraryIsNativeOnly(t *testing.T) {
	cases := []struct {
		name string
		lib  libraryJSON
		want bool
	}{
		{
			name: "旧式 natives 映射且无 artifact",
			lib: libraryJSON{
				Name:      "org.lwjgl.lwjgl:lwjgl-platform:2.9.1",
				Downloads: &libraryDownloadsJSON{Classifiers: map[string]*downloadArtifactJSON{"natives-windows": {Path: "natives-windows.jar"}}},
				Natives:   map[string]string{"windows": "natives-windows"},
			},
			want: true,
		},
		{
			name: "仅 natives 分类器且无 natives 映射",
			lib: libraryJSON{
				Name:      "example:platform:1.0",
				Downloads: &libraryDownloadsJSON{Classifiers: map[string]*downloadArtifactJSON{"natives-windows-64": {Path: "natives-windows-64.jar"}}},
			},
			want: true,
		},
		{
			name: "有主 artifact 的普通库",
			lib: libraryJSON{
				Name:      "com.google.guava:guava:15.0",
				Downloads: &libraryDownloadsJSON{Artifact: &downloadArtifactJSON{Path: "com/google/guava/guava/15.0/guava-15.0.jar"}},
			},
			want: false,
		},
		{
			name: "有主 artifact 同时带 natives",
			lib: libraryJSON{
				Name:      "org.lwjgl:lwjgl:3.3.3",
				Downloads: &libraryDownloadsJSON{Artifact: &downloadArtifactJSON{Path: "org/lwjgl/lwjgl/3.3.3/lwjgl-3.3.3.jar"}, Classifiers: map[string]*downloadArtifactJSON{"natives-windows": {Path: "natives.jar"}}},
				Natives:   map[string]string{"windows": "natives-windows"},
			},
			want: false,
		},
		{
			name: "没有 downloads 的历史 Maven 坐标库",
			lib:  libraryJSON{Name: "net.minecraft:launchwrapper:1.12"},
			want: false,
		},
		{
			name: "空 downloads",
			lib:  libraryJSON{Name: "example:empty:1.0", Downloads: &libraryDownloadsJSON{}},
			want: false,
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := libraryIsNativeOnly(testCase.lib); got != testCase.want {
				t.Fatalf("libraryIsNativeOnly = %v，期望 %v", got, testCase.want)
			}
		})
	}
}

// TestCheckLibrariesSkipsNativeOnlyMainJar 验证只含 natives 分类器的库不要求
// 存在虚构的主 JAR；普通缺失库仍被计入。
func TestCheckLibrariesSkipsNativeOnlyMainJar(t *testing.T) {
	root := t.TempDir()
	writeLibraryJar(t, root, "libraries/com/google/guava/guava/15.0/guava-15.0.jar")
	libraries := []libraryJSON{
		{Name: "com.google.guava:guava:15.0"},
		{
			Name: "org.lwjgl.lwjgl:lwjgl-platform:2.9.1",
			Downloads: &libraryDownloadsJSON{Classifiers: map[string]*downloadArtifactJSON{
				"natives-windows": {Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1-natives-windows.jar"},
			}},
			Natives: map[string]string{"windows": "natives-windows"},
		},
		{Name: "org.ow2.asm:asm:9.5"},
	}

	required, present, missing, warnings := checkLibraries(root, libraries)
	if required != 2 || present != 1 {
		t.Fatalf("required/present = %d/%d，期望 2/1（native-only 不计入）", required, present)
	}
	if len(missing) != 1 || missing[0] != "libraries/org/ow2/asm/asm/9.5/asm-9.5.jar" {
		t.Fatalf("missing = %v，期望只含普通缺失库 asm", missing)
	}
	if len(warnings) != 0 {
		t.Fatalf("不应产生警告，实际 %v", warnings)
	}
}

// TestBuildLaunchPlanSkipsNativeOnlyLibraries 验证旧版本只有 natives 分类器
// 的库不会被当作缺失依赖阻塞启动，也不会以虚构主 JAR 进入 classpath。
func TestBuildLaunchPlanSkipsNativeOnlyLibraries(t *testing.T) {
	root := t.TempDir()
	id := "1.7.10"
	nativesDir := filepath.Join(joinGamePath(root, dirNatives))
	if err := os.MkdirAll(nativesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 目录存在且非空才算 natives 已就绪。
	if err := os.WriteFile(filepath.Join(nativesDir, "lwjgl.dll"), []byte("native"), 0o644); err != nil {
		t.Fatal(err)
	}

	libraries := []libraryJSON{
		{Name: "com.google.guava:guava:15.0"},
		{
			Name: "org.lwjgl.lwjgl:lwjgl-platform:2.9.1",
			Natives: map[string]string{
				"linux": "natives-linux", "osx": "natives-osx", "windows": "natives-windows",
			},
			Downloads: &libraryDownloadsJSON{Classifiers: map[string]*downloadArtifactJSON{
				"natives-linux":   {Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1-natives-linux.jar"},
				"natives-osx":     {Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1-natives-osx.jar"},
				"natives-windows": {Path: "org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1-natives-windows.jar"},
			}},
		},
	}
	writeVersionJSON(t, root, id, `{"id":"1.7.10","type":"release","mainClass":"net.minecraft.client.main.Main","libraries":[]}`)
	writeClientJar(t, root, id, id)
	writeLibraryJar(t, root, "libraries/com/google/guava/guava/15.0/guava-15.0.jar")

	merged := &mergedVersion{ID: id, MainClass: "net.minecraft.client.main.Main", ClientJarID: id, Libraries: libraries}
	plan, planErr := buildLaunchPlan(root, root, id, merged, nil, nil)
	if planErr != nil {
		t.Fatalf("构建启动计划失败: %v", planErr)
	}
	if !plan.SafeToLaunch {
		t.Fatalf("原始库均就位时不应被 native-only 库阻塞：%+v", plan.Warnings)
	}
	for _, warning := range plan.Warnings {
		if strings.Contains(warning.Message, "依赖库缺失") {
			t.Fatalf("不应出现依赖库缺失警告：%+v", warning)
		}
	}
	if len(plan.ClassPathEntries) != 2 {
		t.Fatalf("classpath 应为客户端 JAR + 1 个普通库（共 2 项），实际 %v", plan.ClassPathEntries)
	}
	for _, entry := range plan.ClassPathEntries {
		if strings.Contains(entry, "lwjgl-platform") {
			t.Fatalf("native-only 库不应进入 classpath：%v", plan.ClassPathEntries)
		}
	}
}
