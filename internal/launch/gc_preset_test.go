package launch

import (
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
		args := jvmPresetArguments(preset, 21, 4096)
		if len(args) != 0 {
			t.Fatalf("preset %q 应返回空参数，得到: %v", preset, args)
		}
	}
}

func TestJVMPresetArgumentsAikarHeapAdaptive(t *testing.T) {
	small := jvmPresetArguments("aikar", 17, 8192)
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

	large := jvmPresetArguments("aikar", 17, 16*1024)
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

func TestJVMPresetArgumentsAikarFallsBackOnLegacyJava(t *testing.T) {
	if args := jvmPresetArguments("aikar", 7, 2048); len(args) != 0 {
		t.Fatalf("Java 7 不支持 Aikar's Flags，应回退默认 GC，得到: %v", args)
	}
	// 未知版本不阻断，按可用参数输出。
	if args := jvmPresetArguments("aikar", 0, 2048); len(args) == 0 {
		t.Fatal("未知 Java 版本应输出 Aikar 参数")
	}
}

func TestJVMPresetArgumentsZGCByJavaVersion(t *testing.T) {
	for _, major := range []int{8, 10} {
		args := jvmPresetArguments("zgc", major, 4096)
		if len(args) != 0 {
			t.Fatalf("Java %d 不支持 ZGC，应回退默认 GC，得到: %v", major, args)
		}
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
		args := jvmPresetArguments("zgc", tc.major, 4096)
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
	for _, major := range []int{8, 11} {
		args := jvmPresetArguments("shenandoah", major, 4096)
		if len(args) != 0 {
			t.Fatalf("Java %d 不支持 Shenandoah，应回退默认 GC，得到: %v", major, args)
		}
	}

	args := jvmPresetArguments("shenandoah", 12, 4096)
	if !containsArg(args, "-XX:+UnlockExperimentalVMOptions") || !containsArg(args, "-XX:+UseShenandoahGC") {
		t.Fatalf("Java 12 应带实验开关，得到: %v", args)
	}
	args = jvmPresetArguments("shenandoah", 15, 4096)
	if containsArg(args, "-XX:+UnlockExperimentalVMOptions") || !containsArg(args, "-XX:+UseShenandoahGC") {
		t.Fatalf("Java 15 不应带实验开关，得到: %v", args)
	}
}

func TestJVMPresetArgumentsUnknownPresetFallsBackToEmpty(t *testing.T) {
	if args := jvmPresetArguments("nonexistent", 21, 4096); len(args) != 0 {
		t.Fatalf("未知预设应回退空参数，得到: %v", args)
	}
}
