package content

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"sync"
)

// SourceVersion 是内容仓库返回的版本条目（标准化结构）。
type SourceVersion = modrinthVersion

// SourceFile 是版本条目中的文件。
type SourceFile = modrinthFile

// SourceSearchResponse 是仓库搜索的原始分页结果。
type SourceSearchResponse = modrinthSearchResponse

// SourceSearchRequest 是仓库搜索的标准化入参。
type SourceSearchRequest struct {
	Kind        string
	Query       string
	Category    string
	Sort        string
	Limit       int
	Offset      int
	GameVersion string
	Loader      string
}

// SourceVersionQuery 是项目版本列表的查询条件。
type SourceVersionQuery struct {
	ProjectID string
	Kind      string
	MCVersion string
	Loader    string
}

// SourceEnv 是内容服务提供给仓库实现的运行环境。
//
// APIGet 复用服务侧的请求超时、诊断与重试策略；仓库实现只需拼装端点与查询参数。
type SourceEnv struct {
	APIGet func(ctx context.Context, endpoint string, query url.Values, out any) error
}

// Source 是内容仓库扩展点：搜索、项目版本列表与主文件解析。
//
// 新增内容仓库只需实现本接口并注册一行，搜索结果缓存、已安装标记与兼容性
// 标注仍由 Service 统一处理。
type Source interface {
	ID() string
	Search(ctx context.Context, env SourceEnv, req SourceSearchRequest) (SourceSearchResponse, error)
	Versions(ctx context.Context, env SourceEnv, query SourceVersionQuery) ([]SourceVersion, error)
	ResolveFile(version SourceVersion) (SourceFile, bool)
}

// SourceRegistry 保存内容仓库实现；内置 Modrinth 在 NewSourceRegistry 中注册。
type SourceRegistry struct {
	mu      sync.RWMutex
	sources map[string]Source
	order   []string
}

// NewSourceRegistry 构造注册了内置 Modrinth 仓库的注册表。
func NewSourceRegistry() *SourceRegistry {
	registry := &SourceRegistry{sources: map[string]Source{}}
	registerBuiltinSources(registry)
	return registry
}

// registerBuiltinSources 是新增内置内容仓库的唯一注册位置。
func registerBuiltinSources(registry *SourceRegistry) {
	registry.Register(modrinthSource{})
}

// Register 注册内容仓库；同 ID 替换。
func (r *SourceRegistry) Register(source Source) {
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

// Source 按 ID 返回内容仓库实现。
func (r *SourceRegistry) Source(id string) (Source, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	source, ok := r.sources[id]
	return source, ok
}

// SourceIDs 返回已注册仓库 ID（按注册顺序）。
func (r *SourceRegistry) SourceIDs() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]string(nil), r.order...)
}

// Default 返回默认仓库（内置 Modrinth）。
func (r *SourceRegistry) Default() Source {
	if source, ok := r.Source("modrinth"); ok {
		return source
	}
	if r != nil && len(r.order) > 0 {
		if source, ok := r.Source(r.order[0]); ok {
			return source
		}
	}
	return modrinthSource{}
}

// defaultSourceRegistry 是包级默认内容仓库注册表。
var defaultSourceRegistry = NewSourceRegistry()

// RegisterSource 把内容仓库注册到默认注册表。
func RegisterSource(source Source) { defaultSourceRegistry.Register(source) }

// contentSource 返回服务使用的内容仓库：服务自带注册表优先，否则用默认注册表。
func (s *Service) contentSource() Source {
	if s != nil && s.sources != nil {
		return s.sources.Default()
	}
	return defaultSourceRegistry.Default()
}

// modrinthSource 是 Modrinth 仓库的内置实现。
type modrinthSource struct{}

func (modrinthSource) ID() string { return "modrinth" }

func (modrinthSource) Search(ctx context.Context, env SourceEnv, req SourceSearchRequest) (SourceSearchResponse, error) {
	facets := [][]string{
		{"project_type:" + req.Kind},
		{"versions:" + req.GameVersion},
	}
	if req.Kind == KindMod && isModLoader(req.Loader) {
		loaderFacet := make([]string, 0, 2)
		for _, candidate := range loaderCandidates(req.Loader) {
			loaderFacet = append(loaderFacet, "categories:"+candidate)
		}
		facets = append(facets, loaderFacet)
	}
	if req.Category != "" && req.Category != "all" {
		if !validCategory(req.Category) {
			return SourceSearchResponse{}, errors.New("分类筛选无效")
		}
		facets = append(facets, []string{"categories:" + req.Category})
	}
	query := url.Values{}
	query.Set("query", req.Query)
	query.Set("facets", encodeJSONParam(facets))
	query.Set("index", req.Sort)
	query.Set("limit", fmt.Sprintf("%d", req.Limit))
	query.Set("offset", fmt.Sprintf("%d", req.Offset))
	var response modrinthSearchResponse
	if err := env.APIGet(ctx, "/search", query, &response); err != nil {
		return SourceSearchResponse{}, err
	}
	return response, nil
}

func (modrinthSource) Versions(ctx context.Context, env SourceEnv, req SourceVersionQuery) ([]SourceVersion, error) {
	query := url.Values{}
	query.Set("game_versions", encodeJSONParam([]string{req.MCVersion}))
	if req.Kind == KindMod {
		query.Set("loaders", encodeJSONParam(loaderCandidates(req.Loader)))
	}
	var versions []modrinthVersion
	endpoint := "/project/" + url.PathEscape(req.ProjectID) + "/version"
	if err := env.APIGet(ctx, endpoint, query, &versions); err != nil {
		return nil, err
	}
	compatible := make([]modrinthVersion, 0, len(versions))
	for _, version := range versions {
		if len(version.Files) == 0 {
			continue
		}
		if !containsString(version.GameVersions, req.MCVersion) {
			continue
		}
		if req.Kind == KindMod && !intersectsStrings(version.Loaders, loaderCandidates(req.Loader)) {
			continue
		}
		compatible = append(compatible, version)
	}
	sort.SliceStable(compatible, func(i, j int) bool {
		return compatible[i].DatePublished.After(compatible[j].DatePublished)
	})
	return compatible, nil
}

func (modrinthSource) ResolveFile(version SourceVersion) (SourceFile, bool) {
	return primaryFile(version)
}
