package source

import "testing"

type customResolver struct{}

func (customResolver) ID() ProviderID { return ProviderID("mirror-x") }

func (customResolver) Resolve(officialURL string, mode Mode) []Location {
	if mode == ModeOfficial || officialURL == "" {
		return nil
	}
	return []Location{{URL: "https://mirror-x.example" + officialURL, Provider: ProviderID("mirror-x")}}
}

// TestResolverRegistryOrdersCustomMirror 验证新增来源只需实现 Resolver 并注册一行。
func TestResolverRegistryOrdersCustomMirror(t *testing.T) {
	registry := NewRegistry()
	if got := registry.ResolverIDs(); len(got) != 2 || got[0] != ProviderOfficial || got[1] != ProviderBMCLAPI {
		t.Fatalf("内置解析器注册不符：%v", got)
	}
	registry.Register(customResolver{})
	officialURL := "https://piston-meta.mojang.com/mc/game/version_manifest_v2.json"
	autoLocations := registry.Resolve(officialURL, ModeAuto)
	if len(autoLocations) != 3 || autoLocations[0].Provider != ProviderOfficial || autoLocations[2].Provider != ProviderID("mirror-x") {
		t.Fatalf("auto 排序不符：%+v", autoLocations)
	}
	bmclLocations := registry.Resolve(officialURL, ModeBMCLAPI)
	if len(bmclLocations) != 3 || bmclLocations[0].Provider != ProviderBMCLAPI || bmclLocations[1].Provider != ProviderID("mirror-x") || bmclLocations[2].Provider != ProviderOfficial {
		t.Fatalf("bmclapi 排序不符：%+v", bmclLocations)
	}
	officialLocations := registry.Resolve(officialURL, ModeOfficial)
	if len(officialLocations) != 1 || officialLocations[0].Provider != ProviderOfficial {
		t.Fatalf("official 模式只应保留官方：%+v", officialLocations)
	}
	registry.Unregister(ProviderID("mirror-x"))
	if len(registry.ResolverIDs()) != 2 {
		t.Fatalf("注销自定义来源后应回到内置两个：%v", registry.ResolverIDs())
	}
	// 默认注册表仍保持原有行为。
	if got := Locate(officialURL, ModeAuto); len(got) != 2 || got[1].Provider != ProviderBMCLAPI {
		t.Fatalf("默认 Locate 行为变化：%+v", got)
	}
}
