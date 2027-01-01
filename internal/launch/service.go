// 本文件定义启动模块实例及其显式构造入口。
//
// W2-7：原 `Configure(Resolvers)` 与一组包级 setter（SetAccountIdentityResolver /
// SetInstanceLaunchResolver / SetInstanceJavaResolver / SetJavaRuntimeResolvers /
// SetJavaMajorResolver / SetPlaySessionRecorder / SetPostLaunchHook /
// SetLaunchOutcomeHook / BindSupervisorEmitter / BindAppToLaunchService）已删除；
// 启动所需的全部外部解析器与进程内可变状态收进 Module，由组合根 internal/app
// 构造唯一一份并注入到 Wails 服务壳（LaunchService）与其他消费者。
//
// 绑定面约束：Wails 绑定只暴露注册类型 LaunchService 上的导出方法；Module 不注册
// 到 application.NewService，因此其导出方法（如 InstanceActiveState）不会进入前端绑定，
// 绑定方法名与参数保持与改造前一致。
package launch

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/database"
	"example.com/ninevoxel/launcher/internal/events"
	"example.com/ninevoxel/launcher/internal/httpclient"
	"example.com/ninevoxel/launcher/internal/lwjgl2arm64"
	"example.com/ninevoxel/launcher/internal/platform"
	"example.com/ninevoxel/launcher/internal/settings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Module 是启动模块实例：持有外部解析器、supervisor、各类缓存与懒初始化状态。
type Module struct {
	// ===== 外部解析器（由组合根经 New 注入） =====

	// resolveInstanceLaunchConfig 解析实例的完整启动配置。
	resolveInstanceLaunchConfig func(instanceID string) (InstanceLaunchConfig, error)
	// resolveInstanceJavaConfig 解析实例的只读 Java 配置（不触发核心核验/迁移）。
	resolveInstanceJavaConfig func(instanceID string) (InstanceLaunchConfig, error)
	// resolveSelectedJavaRuntime 返回全局「已选运行时」路径。
	resolveSelectedJavaRuntime func() (string, error)
	// resolveJavaRuntimeByID 按运行时 ID 返回 Java 可执行文件路径。
	resolveJavaRuntimeByID func(runtimeID string) (string, error)
	// resolveJavaForMajor 按版本要求的大版本挑选运行时；nil 表示未启用自动匹配。
	resolveJavaForMajor func(major int) (string, error)
	// identityResolver 解析账号启动身份；nil 表示不启用账号接入。
	identityResolver AccountIdentityResolver
	// playSessionRecorder 在游戏进程真正退出后回调一次游玩记录。
	playSessionRecorder func(PlaySessionRecord)
	// postLaunchHook 在游戏进入 running 后回调（「启动后最小化」）。
	postLaunchHook func()
	// launchOutcomeHook 在启动异常结束时回调，记录实例级异常标记。
	launchOutcomeHook func(instanceID, outcome string)
	// profileDatabaseProvider 返回启动配置库连接。
	profileDatabaseProvider database.Provider

	// ===== 可测试接缝（生产默认指向真实实现，单测可替换字段） =====

	// requiredJavaMajorFor 返回版本声明的 Java 大版本要求（0 表示未知）。
	requiredJavaMajorFor func(versionID string) int
	// requiredJavaMajorForCore 读取实例 CoreDirectory 中版本声明的大版本要求。
	requiredJavaMajorForCore func(coreRoot, versionID string) int
	// validateJavaPathForLaunch 是启动前 Java 校验的可测试接缝；生产指向 m.validateJavaPath。
	validateJavaPathForLaunch func(path string) JavaValidationResult
	// launchSettingString / Int / Bool 读取设置服务内存快照。
	launchSettingString func(key, fallback string) string
	launchSettingInt    func(key string, fallback int) int
	launchSettingBool   func(key string, fallback bool) bool

	// ===== 进程内可变状态 =====

	// supervisor 是进程内唯一的启动管理器。
	supervisor *supervisor

	// launchLeaseOnce / launchLeaseMgr 进程级运行时租约管理器（惰性创建）。
	launchLeaseOnce sync.Once
	launchLeaseMgr  *core.LeaseManager

	// javaProbeCache 缓存 java -version 探针结果（按文件 stat 指纹）。
	javaProbeCache struct {
		mu      sync.Mutex
		entries map[string]javaProbeCacheEntry
	}

	// javaValidationMutex / javaValidationCache 保存最近一次 Java 校验结果（D-16）。
	javaValidationMutex sync.RWMutex
	javaValidationCache javaValidationSnapshot

	// profileMutex 保护启动配置库连接状态。
	profileMutex  sync.Mutex
	profileDB     *sql.DB
	profileDBErr  *Error
	profileOpened bool

	// gameLogManager 管理进程内活跃的日志通道。
	gameLogManager struct {
		mu      sync.Mutex
		current *gameLogChannel
		last    *gameLogChannel
	}

	// gameLogDir 返回落盘日志所在目录；字段形式便于测试替换为临时目录。
	gameLogDir func() string

	// overlayPrepareMu 串行化 LWJGL2 ARM64 叠加层准备。
	overlayPrepareMu          sync.Mutex
	overlayHTTPClient         *http.Client
	fetchOverlayArtifact      func(ctx context.Context, item *lwjgl2arm64.Download, target string) error
	lwjgl2OverlayDataRoot     func() (string, *Error)
	overlayConfigPathResolver func() string
	overlayAgentVersionArg    string

	// sharedAppMu / sharedApp 保存应用实例（Options 阶段构造时尚未创建，启动钩子绑定）。
	sharedAppMu sync.RWMutex
	sharedApp   *application.App
}

// New 按显式依赖构造启动模块实例。
//
// 语义与原 Configure 一致：nil 字段保持默认值；构造完成后注入的解析器只读。
func New(resolvers Resolvers) *Module {
	m := &Module{
		resolveInstanceLaunchConfig: func(string) (InstanceLaunchConfig, error) {
			return InstanceLaunchConfig{}, errors.New("实例启动解析器尚未初始化")
		},
		resolveSelectedJavaRuntime: func() (string, error) {
			return "", errors.New("Java 运行时解析器尚未初始化")
		},
		resolveJavaRuntimeByID: func(string) (string, error) {
			return "", errors.New("Java 运行时解析器尚未初始化")
		},
		profileDatabaseProvider: func(ctx context.Context) (*sql.DB, error) {
			return database.Default(ctx)
		},
		requiredJavaMajorFor:     requiredJavaMajorVersion,
		requiredJavaMajorForCore: requiredJavaMajorVersionAt,
		launchSettingString:      settings.StringSetting,
		launchSettingInt:         settings.IntSetting,
		launchSettingBool:        settings.BoolSetting,
		gameLogDir:               platform.LogDirectory,
		overlayHTTPClient:        httpclient.New(httpclient.Options{Timeout: 180 * time.Second}),
		lwjgl2OverlayDataRoot:    resolveResourceRoot,
		overlayConfigPathResolver: func() string {
			root, rootErr := resolveResourceRoot()
			if rootErr != nil || root == "" {
				return ""
			}
			return filepath.Join(root, overlaySettingsFileName)
		},
		overlayAgentVersionArg: "-Dninevoxel.overlay.version=" + launcherVersion,
	}
	m.javaProbeCache.entries = make(map[string]javaProbeCacheEntry)
	m.supervisor = &supervisor{owner: m}
	m.validateJavaPathForLaunch = func(path string) JavaValidationResult { return m.validateJavaPath(path) }
	m.fetchOverlayArtifact = m.downloadOverlayArtifactHTTP

	if resolvers.InstanceLaunch != nil {
		m.resolveInstanceLaunchConfig = resolvers.InstanceLaunch
	}
	if resolvers.InstanceJava != nil {
		m.resolveInstanceJavaConfig = resolvers.InstanceJava
	}
	if resolvers.JavaRuntimeByID != nil {
		m.resolveJavaRuntimeByID = resolvers.JavaRuntimeByID
	}
	if resolvers.SelectedJavaRuntime != nil {
		m.resolveSelectedJavaRuntime = resolvers.SelectedJavaRuntime
	}
	if resolvers.JavaForMajor != nil {
		m.resolveJavaForMajor = resolvers.JavaForMajor
	}
	if resolvers.Identity != nil {
		m.identityResolver = resolvers.Identity
	}
	if resolvers.PlaySession != nil {
		m.playSessionRecorder = resolvers.PlaySession
	}
	if resolvers.PostLaunch != nil {
		m.postLaunchHook = resolvers.PostLaunch
	}
	if resolvers.LaunchOutcome != nil {
		m.launchOutcomeHook = resolvers.LaunchOutcome
	}
	if resolvers.DatabaseProvider != nil {
		m.profileDatabaseProvider = resolvers.DatabaseProvider
	}
	return m
}

// NewWailsService 用已构造的模块实例创建并注册 Wails 启动服务壳。
//
// 返回值可直接加入 `application.Options.Services`。
func NewWailsService(m *Module) application.Service {
	return application.NewService(&LaunchService{module: m})
}

// BindApp 绑定应用实例供对话框与日志使用（Options 阶段构造时应用尚不存在）。
func (m *Module) BindApp(wailsApp *application.App) {
	m.sharedAppMu.Lock()
	m.sharedApp = wailsApp
	m.sharedAppMu.Unlock()
}

// BindEmitter 把事件发射器绑定给启动管理器；nil 视为解绑。
func (m *Module) BindEmitter(emitter *events.Emitter) {
	m.supervisor.mu.Lock()
	m.supervisor.emitter = emitter
	m.supervisor.mu.Unlock()
}

// AttachPostLaunch 注入「进入 running 后」的回调（如启动后最小化主窗口）。
func (m *Module) AttachPostLaunch(hook func()) {
	m.postLaunchHook = hook
}
