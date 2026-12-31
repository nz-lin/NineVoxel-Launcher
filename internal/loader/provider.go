package loader

import (
	"context"
	"sync"

	"example.com/ninevoxel/launcher/internal/source"
	"example.com/ninevoxel/launcher/internal/version"
)

// Provider 是一种加载器（或原版核心）的扩展点实现。
//
// 扩展点由 loader 包定义、各加载器实现：新增一种加载器只需新增一个实现文件
// 并在 Registry 注册一行，不需要修改既有分支。所有方法都只依赖显式传入的
// 选择器与回调，不持有全局状态。
type Provider interface {
	// Kind 返回该提供者负责的加载器标识。
	Kind() Kind
	// Versions 返回与指定 Minecraft 版本兼容的加载器版本目录。
	Versions(ctx context.Context, req VersionListRequest, selector *source.Selector) (VersionList, *Error)
	// PrepareInstall 解析安装器下载计划；不使用官方安装器的加载器返回明确错误。
	PrepareInstall(ctx context.Context, req InstallRequest, selector *source.Selector) (Installer, *Error)
	// BuildProfile 确保加载器 profile JSON 就绪并返回版本目录 ID；
	// 不使用 profile 元数据安装的加载器返回明确错误。
	BuildProfile(ctx context.Context, req ProfileRequest, selector *source.Selector) (string, *Error)
}

// VersionIDProvider 是可选的版本目录命名扩展。
//
// 实现该接口的提供者自行决定版本目录名；未实现时沿用内置加载器的命名规则。
type VersionIDProvider interface {
	VersionID(minecraftVersion, loaderVersion string) (string, error)
}

// TargetChecker 是可选的静态安装能力检查扩展。
type TargetChecker interface {
	CheckInstallTarget(minecraftVersion, loaderVersion string) *Error
}

// InstallRequest 是 PrepareInstall 的入参。
type InstallRequest struct {
	MinecraftVersion string
	LoaderVersion    string
}

// ProfileRequest 是 BuildProfile 的入参。
type ProfileRequest struct {
	MinecraftVersion        string
	LoaderVersion           string
	EnsureMinecraftMetadata func(versionID string) *version.AppError
}

// Registry 保存加载器提供者。默认实现在 NewRegistry 中注册。
type Registry struct {
	mu        sync.RWMutex
	providers map[Kind]Provider
	order     []Kind
}

// NewRegistry 构造注册了全部内置加载器实现的注册表。
func NewRegistry() *Registry {
	registry := &Registry{providers: map[Kind]Provider{}}
	registerBuiltinProviders(registry)
	return registry
}

// registerBuiltinProviders 是新增内置加载器的唯一注册位置。
func registerBuiltinProviders(registry *Registry) {
	builtins := []Provider{
		vanillaProvider{},
		profileProvider{kind: KindFabric},
		profileProvider{kind: KindQuilt},
		forgeProvider{},
		neoForgeProvider{},
	}
	for _, provider := range builtins {
		registry.Register(provider)
	}
}

// Register 注册一个提供者；同一 Kind 重复注册时以最新实现替换。
func (r *Registry) Register(provider Provider) {
	if r == nil || provider == nil || provider.Kind() == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[provider.Kind()]; !exists {
		r.order = append(r.order, provider.Kind())
	}
	r.providers[provider.Kind()] = provider
}

// Provider 返回指定 Kind 的提供者。
func (r *Registry) Provider(kind Kind) (Provider, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	provider, ok := r.providers[kind]
	return provider, ok
}

// Unregister 移除指定加载器的提供者（供测试清理自定义加载器）。
func (r *Registry) Unregister(kind Kind) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.providers[kind]; !exists {
		return
	}
	delete(r.providers, kind)
	kept := r.order[:0]
	for _, existing := range r.order {
		if existing != kind {
			kept = append(kept, existing)
		}
	}
	r.order = kept
}

// Kinds 返回已注册的加载器标识（按注册顺序）。
func (r *Registry) Kinds() []Kind {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Kind(nil), r.order...)
}

// defaultRegistry 是包级默认注册表；内置实现在包初始化时注册完成。
var defaultRegistry = NewRegistry()

// RegisterProvider 把新的加载器提供者注册到默认注册表。
func RegisterProvider(provider Provider) {
	defaultRegistry.Register(provider)
}

// ListVersions 查询加载器版本目录；网络不可用时由提供者回退到缓存。
func ListVersions(ctx context.Context, req VersionListRequest, selector *source.Selector) (VersionList, *Error) {
	kind, err := ParseKind(req.Loader)
	if err != nil {
		return VersionList{}, inputError(err.Error())
	}
	minecraftVersion, err := validateMinecraftVersion(req.MinecraftVersion)
	if err != nil {
		return VersionList{}, inputError(err.Error())
	}
	provider, ok := defaultRegistry.Provider(kind)
	if !ok {
		return VersionList{}, metadataError("unsupported loader", true)
	}
	result, listErr := provider.Versions(ctx, VersionListRequest{Loader: string(kind), MinecraftVersion: minecraftVersion}, selector)
	if listErr != nil {
		return VersionList{}, listErr
	}
	result.Loader = kind
	result.MinecraftVersion = minecraftVersion
	if result.Versions == nil {
		result.Versions = []Version{}
	}
	for _, version := range result.Versions {
		if version.Recommended {
			result.Recommended = version.Version
			break
		}
	}
	return result, nil
}

// PrepareInstaller 解析官方安装器下载计划。
func PrepareInstaller(ctx context.Context, kind Kind, minecraftVersion, loaderVersion string, selector *source.Selector) (Installer, *Error) {
	provider, ok := defaultRegistry.Provider(kind)
	if !ok {
		return Installer{}, inputError("该加载器不需要官方安装器。")
	}
	return provider.PrepareInstall(ctx, InstallRequest{MinecraftVersion: minecraftVersion, LoaderVersion: loaderVersion}, selector)
}

// EnsureProfile 下载并校验加载器 profile JSON。
func EnsureProfile(ctx context.Context, kind Kind, minecraftVersion, loaderVersion string, ensureMinecraftMetadata func(versionID string) *version.AppError, selector *source.Selector) (string, *Error) {
	provider, ok := defaultRegistry.Provider(kind)
	if !ok {
		return "", inputError("该加载器不使用 profile 元数据安装。")
	}
	return provider.BuildProfile(ctx, ProfileRequest{
		MinecraftVersion:        minecraftVersion,
		LoaderVersion:           loaderVersion,
		EnsureMinecraftMetadata: ensureMinecraftMetadata,
	}, selector)
}

// checkTargetWithProvider 在静态检查阶段调用提供者的可选能力检查。
func checkTargetWithProvider(kind Kind, minecraftVersion, loaderVersion string) *Error {
	provider, ok := defaultRegistry.Provider(kind)
	if !ok {
		return nil
	}
	checker, ok := provider.(TargetChecker)
	if !ok {
		return nil
	}
	return checker.CheckInstallTarget(minecraftVersion, loaderVersion)
}

// metadataRootOrEmpty 返回元数据缓存根目录；不可解析时退化为空（缓存可选）。
func metadataRootOrEmpty() string {
	root, err := metadataDataRoot()
	if err != nil {
		return ""
	}
	return root
}

// ===== 导出入口的兼容包装（保持原有调用签名） =====
