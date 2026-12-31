package runtime

import (
	"context"
	"database/sql"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/events"
	"example.com/ninevoxel/launcher/internal/source"
	"example.com/ninevoxel/launcher/internal/version"
)

// VersionMetadataEnsurer 确保指定 Minecraft 版本的版本 JSON 已就位（由版本模块注入）。
type VersionMetadataEnsurer interface {
	EnsureVersionMetadata(versionID string) *version.AppError
}

// Deps 是运行时模块的外部依赖声明。
//
// 由组合根 internal/app 构造并经 New 注入；模块内不再保留包级 setter
// （原 SetPreferredJavaPathProvider / SetLocalJavaPathProvider /
// SetLegacyJavaPathMigration 已移除）。
type Deps struct {
	// PreferredJavaPath 返回「用户显式指定的 Java 路径」；nil 或空串表示未指定。
	PreferredJavaPath func() string
	// LocalJavaPaths 返回手动绑定的全部本机 Java 路径。
	LocalJavaPaths func() []string
	// LegacyJavaPath 返回旧的单一 launch.javaPath 设置值（用于迁移）。
	LegacyJavaPath func() string
	// ClearLegacyJavaPath 清除旧的单一 launch.javaPath 设置。
	ClearLegacyJavaPath func() error
	// Versions 是版本子系统；用于解析 Java 需求时按需补齐版本元数据。
	Versions VersionMetadataEnsurer
	// Selector 是共享来源选择器（与 version/download/loader/instance 共用）；nil 时使用固定仅官方选择器。
	Selector *source.Selector
}

// Service 是运行时模块实例：持有外部依赖与进程内状态。
//
// 原包级状态（探测缓存、事件发射器 once、数据库连接 once、活动安装登记表、
// 旧路径迁移提供者）全部收进本结构体；生产路径只在组合根构造一份。
type Service struct {
	deps Deps
	// selector 是共享来源选择器；由组合根经 Deps 注入，nil 时在 New 中回退为固定仅官方选择器。
	selector *source.Selector

	// probeCache 保存最近一次探测结果（进程内缓存，5 分钟有效）。
	probeCache struct {
		mu       sync.Mutex
		result   RuntimeProbeResult
		probedAt time.Time
		valid    bool
	}

	// emitterOnce / emitter 惰性创建并绑定事件发射器。
	emitterOnce sync.Once
	emitter     *events.Emitter

	// dbOnce / db / dbErr 惰性获取共享池数据库连接（连接归共享池所有，不关闭）。
	dbOnce sync.Once
	db     *sql.DB
	dbErr  *AppError

	// cancels 是进程内的活动安装登记表。
	cancels *runtimeInstallCancelRegistry

	// localProbeList 是本机探测入口的测试接缝：nil 时调用 ListRuntimes。
	localProbeList func() (RuntimeList, *AppError)

	// progressSink 是进度事件接缝的测试替换点：nil 时走 emitRuntimeProgress。
	progressSink func(taskID, state string, progress float64, errorCode string)
}

// New 按显式依赖构造运行时模块实例。
func New(deps Deps) *Service {
	selector := deps.Selector
	if selector == nil {
		selector = source.NewSelector(source.SelectorOptions{
			ModeProvider: func() source.Mode { return source.ModeOfficial },
		})
	}
	return &Service{
		deps:     deps,
		selector: selector,
		cancels: &runtimeInstallCancelRegistry{
			active: make(map[string]map[*runtimeInstallCancelHandle]context.CancelFunc),
		},
	}
}

// detectLocalRuntimes 执行本机探测（测试可通过 localProbeList 替换为空实现）。
func (s *Service) detectLocalRuntimes() (RuntimeList, *AppError) {
	if s.localProbeList != nil {
		return s.localProbeList()
	}
	return s.ListRuntimes()
}

// emitProgress 发射一次安装进度：测试替换了 progressSink 时走接缝，否则走事件发射器。
func (s *Service) emitProgress(taskID, state string, progress float64, errorCode string) {
	if s.progressSink != nil {
		s.progressSink(taskID, state, progress, errorCode)
		return
	}
	s.emitRuntimeProgress(taskID, state, progress, errorCode)
}
