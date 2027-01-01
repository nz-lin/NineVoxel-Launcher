package runtime

import (
	"context"
	"testing"
)

type fakeRuntimeSource struct{}

func (fakeRuntimeSource) ID() string    { return "fake" }
func (fakeRuntimeSource) Majors() []int { return []int{99} }
func (fakeRuntimeSource) ResolveRelease(context.Context, RuntimeSourceEnv, int) (*JavaRelease, *AppError) {
	return &JavaRelease{Major: 99, OfficialURL: "https://example.invalid/jdk.tar.gz", FileName: "jdk.tar.gz"}, nil
}
func (fakeRuntimeSource) DownloadURLs(release *JavaRelease) []string {
	if release == nil {
		return nil
	}
	return []string{release.OfficialURL, "https://mirror.invalid/jdk.tar.gz"}
}
func (fakeRuntimeSource) Requirement(meta JavaVersionMetadata) RuntimeRequirement {
	return BuildRuntimeRequirement(meta)
}

// TestRuntimeSourceRegistry 验证运行时来源注册表默认包含 Mojang/Zulu 且支持注册新来源。
func TestRuntimeSourceRegistry(t *testing.T) {
	registry := NewRuntimeSourceRegistry()
	ids := registry.SourceIDs()
	if len(ids) != 2 || ids[0] != "mojang" || ids[1] != "zulu" {
		t.Fatalf("默认来源注册不符：%v", ids)
	}
	mojang, _ := registry.Source("mojang")
	if len(mojang.Majors()) == 0 {
		t.Fatal("Mojang 来源应声明支持的大版本")
	}
	zulu, _ := registry.Source("zulu")
	if len(zulu.Majors()) == 0 {
		t.Fatal("Zulu 来源应声明支持的大版本")
	}
	req := zulu.Requirement(JavaVersionMetadata{MajorVersion: 21, Component: "java-runtime-gamma"})
	if req.Major != 21 || req.Source != RequirementSourceMetadata {
		t.Fatalf("版本要求映射不符：%+v", req)
	}

	registry.Register(fakeRuntimeSource{})
	source, ok := registry.Source("fake")
	if !ok {
		t.Fatal("注册自定义来源失败")
	}
	release, appErr := source.ResolveRelease(context.Background(), RuntimeSourceEnv{}, 99)
	if appErr != nil || release.Major != 99 {
		t.Fatalf("自定义来源解析发布失败：%+v %v", release, appErr)
	}
	if urls := source.DownloadURLs(release); len(urls) != 2 {
		t.Fatalf("自定义来源候选地址不符：%v", urls)
	}
	registry.Unregister("fake")
	if _, ok := registry.Source("fake"); ok {
		t.Fatal("注销来源失败")
	}
	// 默认注册表可通过包级入口注册/回退。
	RegisterRuntimeSource(fakeRuntimeSource{})
	t.Cleanup(func() { defaultRuntimeSourceRegistry.Unregister("fake") })
	if got := runtimeSourceOrFallback("fake"); got.ID() != "fake" {
		t.Fatalf("默认注册表未生效：%q", got.ID())
	}
}
