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

func TestNeoForgeUniversalLibraryRecognizesLegacy1201Coordinate(t *testing.T) {
	if !isNeoForgeUniversalLibrary("net.neoforged:forge:1.20.1-47.1.106:universal") {
		t.Fatal("NeoForge 1.20.1 的旧 universal 坐标必须作为运行期主库保留")
	}
	if !isNeoForgeUniversalLibrary("net.neoforged:neoforge:26.3.0.101:universal") {
		t.Fatal("新版 NeoForge universal 坐标必须继续识别")
	}
	for _, name := range []string{
		"net.neoforged:forge:47.1.106:universal",
		"net.neoforged:forge:1.20.1-47.1.106:client",
		"net.minecraftforge:forge:1.20.1-47.1.106:universal",
	} {
		if isNeoForgeUniversalLibrary(name) {
			t.Fatalf("不应把其它坐标误判为 NeoForge universal：%s", name)
		}
	}
}
