package launch

import (
	"example.com/ninevoxel/launcher/internal/database"
)

// Resolvers 聚合 launch 需要的外部依赖回调与解析器。
//
// launch 不能直接依赖 instance / runtime / account / database（存在依赖环或
// 分层倒置），这些能力统一由装配层通过 Configure 注入。结构体字段语义：
//   - 每个字段可独立缺省：nil 字段不覆盖已有值，便于不同装配阶段分步补齐；
//   - 注入只发生在启动期，运行期只读；
//   - 测试可直接改包级变量或多次 Configure。
type Resolvers struct {
	// InstanceLaunch 解析实例的启动配置（游戏目录、核心参数等）。
	InstanceLaunch func(instanceID string) (InstanceLaunchConfig, error)
	// InstanceJava 解析实例的只读 Java 配置（不触发核心核验/迁移）。
	InstanceJava func(instanceID string) (InstanceLaunchConfig, error)
	// JavaRuntimeByID 按运行时 ID 返回 Java 可执行文件路径。
	JavaRuntimeByID func(runtimeID string) (string, error)
	// SelectedJavaRuntime 返回全局「已选运行时」路径。
	SelectedJavaRuntime func() (string, error)
	// JavaForMajor 按版本要求的大版本挑选运行时（缺失可为 nil）。
	JavaForMajor func(major int) (string, error)
	// Identity 解析账号启动身份。
	Identity AccountIdentityResolver
	// PlaySession 在游戏进程真正退出后回调一次游玩记录。
	PlaySession func(PlaySessionRecord)
	// PostLaunch 在游戏进入 running 后回调（如「启动后最小化」）。
	PostLaunch func()
	// LaunchOutcome 在启动异常结束时回调，用于记录实例级异常标记。
	LaunchOutcome func(instanceID, outcome string)
	// DatabaseProvider 返回启动配置库连接。
	DatabaseProvider database.Provider
}

// Configure 按字段覆盖方式应用依赖注入；nil 字段保持原值。
//
// 装配层可在不同阶段多次调用（例如 main 注入 PostLaunch、instance 服务
// 构造时注入 PlaySession），最终效果等价于一次完整注入。
func Configure(resolvers Resolvers) {
	if resolvers.InstanceLaunch != nil {
		resolveInstanceLaunchConfig = resolvers.InstanceLaunch
	}
	if resolvers.InstanceJava != nil {
		resolveInstanceJavaConfig = resolvers.InstanceJava
	}
	if resolvers.JavaRuntimeByID != nil {
		resolveJavaRuntimeByID = resolvers.JavaRuntimeByID
	}
	if resolvers.SelectedJavaRuntime != nil {
		resolveSelectedJavaRuntime = resolvers.SelectedJavaRuntime
	}
	if resolvers.JavaForMajor != nil {
		resolveJavaForMajor = resolvers.JavaForMajor
	}
	if resolvers.Identity != nil {
		SetAccountIdentityResolver(resolvers.Identity)
	}
	if resolvers.PlaySession != nil {
		playSessionRecorder = resolvers.PlaySession
	}
	if resolvers.PostLaunch != nil {
		postLaunchHook = resolvers.PostLaunch
	}
	if resolvers.LaunchOutcome != nil {
		launchOutcomeHook = resolvers.LaunchOutcome
	}
	if resolvers.DatabaseProvider != nil {
		profileDatabaseProvider = resolvers.DatabaseProvider
	}
}
