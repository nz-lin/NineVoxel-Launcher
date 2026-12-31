package loader

import (
	"context"

	"example.com/ninevoxel/launcher/internal/source"
)

// vanillaProvider 是原版（无加载器）核心的提供者：没有加载器版本目录与安装器。
type vanillaProvider struct{}

func (vanillaProvider) Kind() Kind { return KindVanilla }

func (vanillaProvider) Versions(context.Context, VersionListRequest, *source.Selector) (VersionList, *Error) {
	return VersionList{}, nil
}

func (vanillaProvider) PrepareInstall(context.Context, InstallRequest, *source.Selector) (Installer, *Error) {
	return Installer{}, inputError("该加载器不需要官方安装器。")
}

func (vanillaProvider) BuildProfile(context.Context, ProfileRequest, *source.Selector) (string, *Error) {
	return "", inputError("该加载器不使用 profile 元数据安装。")
}

// profileProvider 是 Fabric / Quilt 的 profile 元数据提供者。
type profileProvider struct {
	kind Kind
}

func (p profileProvider) Kind() Kind { return p.kind }

func (p profileProvider) Versions(ctx context.Context, req VersionListRequest, selector *source.Selector) (VersionList, *Error) {
	versions, stale, sourceProvider, err := listProfileLoaderVersionsWithSource(ctx, metadataRootOrEmpty(), p.kind, req.MinecraftVersion, selector)
	if err != nil {
		return VersionList{}, metadataError(err.Error(), true)
	}
	return VersionList{Versions: versions, Stale: stale, SourceProvider: string(sourceProvider)}, nil
}

func (p profileProvider) PrepareInstall(context.Context, InstallRequest, *source.Selector) (Installer, *Error) {
	return Installer{}, inputError("该加载器不需要官方安装器。")
}

func (p profileProvider) BuildProfile(ctx context.Context, req ProfileRequest, selector *source.Selector) (string, *Error) {
	return ensureProfileBuiltin(ctx, p.kind, req.MinecraftVersion, req.LoaderVersion, req.EnsureMinecraftMetadata, selector)
}

// forgeProvider 是旧版 Forge 的提供者。
type forgeProvider struct{}

func (forgeProvider) Kind() Kind { return KindForge }

func (forgeProvider) Versions(ctx context.Context, req VersionListRequest, selector *source.Selector) (VersionList, *Error) {
	versions, stale, sourceProvider, err := listForgeVersionsWithSource(ctx, metadataRootOrEmpty(), req.MinecraftVersion, selector)
	if err != nil {
		return VersionList{}, metadataError(err.Error(), true)
	}
	return VersionList{Versions: versions, Stale: stale, SourceProvider: string(sourceProvider)}, nil
}

func (forgeProvider) PrepareInstall(ctx context.Context, req InstallRequest, selector *source.Selector) (Installer, *Error) {
	return prepareInstallerBuiltin(ctx, KindForge, req.MinecraftVersion, req.LoaderVersion, selector)
}

func (forgeProvider) BuildProfile(context.Context, ProfileRequest, *source.Selector) (string, *Error) {
	return "", inputError("该加载器不使用 profile 元数据安装。")
}

func (forgeProvider) CheckInstallTarget(minecraftVersion, _ string) *Error {
	if message, unsupported := forgeInstallUnsupported(minecraftVersion); unsupported {
		return unavailableError(message)
	}
	return nil
}

// neoForgeProvider 是 NeoForge 的提供者。
type neoForgeProvider struct{}

func (neoForgeProvider) Kind() Kind { return KindNeoForge }

func (neoForgeProvider) Versions(ctx context.Context, req VersionListRequest, selector *source.Selector) (VersionList, *Error) {
	versions, stale, sourceProvider, err := listNeoForgeVersionsWithSource(ctx, metadataRootOrEmpty(), req.MinecraftVersion, selector)
	if err != nil {
		return VersionList{}, metadataError(err.Error(), true)
	}
	return VersionList{Versions: versions, Stale: stale, SourceProvider: string(sourceProvider)}, nil
}

func (neoForgeProvider) PrepareInstall(ctx context.Context, req InstallRequest, selector *source.Selector) (Installer, *Error) {
	return prepareInstallerBuiltin(ctx, KindNeoForge, req.MinecraftVersion, req.LoaderVersion, selector)
}

func (neoForgeProvider) BuildProfile(context.Context, ProfileRequest, *source.Selector) (string, *Error) {
	return "", inputError("该加载器不使用 profile 元数据安装。")
}
