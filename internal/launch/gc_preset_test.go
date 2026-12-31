package launch

import (
	"strings"
	"testing"
)

func containsArg(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestJVMPresetArgumentsStandardReturnsNothing(t *testing.T) {
	for _, preset := range []string{"", "standard", "STANDARD", " standard "} {
		args, problem := jvmPresetArguments(preset, 21, 4096)
		if problem != "" {
			t.Fatalf("preset %q 不应报错，得到: %s", preset, problem)
		}
		if len(args) != 0 {
			t.Fatalf("preset %q 应返回空参数，得到: %v", preset, args)
		}
	}
}

func TestJVMPresetArgumentsAikarHeapAdaptive(t *testing.T) {
	small, problem := jvmPresetArguments("aikar", 17, 8192)
	if problem != "" {
		t.Fatalf("Java 17 + 8GB 不应报错: %s", problem)
	}
	for _, want := range []string{
		"-XX:+UseG1GC",
		"-XX:G1HeapRegionSize=8M",
		"-XX:G1NewSizePercent=30",
		"-XX:G1MaxNewSizePercent=40",
		"-XX:G1ReservePercent=20",
		"-XX:InitiatingHeapOccupancyPercent=15",
		"-XX:G1MixedGCLiveThresholdPercent=90",
	} {
		if !containsArg(small, want) {
			t.Errorf("8GB 堆应包含 %s，实际: %v", want, small)
		}
	}

	large, problem := jvmPresetArguments("aikar", 17, 16*1024)
	if problem != "" {
		t.Fatalf("Java 17 + 16GB 不应报错: %s", problem)
	}
	for _, want := range []string{
		"-XX:+UseG1GC",
		"-XX:G1HeapRegionSize=16M",
		"-XX:G1NewSizePercent=40",
		"-XX:G1MaxNewSizePercent=50",
		"-XX:G1ReservePercent=15",
		"-XX:InitiatingHeapOccupancyPercent=20",
		"-XX:G1MixedGCLiveThresholdPercent=85",
	} {
		if !containsArg(large, want) {
			t.Errorf("16GB 堆应包含 %s，实际: %v", want, large)
		}
	}
}

func TestJVMPresetArgumentsAikarRejectsLegacyJava(t *testing.T) {
	if _, problem := jvmPresetArguments("aikar", 7, 2048); !strings.Contains(problem, "Java 7") {
		t.Fatalf("Java 7 应被拒绝并说明版本，得到: %q", problem)
	}
	// 未知版本不阻断，按可用参数输出。
	if args, problem := jvmPresetArguments("aikar", 0, 2048); problem != "" || len(args) == 0 {
		t.Fatalf("未知 Java 版本不应阻断，得到 args=%v problem=%q", args, problem)
	}
}

func TestJVMPresetArgumentsZGCByJavaVersion(t *testing.T) {
	if _, problem := jvmPresetArguments("zgc", 8, 4096); !strings.Contains(problem, "Java 8") || !strings.Contains(problem, "Java 11") {
		t.Fatalf("Java 8 应被拒绝并说明需要 Java 11，得到: %q", problem)
	}

	cases := []struct {
		major int
		want  []string
		deny  []string
	}{
		{major: 11, want: []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+UseZGC"}, deny: []string{"-XX:+ZGenerational"}},
		{major: 14, want: []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+UseZGC"}, deny: []string{"-XX:+ZGenerational"}},
		{major: 15, want: []string{"-XX:+UseZGC"}, deny: []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+ZGenerational"}},
		{major: 20, want: []string{"-XX:+UseZGC"}, deny: []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+ZGenerational"}},
		{major: 21, want: []string{"-XX:+UseZGC", "-XX:+ZGenerational"}, deny: []string{"-XX:+UnlockExperimentalVMOptions"}},
		{major: 22, want: []string{"-XX:+UseZGC", "-XX:+ZGenerational"}, deny: []string{"-XX:+UnlockExperimentalVMOptions"}},
		{major: 23, want: []string{"-XX:+UseZGC"}, deny: []string{"-XX:+ZGenerational", "-XX:+UnlockExperimentalVMOptions"}},
		{major: 0, want: []string{"-XX:+UseZGC"}, deny: []string{"-XX:+ZGenerational", "-XX:+UnlockExperimentalVMOptions"}},
	}
	for _, tc := range cases {
		args, problem := jvmPresetArguments("zgc", tc.major, 4096)
		if problem != "" {
			t.Fatalf("Java %d 不应报错: %s", tc.major, problem)
		}
		for _, want := range tc.want {
			if !containsArg(args, want) {
				t.Errorf("Java %d 应包含 %s，实际: %v", tc.major, want, args)
			}
		}
		for _, deny := range tc.deny {
			if containsArg(args, deny) {
				t.Errorf("Java %d 不应包含 %s，实际: %v", tc.major, deny, args)
			}
		}
	}
}

func TestJVMPresetArgumentsShenandoahByJavaVersion(t *testing.T) {
	if _, problem := jvmPresetArguments("shenandoah", 8, 4096); !strings.Contains(problem, "Java 8") || !strings.Contains(problem, "Java 12") {
		t.Fatalf("Java 8 应被拒绝并说明需要 Java 12，得到: %q", problem)
	}
	if _, problem := jvmPresetArguments("shenandoah", 11, 4096); problem == "" {
		t.Fatal("Java 11 应被拒绝")
	}

	args, problem := jvmPresetArguments("shenandoah", 12, 4096)
	if problem != "" || !containsArg(args, "-XX:+UnlockExperimentalVMOptions") || !containsArg(args, "-XX:+UseShenandoahGC") {
		t.Fatalf("Java 12 应带实验开关，得到 args=%v problem=%q", args, problem)
	}
	args, problem = jvmPresetArguments("shenandoah", 15, 4096)
	if problem != "" || containsArg(args, "-XX:+UnlockExperimentalVMOptions") || !containsArg(args, "-XX:+UseShenandoahGC") {
		t.Fatalf("Java 15 不应带实验开关，得到 args=%v problem=%q", args, problem)
	}
}

func TestJVMPresetArgumentsUnknownPresetFallsBackToEmpty(t *testing.T) {
	args, problem := jvmPresetArguments("nonexistent", 21, 4096)
	if problem != "" || len(args) != 0 {
		t.Fatalf("未知预设应回退空参数且不阻断，得到 args=%v problem=%q", args, problem)
	}
}
