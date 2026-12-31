package source

import (
	"net/url"
	"strings"
	"sync"
)

// Resolver 是下载来源扩展点：把一个官方地址解析为该来源能提供的候选位置。
//
// 约定：返回 ProviderOfficial 的位置作为主来源参与排序，其余 provider 视为镜像；
// 返回空切片表示该地址不适用于这个来源。短期健康/冷却由 Selector 统一记录，
// 解析器本身保持无状态、可并发调用。
type Resolver interface {
	ID() ProviderID
	Resolve(officialURL string, mode Mode) []Location
}

// Registry 保存下载来源解析器；内置实现在 NewRegistry 中注册。
type Registry struct {
	mu        sync.RWMutex
	resolvers []Resolver
}

// NewRegistry 构造注册了官方与 BMCLAPI 两个内置解析器的注册表。
func NewRegistry() *Registry {
	registry := &Registry{}
	registerBuiltinResolvers(registry)
	return registry
}

// registerBuiltinResolvers 是新增内置下载来源的唯一注册位置。
func registerBuiltinResolvers(registry *Registry) {
	registry.Register(officialResolver{})
	registry.Register(bmclapiResolver{})
}

// Register 追加一个解析器；同一 ID 已存在时替换原实现并保持注册位置不变。
func (r *Registry) Register(resolver Resolver) {
	if r == nil || resolver == nil || resolver.ID() == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, existing := range r.resolvers {
		if existing.ID() == resolver.ID() {
			r.resolvers[i] = resolver
			return
		}
	}
	r.resolvers = append(r.resolvers, resolver)
}

// Unregister 移除指定 ID 的解析器（供测试清理自定义来源）。
func (r *Registry) Unregister(id ProviderID) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	kept := r.resolvers[:0]
	for _, existing := range r.resolvers {
		if existing.ID() != id {
			kept = append(kept, existing)
		}
	}
	r.resolvers = kept
}

// ResolverIDs 返回已注册解析器的 ID（按注册顺序）。
func (r *Registry) ResolverIDs() []ProviderID {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]ProviderID, 0, len(r.resolvers))
	for _, resolver := range r.resolvers {
		ids = append(ids, resolver.ID())
	}
	return ids
}

// Resolve 汇总全部解析器的候选并按模式排序：official 模式只保留官方候选；
// bmclapi 模式镜像在前、官方在后；auto 模式官方在前、镜像在后。
func (r *Registry) Resolve(officialURL string, mode Mode) []Location {
	trimmed := strings.TrimSpace(officialURL)
	if trimmed == "" {
		return nil
	}
	if r == nil {
		return nil
	}
	r.mu.RLock()
	resolvers := append([]Resolver(nil), r.resolvers...)
	r.mu.RUnlock()
	var official []Location
	var mirrors []Location
	for _, resolver := range resolvers {
		for _, location := range resolver.Resolve(trimmed, mode) {
			if location.URL == "" {
				continue
			}
			if location.Provider == ProviderOfficial {
				official = append(official, location)
				continue
			}
			if mode == ModeOfficial {
				continue
			}
			mirrors = append(mirrors, location)
		}
	}
	if mode == ModeOfficial {
		return official
	}
	if mode == ModeBMCLAPI {
		return append(mirrors, official...)
	}
	return append(official, mirrors...)
}

// defaultRegistry 是包级默认注册表，内置解析器在包初始化时注册完成。
var defaultRegistry = NewRegistry()

// RegisterResolver 把自定义下载来源注册到默认注册表。
func RegisterResolver(resolver Resolver) { defaultRegistry.Register(resolver) }

// officialResolver 是官方来源：任何合法的 HTTPS 官方地址都保留官方候选。
type officialResolver struct{}

func (officialResolver) ID() ProviderID { return ProviderOfficial }

func (officialResolver) Resolve(officialURL string, _ Mode) []Location {
	if strings.TrimSpace(officialURL) == "" {
		return nil
	}
	return []Location{{URL: strings.TrimSpace(officialURL), Provider: ProviderOfficial}}
}

// bmclapiResolver 把可映射的官方地址解析为 BMCLAPI 镜像候选。
type bmclapiResolver struct{}

func (bmclapiResolver) ID() ProviderID { return ProviderBMCLAPI }

func (bmclapiResolver) Resolve(officialURL string, mode Mode) []Location {
	if mode == ModeOfficial {
		return nil
	}
	parsed, err := url.Parse(officialURL)
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, "https") ||
		parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil
	}
	mirrorPath, mapped := bmclapiPath(strings.ToLower(parsed.Hostname()), parsed.EscapedPath())
	if !mapped {
		return nil
	}
	mirror := buildMirrorURL(mirrorPath)
	if mirror == "" {
		return nil
	}
	return []Location{{URL: mirror, Provider: ProviderBMCLAPI}}
}
