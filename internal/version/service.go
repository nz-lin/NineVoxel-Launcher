package version

import (
	"strings"
	"sync"

	"example.com/ninevoxel/launcher/internal/source"
)

// DataRootProvider 由外部注入数据根解析函数，避免本包在编译期依赖 artifact 包。
//
// 返回数据根的绝对路径；失败时返回错误（此时缓存读写不可用）。
type DataRootProvider func() (string, error)

// Deps 是版本模块的外部依赖声明。
//
// 由组合根 internal/app 构造并经 New 注入；模块内不再保留包级 setter。
type Deps struct {
	// DataRoot 解析数据根目录；nil 时缓存读写返回 VERSION_LAYOUT_001。
	DataRoot DataRootProvider
	// Selector 是共享的来源选择器（模式与短期健康状态）；nil 时使用固定的仅官方选择器。
	Selector *source.Selector
}

// Service 是版本模块实例：持有数据根依赖与清单内存快照。
//
// 原包级状态（数据根提供者、官方/BMCLAPI 清单内存快照、最近错误码、按版本
// 去重的 ensureCalls）全部收进本结构体；生产路径只在组合根构造一份，不再有
// 包级 SetDataRootProvider。
type Service struct {
	// stateMu 保护 dataRoot、currentSnapshot、bmclSnapshot 与 lastManifestErrorCode，
	// 并充当清单刷新互斥：同一时刻只允许一个刷新流程。
	stateMu sync.Mutex

	// dataRoot 为数据根解析函数；未注入时为 nil。
	dataRoot DataRootProvider

	// selector 是来源选择器（原包级 source.DefaultSelector 已移除，经 Deps 注入）。
	selector *source.Selector

	// currentSnapshot 为官方清单槽的内存副本；nil 表示尚未加载。
	currentSnapshot *manifestSnapshot

	// bmclSnapshot 是 BMCLAPI 清单的内存快照。
	bmclSnapshot *manifestSnapshot

	// lastManifestErrorCode 记录最近一次获取失败的稳定错误码。
	lastManifestErrorCode string

	// ensureCalls 记录正在进行的按版本去重调用，key 为「数据根 + 版本标识」。
	ensureCalls sync.Map
}

// New 按显式依赖构造版本模块实例。
//
// 未注入 Selector 时退化为固定的仅官方选择器（与改造前未装配设置服务时的行为一致）。
func New(deps Deps) *Service {
	if deps.Selector == nil {
		deps.Selector = source.NewSelector(source.SelectorOptions{
			ModeProvider: func() source.Mode { return source.ModeOfficial },
		})
	}
	return &Service{dataRoot: deps.DataRoot, selector: deps.Selector}
}

// resolveDataRoot 解析数据根目录。
//
// 返回绝对路径；未注入或 provider 返回空路径/错误时返回 VERSION_LAYOUT_001。
func (s *Service) resolveDataRoot() (string, *AppError) {
	s.stateMu.Lock()
	provider := s.dataRoot
	s.stateMu.Unlock()

	if provider == nil {
		return "", newSystemError(ErrorCodeDataRootUnavailable, messageDataRootUnavailable, false)
	}

	root, err := provider()
	root = strings.TrimSpace(root)
	if err != nil || root == "" {
		return "", newSystemError(ErrorCodeDataRootUnavailable, messageDataRootUnavailable, true)
	}
	return root, nil
}
