// 本文件是 download 包对来源规则的薄门面。
//
// 官方 URL → BMCLAPI 的路径规则、模式与自动健康状态都在 internal/source；
// 本文件只保留兼容 SourceRegistry 与下载 URL 的基础安全校验，禁止再维护
// 第二套 host switch 或路径替换规则。
package download

import (
	"net/url"
	"strings"

	"example.com/ninevoxel/launcher/internal/source"
)

const (
	// officialScheme 是唯一允许的下载协议。
	officialScheme = "https"
	// defaultMirrorHost 仅用于日志兼容与测试断言；镜像地址由 source 生成。
	defaultMirrorHost = "bmclapi2.bangbang93.com"
	// logPathSegmentCount 是日志里保留的路径段数。
	logPathSegmentCount = 2
)

// SourceRegistry 是下载来源的兼容门面。
//
// fixedMode 非空时用于测试或显式构造；否则动态读取共享 source.Selector。
type SourceRegistry struct {
	fixedMode *source.Mode
	selector  *source.Selector
}

// NewSourceRegistry 用旧布尔语义构造固定模式：false=official，true=bmclapi。
//
// 生产路径应使用 NewSourceRegistryFromSelector 注入共享选择器；保留该构造函数便于测试与历史代码。
func NewSourceRegistry(mirrorEnabled bool) *SourceRegistry {
	mode := source.ModeOfficial
	if mirrorEnabled {
		mode = source.ModeBMCLAPI
	}
	return NewSourceRegistryForMode(mode)
}

// NewSourceRegistryForMode 用指定模式构造固定模式的注册表。
func NewSourceRegistryForMode(mode source.Mode) *SourceRegistry {
	return &SourceRegistry{fixedMode: &mode}
}

// NewSourceRegistryFromSelector 用注入的来源选择器构造动态注册表。
func NewSourceRegistryFromSelector(selector *source.Selector) *SourceRegistry {
	return &SourceRegistry{selector: selector}
}

func (r *SourceRegistry) currentSelector() *source.Selector {
	if r != nil && r.selector != nil {
		return r.selector
	}
	if r != nil && r.fixedMode != nil {
		mode := *r.fixedMode
		return source.NewSelector(source.SelectorOptions{
			ModeProvider:    func() source.Mode { return mode },
			BMCLAPIInterval: -1,
		})
	}
	return source.NewSelector(source.SelectorOptions{})
}

// Mode 返回注册表当前的下载源模式。
func (r *SourceRegistry) Mode() source.Mode {
	return r.currentSelector().Mode()
}

// Selector 返回注册表使用的选择器；固定模式注册表会新建一个无节流的本地选择器。
func (r *SourceRegistry) Selector() *source.Selector {
	return r.currentSelector()
}

// Locate 返回官方地址的候选位置（模式基础顺序，未应用临时健康重排）。
func (r *SourceRegistry) Locate(officialURL string) ([]source.Location, *Error) {
	trimmed := strings.TrimSpace(officialURL)
	if trimmed == "" {
		return nil, newInputError(ErrorCodeSource, messageSourceEmpty)
	}
	if appErr := r.ValidateURL(trimmed); appErr != nil {
		return nil, appErr
	}
	return source.Locate(trimmed, r.Mode()), nil
}

// Candidates 返回官方地址的候选位置。
func (r *SourceRegistry) Candidates(officialURL string) ([]source.Location, *Error) {
	return r.Locate(officialURL)
}

// ValidateURL 校验下载地址的基本安全属性，不限制 host。
//
// 下载 URL 来自版本或加载器元数据，可能使用新增的 Maven 域名；BMCLAPI 也可能把
// 请求重定向到轮换的 CDN。将信任边界放在 HTTPS、合法主机名、无 userinfo 上，
// 避免固定 host 列表让合法的新来源或镜像 CDN 突然不可用。
func (r *SourceRegistry) ValidateURL(raw string) *Error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return newInputError(ErrorCodeSource, messageSourceEmpty)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil {
		return newInputError(ErrorCodeSource, messageSourceInvalid)
	}
	if !strings.EqualFold(parsed.Scheme, officialScheme) {
		return newInputError(ErrorCodeSource, messageSourceNotHTTPS)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || parsed.User != nil {
		return newInputError(ErrorCodeSource, messageSourceInvalid)
	}
	return nil
}

// HostOf 返回地址的 host（小写），用于日志。
func HostOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// PathPrefixOf 返回路径的前两段，用于日志。
func PathPrefixOf(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil {
		return ""
	}
	if strings.TrimSpace(parsed.Hostname()) == "" {
		return ""
	}
	segments := strings.Split(strings.Trim(parsed.EscapedPath(), "/"), "/")
	kept := make([]string, 0, logPathSegmentCount)
	for _, segment := range segments {
		if segment == "" {
			continue
		}
		kept = append(kept, segment)
		if len(kept) == logPathSegmentCount {
			break
		}
	}
	if len(kept) == 0 {
		return ""
	}
	return strings.Join(kept, "/")
}
