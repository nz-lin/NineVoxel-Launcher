package instance

import "testing"

func TestForgeRuntimeSuspectsByVersionRange(t *testing.T) {
	universal := forgeRuntimeSuspects("1.16.5", "36.2.42")
	if len(universal) != 1 ||
		universal[0] != "libraries/net/minecraftforge/forge/1.16.5-36.2.42/forge-1.16.5-36.2.42-universal.jar" {
		t.Fatalf("1.16.5 应检查 universal 运行库：%v", universal)
	}
	// loaderVersion 已包含 MC 前缀时不能重复拼接。
	prefixed := forgeRuntimeSuspects("1.16.5", "1.16.5-36.2.42")
	if len(prefixed) != 1 || prefixed[0] != universal[0] {
		t.Fatalf("带 MC 前缀的 loaderVersion 不应重复拼接：%v", prefixed)
	}
	fmlcore := forgeRuntimeSuspects("1.20.2", "48.1.0")
	if len(fmlcore) != 1 ||
		fmlcore[0] != "libraries/net/minecraftforge/fmlcore/1.20.2-48.1.0/fmlcore-1.20.2-48.1.0.jar" {
		t.Fatalf("1.20.2 应检查 fmlcore 运行库：%v", fmlcore)
	}
	if suspects := forgeRuntimeSuspects("1.20.3", "49.0.2"); len(suspects) != 0 {
		t.Fatalf("1.20.3 之后不应触发旧的缺失检查：%v", suspects)
	}
}

func TestCompareMinecraftVersion(t *testing.T) {
	if compareMinecraftVersion("1.16.5", "1.17") >= 0 ||
		compareMinecraftVersion("1.20.2", "1.20.3") >= 0 ||
		compareMinecraftVersion("1.13", "1.13") != 0 ||
		compareMinecraftVersion("1.21.4", "1.21") <= 0 {
		t.Fatal("Minecraft 版本比较结果不符合预期")
	}
}
