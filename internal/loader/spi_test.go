package loader

import (
	"context"
	"testing"

	"example.com/ninevoxel/launcher/internal/source"
)

// customLoaderProvider 是"新增第 5 种加载器只需一个文件 + 注册一行"的示例实现。
type customLoaderProvider struct{}

func (customLoaderProvider) Kind() Kind { return Kind("custom") }

func (customLoaderProvider) Versions(context.Context, VersionListRequest, *source.Selector) (VersionList, *Error) {
	return VersionList{Versions: []Version{{Version: "1.0.0", Stable: true, Recommended: true}}}, nil
}

func (customLoaderProvider) PrepareInstall(context.Context, InstallRequest, *source.Selector) (Installer, *Error) {
	return Installer{VersionID: "custom-installer", LoaderVersion: "1.0.0"}, nil
}

func (customLoaderProvider) BuildProfile(context.Context, ProfileRequest, *source.Selector) (string, *Error) {
	return "custom-profile", nil
}

func (customLoaderProvider) VersionID(minecraftVersion, loaderVersion string) (string, error) {
	return "custom-" + minecraftVersion + "-" + loaderVersion, nil
}

func (customLoaderProvider) CheckInstallTarget(minecraftVersion, _ string) *Error {
	if minecraftVersion == "1.0" {
		return unavailableError("该版本暂不支持")
	}
	return nil
}

// TestCustomLoaderNeedsOnlyRegistration 验证注册新提供者后无需修改既有分支即可走通全部入口。
func TestCustomLoaderNeedsOnlyRegistration(t *testing.T) {
	RegisterProvider(customLoaderProvider{})
	t.Cleanup(func() { defaultRegistry.Unregister(Kind("custom")) })

	if _, err := ParseKind("custom"); err != nil {
		t.Fatalf("注册后的自定义加载器应可解析：%v", err)
	}
	versionID, err := VersionID(Kind("custom"), "1.20.1", "1.0.0")
	if err != nil || versionID != "custom-1.20.1-1.0.0" {
		t.Fatalf("自定义版本目录命名不符：%q err=%v", versionID, err)
	}
	list, listErr := ListVersions(context.Background(), VersionListRequest{Loader: "custom", MinecraftVersion: "1.20.1"}, nil)
	if listErr != nil || len(list.Versions) != 1 || list.Recommended != "1.0.0" {
		t.Fatalf("自定义加载器目录查询不符：%+v err=%v", list, listErr)
	}
	installer, installErr := PrepareInstaller(context.Background(), Kind("custom"), "1.20.1", "1.0.0", nil)
	if installErr != nil || installer.VersionID != "custom-installer" {
		t.Fatalf("自定义加载器安装器解析不符：%+v err=%v", installer, installErr)
	}
	profile, profileErr := EnsureProfile(context.Background(), Kind("custom"), "1.20.1", "1.0.0", nil, nil)
	if profileErr != nil || profile != "custom-profile" {
		t.Fatalf("自定义加载器 profile 构建不符：%q err=%v", profile, profileErr)
	}
	if targetErr := CheckInstallTarget(Kind("custom"), "1.0", "1.0.0"); targetErr == nil || targetErr.Code != ErrorCodeUnavailable {
		t.Fatalf("自定义静态检查未生效：%+v", targetErr)
	}
	if targetErr := CheckInstallTarget(Kind("custom"), "1.20.1", "1.0.0"); targetErr != nil {
		t.Fatalf("支持的目标不应报错：%+v", targetErr)
	}

	// 内置实现仍在注册表中。
	registry := NewRegistry()
	for _, kind := range []Kind{KindVanilla, KindFabric, KindQuilt, KindForge, KindNeoForge} {
		if _, ok := registry.Provider(kind); !ok {
			t.Fatalf("默认注册表缺少内置实现 %q", kind)
		}
	}
}
