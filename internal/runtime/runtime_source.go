package runtime

import (
	"context"
	"net/http"
	"sync"
)

// RuntimeSourceEnv 是运行时来源解析发布信息时可用的环境。
type RuntimeSourceEnv struct {
	// Client 是来源请求使用的 HTTP 客户端（已配置超时与重定向策略）。
	Client *http.Client
	// GOOS / GOARCH 是目标平台标识。
	GOOS   string
	GOARCH string
}

// RuntimeSource 是 Java 运行时来源扩展点：支持的版本列表、下载发布解析、下载地址与版本要求解释。
//
// 新增来源只需新增一个实现文件并在 Registry 注册一行；现有 Mojang 官方组件安装与
// Zulu 第三方来源安装都通过本接口获取发布信息与候选下载地址。
type RuntimeSource interface {
	ID() string
	// Majors 返回该来源可提供的 Java 大版本列表。
	Majors() []int
	// ResolveRelease 解析指定大版本的最新可用发布。
	ResolveRelease(ctx context.Context, env RuntimeSourceEnv, major int) (*JavaRelease, *AppError)
	// DownloadURLs 返回该发布的下载地址候选（按优先级排序）。
	DownloadURLs(release *JavaRelease) []string
	// Requirement 把版本元数据声明的 Java 信息映射为运行时需求。
	Requirement(meta JavaVersionMetadata) RuntimeRequirement
}

// RuntimeSourceRegistry 保存运行时来源实现；内置 Mojang 与 Zulu 在 NewRuntimeSourceRegistry 中注册。
type RuntimeSourceRegistry struct {
	mu      sync.RWMutex
	sources map[string]RuntimeSource
	order   []string
}

// NewRuntimeSourceRegistry 构造注册了内置运行时来源的注册表。
func NewRuntimeSourceRegistry() *RuntimeSourceRegistry {
	registry := &RuntimeSourceRegistry{sources: map[string]RuntimeSource{}}
	registerBuiltinRuntimeSources(registry)
	return registry
}

// registerBuiltinRuntimeSources 是新增内置运行时来源的唯一注册位置。
func registerBuiltinRuntimeSources(registry *RuntimeSourceRegistry) {
	registry.Register(mojangSource{})
	registry.Register(zuluSource{})
}

// Register 注册运行时来源；同 ID 替换。
func (r *RuntimeSourceRegistry) Register(source RuntimeSource) {
	if r == nil || source == nil || source.ID() == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sources[source.ID()]; !exists {
		r.order = append(r.order, source.ID())
	}
	r.sources[source.ID()] = source
}

// Source 按 ID 返回来源实现。
func (r *RuntimeSourceRegistry) Source(id string) (RuntimeSource, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	source, ok := r.sources[id]
	return source, ok
}

// Unregister 移除指定来源（供测试清理自定义来源）。
func (r *RuntimeSourceRegistry) Unregister(id string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.sources[id]; !exists {
		return
	}
	delete(r.sources, id)
	kept := r.order[:0]
	for _, existing := range r.order {
		if existing != id {
			kept = append(kept, existing)
		}
	}
	r.order = kept
}

// SourceIDs 返回已注册来源 ID（按注册顺序）。
func (r *RuntimeSourceRegistry) SourceIDs() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

// defaultRuntimeSourceRegistry 是包级默认运行时来源注册表。
var defaultRuntimeSourceRegistry = NewRuntimeSourceRegistry()

// RegisterRuntimeSource 把自定义运行时来源注册到默认注册表。
func RegisterRuntimeSource(source RuntimeSource) { defaultRuntimeSourceRegistry.Register(source) }

// runtimeSourceOrFallback 返回指定来源；未注册时退回内置 Zulu 来源，保证离线/测试可用。
func runtimeSourceOrFallback(id string) RuntimeSource {
	if source, ok := defaultRuntimeSourceRegistry.Source(id); ok {
		return source
	}
	return zuluSource{}
}

// mojangSource 是 Mojang 官方 Java 运行时组件来源。
//
// 官方组件通过 launchermeta 清单逐文件安装，不走归档发布流程；这里提供
// 官方支持的大版本列表与版本要求解释，ResolveRelease 明确返回不支持。
type mojangSource struct{}

func (mojangSource) ID() string { return "mojang" }

func (mojangSource) Majors() []int { return GetSupportedRuntimeVersions() }

func (mojangSource) ResolveRelease(context.Context, RuntimeSourceEnv, int) (*JavaRelease, *AppError) {
	return nil, newInputError(ErrorCodeRuntimeSource, "官方 Mojang 运行时通过组件清单安装，不支持归档发布解析。")
}

func (mojangSource) DownloadURLs(release *JavaRelease) []string {
	if release == nil || release.OfficialURL == "" {
		return nil
	}
	return []string{release.OfficialURL}
}

func (mojangSource) Requirement(meta JavaVersionMetadata) RuntimeRequirement {
	return BuildRuntimeRequirement(meta)
}

// zuluSource 是 Azul Zulu 第三方 Java 来源。
type zuluSource struct{}

func (zuluSource) ID() string { return "zulu" }

func (zuluSource) Majors() []int { return GetSupportedRuntimeVersions() }

func (zuluSource) ResolveRelease(ctx context.Context, env RuntimeSourceEnv, major int) (*JavaRelease, *AppError) {
	client := env.Client
	if client == nil {
		client = zuluHTTPClientFactory()
	}
	return fetchZuluRelease(ctx, client, major, env.GOOS, env.GOARCH)
}

func (zuluSource) DownloadURLs(release *JavaRelease) []string {
	return zuluDownloadCandidates(release)
}

func (zuluSource) Requirement(meta JavaVersionMetadata) RuntimeRequirement {
	return BuildRuntimeRequirement(meta)
}
