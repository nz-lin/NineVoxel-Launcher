package libresolve

import "testing"

func TestParseCoordinate(t *testing.T) {
	tests := []struct {
		name       string
		wantGA     string
		wantVer    string
		classifier string
	}{
		{"org.ow2.asm:asm:9.10.1", "org.ow2.asm:asm", "9.10.1", ""},
		{"org.lwjgl:lwjgl:3.2.2:natives-windows", "org.lwjgl:lwjgl", "3.2.2", "natives-windows"},
		{"net.fabricmc:fabric-loader:0.20.1", "net.fabricmc:fabric-loader", "0.20.1", ""},
		{"broken", "", "", ""},
		{"", "", "", ""},
	}
	for _, tc := range tests {
		got := ParseCoordinate(tc.name)
		if got.GroupArtifact != tc.wantGA || got.Version != tc.wantVer || got.Classifier != tc.classifier {
			t.Fatalf("ParseCoordinate(%q) = %+v", tc.name, got)
		}
	}
}

func TestVariantKeyDistinguishesPayloadAndClassifier(t *testing.T) {
	plain := VariantKey("com.mojang:text2speech:1.12.4", "plain", "")
	natives := VariantKey("com.mojang:text2speech:1.12.4", "natives", "")
	classified := VariantKey("org.lwjgl:lwjgl:3.2.2:natives-windows", "plain", "")
	if plain == natives || plain == classified || natives == classified {
		t.Fatalf("不同变体不能共用身份：%q %q %q", plain, natives, classified)
	}
	if plain != VariantKey("com.mojang:text2speech:1.12.5", "plain", "") {
		t.Fatal("不同版本应共用同一裁决身份")
	}
}

func TestRulesKeyNormalizesEmptyAndKeepsDifferentRules(t *testing.T) {
	if RulesKey(nil) != "" || RulesKey([]byte("[]")) != "" || RulesKey([]byte(" null ")) != "" {
		t.Fatal("缺失/空规则应归一为同一语义")
	}
	linux := RulesKey([]byte(`[{"action":"allow","os":{"name":"linux"}}]`))
	windows := RulesKey([]byte(`[{"action":"allow","os":{"name":"windows"}}]`))
	if linux == windows || linux == "" {
		t.Fatalf("不同平台规则必须保留差异：%q %q", linux, windows)
	}
}

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"9.10.1", "9.6", 1},
		{"33.3.1-jre", "32.1.2-jre", 1},
		{"9.10.1", "9.10.1", 0},
		{"1.0.0", "1.0.0-rc1", 1},
		{"1.0.0-beta2", "1.0.0-beta10", -1},
		{"1.20.1-47.1.106", "1.20.1-47.1.105", 1},
	}
	for _, tc := range tests {
		if got := CompareVersions(tc.a, tc.b); got != tc.want {
			t.Fatalf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}
