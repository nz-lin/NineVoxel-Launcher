package mcmeta

import (
	"strings"
	"testing"
)

func TestMavenJarPath(t *testing.T) {
	cases := []struct {
		coord string
		want  string
		ok    bool
	}{
		{"net.minecraft:launchwrapper:1.12", "net/minecraft/launchwrapper/1.12/launchwrapper-1.12.jar", true},
		{"org.lwjgl:lwjgl:3.3.1:natives-windows", "org/lwjgl/lwjgl/3.3.1/lwjgl-3.3.1-natives-windows.jar", true},
		{"bad", "", false},
		{"net.minecraft:../evil:1.0", "", false},
	}
	for _, tc := range cases {
		got, err := MavenJarPath(tc.coord)
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("MavenJarPath(%q) = (%q, %v)，期望 (%q, ok=%v)", tc.coord, got, err, tc.want, tc.ok)
		}
	}
}

func TestMatchCondition(t *testing.T) {
	platform := Platform{OSName: "windows", ArchNames: []string{"x86_64", "x64"}, ArchToken: "64"}
	if matched, unsupported := platform.MatchCondition("windows", "x64", "", nil, nil); !matched || unsupported {
		t.Fatalf("windows+x64 应命中，得到 matched=%v unsupported=%v", matched, unsupported)
	}
	if matched, _ := platform.MatchCondition("linux", "", "", nil, nil); matched {
		t.Fatalf("linux 条件不应在 windows 命中")
	}
	if matched, unsupported := platform.MatchCondition("windows", "", "10.0", nil, nil); matched || !unsupported {
		t.Fatalf("os.version 应视为不支持且不命中")
	}
	if matched, _ := platform.MatchCondition("", "", "", map[string]bool{"x": true}, nil); matched {
		t.Fatalf("未启用的特性不应命中")
	}
}

func TestUpsertLibrary(t *testing.T) {
	type item struct{ name string }
	name := func(v item) string { return v.name }
	key := func(v item) string {
		if i := strings.LastIndexByte(v.name, ':'); i >= 0 {
			return v.name[:i]
		}
		return v.name
	}
	clone := func(v item) item { return v }
	list := UpsertLibrary([]item{{"g:a:1.0"}}, item{"g:a:2.0"}, name, key, clone)
	if len(list) != 1 || list[0].name != "g:a:2.0" {
		t.Fatalf("高版本应替换低版本: %v", list)
	}
	list = UpsertLibrary(list, item{"g:a:2.0"}, name, key, clone)
	if len(list) != 1 {
		t.Fatalf("同版本应保留先出现条目: %v", list)
	}
	list = UpsertLibrary(list, item{"g:b:1.0"}, name, key, clone)
	if len(list) != 2 {
		t.Fatalf("不同坐标应追加: %v", list)
	}
}
