package loader

import "testing"

func TestForgeVersionIDWithoutHyphenNormalizesToCanonical(t *testing.T) {
	version, ok := forgeLoaderVersionFromVersionID(KindForge, "1.20.3", "1.20.3-forge49.0.2")
	if !ok || version != "49.0.2" {
		t.Fatalf("官方无连字符版本 ID 应解析为 49.0.2，实际 version=%q ok=%v", version, ok)
	}
	canonical, err := VersionID(KindForge, "1.20.3", version)
	if err != nil || canonical != "1.20.3-forge-49.0.2" {
		t.Fatalf("规范版本目录 = %q err=%v", canonical, err)
	}
	if version, ok := forgeLoaderVersionFromVersionID(KindForge, "1.20.3", "1.20.3-forge-49.0.2"); !ok || version != "49.0.2" {
		t.Fatalf("原规范连字符格式应保持兼容: %q %v", version, ok)
	}
	if _, ok := forgeLoaderVersionFromVersionID(KindForge, "1.20.3", "1.20.4-forge-49.0.2"); ok {
		t.Fatal("其它 Minecraft 版本的加载器目录不得接受")
	}
}
