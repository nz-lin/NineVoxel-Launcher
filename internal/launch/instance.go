package launch

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"example.com/ninevoxel/launcher/internal/settings"
)

const (
	// defaultLaunchMemoryMB 是实例与全局设置都未提供内存时的保守默认值。
	defaultLaunchMemoryMB = 8192

	// minLaunchMemoryMB 与 maxLaunchMemoryMB 与实例配置的存储范围保持一致。
	minLaunchMemoryMB = 512
	maxLaunchMemoryMB = 1024 * 1024
)

// InstanceLaunchConfig is the backend-owned subset needed to launch an
// instance. It deliberately uses no instance/runtime package types so the
// assemble layer can inject resolvers without creating import cycles.
type InstanceLaunchConfig struct {
	GameDirectory string
	MCVersion     string
	// BaseMCVersion 是实例选择的原版 Minecraft 版本；MCVersion 在加载器实例里
	// 可能是加载器版本 id，不能拿它单独推断旧版 Java 基线。
	BaseMCVersion string

	// PatchDirectory 是实例补丁目录（绝对路径）；为空表示没有实例级覆盖。
	//
	// 不出后端：它是宿主路径，只用于读取版本声明覆盖。
	PatchDirectory string

	// CoreDirectory 是实例自己的核心目录（绝对路径），启动时只读取这里。
	CoreDirectory string

	// MemoryMode 决定内存取值来源；MemoryMB 仅在 custom 模式下生效。
	MemoryMode MemoryMode
	MemoryMB   int

	// JVMMode 决定是否采用实例自己的 JVM 参数。
	JVMMode JVMMode
	JVMArgs string

	// JavaMode 决定 Java 来源；两个字段仅在对应模式下生效。
	JavaMode            JavaMode
	CustomJavaPath      string
	CustomJavaRuntimeID string

	Installed bool
}

// Resolver injection points are populated by internal/app before any launch.
// Paths never cross the Wails service boundary.
var (
	resolveInstanceLaunchConfig = func(string) (InstanceLaunchConfig, error) {
		return InstanceLaunchConfig{}, errors.New("实例启动解析器尚未初始化")
	}
	resolveInstanceJavaConfig  func(string) (InstanceLaunchConfig, error)
	resolveSelectedJavaRuntime = func() (string, error) {
		return "", errors.New("Java 运行时解析器尚未初始化")
	}
	resolveJavaRuntimeByID = func(string) (string, error) {
		return "", errors.New("Java 运行时解析器尚未初始化")
	}
	// resolveJavaForMajor 按版本要求的 Java 大版本挑选运行时。
	//
	// 未注入时为空，调用方必须判空：自动匹配是增强能力，缺失时退回
	// 「已选运行时」，不能让启动直接失败。
	resolveJavaForMajor func(int) (string, error)
	// requiredJavaMajorFor 返回版本声明的 Java 大版本要求（0 表示未知）。
	//
	// 抽成变量是为了让「自动匹配」本身可测：真实实现要读核心根的版本 JSON，
	// 单元测试不该为此准备一整份版本元数据。
	requiredJavaMajorFor = requiredJavaMajorVersion
	// requiredJavaMajorForCore 是实例路径的真实实现：读取实例自己 CoreDirectory
	// 里的版本声明（含继承链）。非实例兼容路径仍使用上面的 requiredJavaMajorFor。
	requiredJavaMajorForCore = requiredJavaMajorVersionAt
	launchSettingString      = settings.StringSetting
	launchSettingInt         = settings.IntSetting
	launchSettingBool        = settings.BoolSetting
)

// SetInstanceLaunchResolver injects the local-first instance resolver.
func SetInstanceLaunchResolver(resolver func(string) (InstanceLaunchConfig, error)) {
	if resolver != nil {
		resolveInstanceLaunchConfig = resolver
	}
}

// SetInstanceJavaResolver 注入只读配置解析器，使 Java 预检不触发核心核验或迁移。
func SetInstanceJavaResolver(resolver func(string) (InstanceLaunchConfig, error)) {
	resolveInstanceJavaConfig = resolver
}

// SetJavaRuntimeResolvers injects runtime-ID and selected-runtime resolution.
func SetJavaRuntimeResolvers(
	byID func(string) (string, error),
	selected func() (string, error),
) {
	if byID != nil {
		resolveJavaRuntimeByID = byID
	}
	if selected != nil {
		resolveSelectedJavaRuntime = selected
	}
}

// SetJavaMajorResolver 注入「按版本要求的 Java 大版本挑选运行时」的解析器。
//
// 由 internal/app 在装配阶段绑定到 runtime 包：launch 不直接依赖 runtime，
// 避免把运行时探测与下载带进启动参数组装的依赖链。
func SetJavaMajorResolver(resolver func(int) (string, error)) {
	if resolver != nil {
		resolveJavaForMajor = resolver
	}
}

// Java 来源取值，供启动前检查把「为什么能用」告诉界面。
const (
	// JavaSourceInstanceCustom 表示实例显式指定的 Java 可执行文件。
	JavaSourceInstanceCustom = "instance_custom"
	// JavaSourceInstanceManaged 表示实例指定的启动器托管运行时。
	JavaSourceInstanceManaged = "instance_managed"
	// JavaSourceGlobalPath 表示全局设置里的 Java 路径。
	JavaSourceGlobalPath = "global_path"
	// JavaSourceAutoMajor 表示按版本声明的大版本自动匹配到的运行时。
	JavaSourceAutoMajor = "auto_major"
	// JavaSourceSelected 表示回退到「已选运行时」。
	JavaSourceSelected = "selected"
	// JavaSourceMissing 表示没有任何可用的 Java。
	JavaSourceMissing = "missing"
)

// JavaReadiness 描述一次启动前的 Java 可用性。
//
// 它存在的意义是让界面在**启动之前**知道「缺什么、缺哪个大版本」，从而弹出
// 可操作的对话框，而不是让用户点一下启动、读一条错误、再自己去 Java 管理器里
// 猜要装哪个版本。
type JavaReadiness struct {
	// Ready 表示按启动时的优先级已经能解析出 Java。
	Ready bool `json:"ready"`
	// InstanceID 是被检查的实例。
	InstanceID string `json:"instanceId"`
	// VersionID 是实例实际启动的版本；空表示实例未安装。
	VersionID string `json:"versionId"`
	// RequiredJavaMajor 是版本声明的 Java 大版本要求；0 表示未知。
	RequiredJavaMajor int `json:"requiredJavaMajor"`
	// Source 是解析结果来自哪一级优先级，取值见 JavaSource*。
	Source string `json:"source"`
	// Message 是 Ready 为 false 时的可读原因。
	Message string `json:"message"`
}

// ResolveInstanceJavaReadiness 用与启动完全相同的优先级解析实例的 Java。
//
// 与 resolveStartLaunchRequest 共用 resolveJavaPath：两处各写一份「怎么挑
// Java」迟早会漂移，表现为「检查说可以启动，启动却报缺少 Java」。
//
// 参数 instanceID 为实例标识。返回的 *Error 只在实例本身不可读时出现；
// 「找不到 Java」通过 Ready=false 表达，不当作错误。
func ResolveInstanceJavaReadiness(instanceID string) (JavaReadiness, *Error) {
	id := strings.TrimSpace(instanceID)
	if id == "" {
		return JavaReadiness{}, newInputError(ErrorCodeLaunchRequest, "请先选择要启动的实例。")
	}
	resolver := resolveInstanceJavaConfig
	if resolver == nil {
		resolver = resolveInstanceLaunchConfig
	}
	config, err := resolver(id)
	if err != nil {
		return JavaReadiness{}, newInputError(ErrorCodeLaunchRequest, err.Error())
	}
	versionID := strings.TrimSpace(config.MCVersion)
	readiness := JavaReadiness{
		InstanceID:        id,
		VersionID:         versionID,
		RequiredJavaMajor: requiredJavaMajorForConfig(config, versionID),
	}
	if !config.Installed {
		readiness.Source = JavaSourceMissing
		readiness.Message = "实例游戏资源尚未安装完成，请先完成安装。"
		return readiness, nil
	}

	_, source, javaErr := resolveJavaPath(config, versionID)
	readiness.Source = source
	if javaErr != nil {
		readiness.Message = javaErr.Message
		return readiness, nil
	}
	readiness.Ready = true
	return readiness, nil
}

// resolveJavaPath 按固定优先级解析要使用的 Java 可执行文件。
//
// 优先级（顺序不可调整，改动会直接改变用户已配置的 Java 是否生效）：
//  1. 实例显式指定的托管运行时 / 可执行文件；
//  2. 全局设置里的 Java 路径；
//  3. 按版本声明的大版本自动匹配；
//  4. 已选运行时。
//
// 第 3 步优先于第 4 步的理由：用户通常不会手动配置 Java，而「已选运行时」
// 往往只是上次装某个版本时选中的那个——用 Java 25 跑要求 Java 8 的 1.7.10
// 会直接崩，版本 JSON 里的 javaVersion.majorVersion 才是权威要求。
//
// 返回解析出的路径、来源标记与错误。错误只在「确实没有可用 Java」或
// 「实例指定的运行时不可用」时出现；后者刻意不静默回退，否则用户会以为
// 自己指定的 Java 生效了。
func resolveJavaPath(config InstanceLaunchConfig, versionID string) (string, string, *Error) {
	switch config.JavaMode {
	case JavaManaged:
		javaPath, javaErr := resolveJavaRuntimeByID(config.CustomJavaRuntimeID)
		if javaErr != nil {
			return "", JavaSourceMissing, newInputError(ErrorCodeLaunchRequest,
				"实例指定的 Java 运行时不可用："+javaErr.Error())
		}
		return javaPath, JavaSourceInstanceManaged, nil
	case JavaCustom:
		if custom := strings.TrimSpace(config.CustomJavaPath); custom != "" {
			return custom, JavaSourceInstanceCustom, nil
		}
	}

	if globalPath := strings.TrimSpace(launchSettingString(settings.KeyLaunchJavaPath, "")); globalPath != "" {
		return globalPath, JavaSourceGlobalPath, nil
	}

	if resolveJavaForMajor != nil {
		if major := requiredJavaMajorForConfig(config, versionID); major > 0 {
			path, majorErr := resolveJavaForMajor(major)
			if majorErr == nil {
				return path, JavaSourceAutoMajor, nil
			}
			// 严格策略：自动选择必须命中版本声明的大版本，不能用「已选运行时」
			//（可能是更高版本）静默替代，否则界面/要求与实际进程不一致。
			return "", JavaSourceMissing, newInputError(ErrorCodeLaunchRequest,
				fmt.Sprintf("该实例需要 Java %d，但未找到对应版本。请下载 Java %d 或在设置中明确指定可执行文件。", major, major))
		}
	}

	javaPath, javaErr := resolveSelectedJavaRuntime()
	if javaErr != nil {
		return "", JavaSourceMissing, newInputError(ErrorCodeLaunchRequest,
			"未找到可用的 Java：请安装或指定一个 Java 运行时。")
	}
	return javaPath, JavaSourceSelected, nil
}

// resolveStartLaunchRequest turns an instance-scoped request into the complete
// structured request consumed by the existing launch plan builder.
//
// The instance manifest is authoritative when InstanceID is present: callers
// cannot override its game directory, version, Java or memory. Additional JVM
// and game arguments supplied by the request are still appended and validated
// by the existing argument pipeline.
func resolveStartLaunchRequest(req StartLaunchRequest) (StartLaunchRequest, *Error) {
	resolved := req
	instanceID := strings.TrimSpace(resolved.InstanceID)
	instanceCustomJVM := false
	if instanceID != "" {
		config, err := resolveInstanceLaunchConfig(instanceID)
		if err != nil {
			return StartLaunchRequest{}, newInputError(ErrorCodeLaunchRequest, err.Error())
		}
		if !config.Installed {
			return StartLaunchRequest{}, newInputError(ErrorCodeLaunchRequest,
				"实例游戏资源尚未安装完成，请先完成安装。")
		}

		resolved.GameDirectory = config.GameDirectory
		resolved.VersionID = config.MCVersion
		resolved.JavaPath = ""
		resolved.patchDirectory = config.PatchDirectory
		resolved.CoreDirectory = config.CoreDirectory

		// 内存：模式决定是否采用实例值。跟随全局时置 0，交给下面的全局回退。
		if config.MemoryMode == MemoryCustom {
			resolved.MemoryMB = config.MemoryMB
		} else {
			resolved.MemoryMB = 0
		}

		// JVM 参数：仅 custom 模式采用实例值。特别注意 follow-global 时
		// 必须完全不拼接——旧实现无条件 append，导致「跟随全局」也会带上
		// 实例参数，与模式语义矛盾。
		if config.JVMMode == JVMCustom {
			instanceCustomJVM = true
			instanceArgs := splitLegacyArguments(config.JVMArgs)
			resolved.AdditionalJvmArgs = append(resolved.AdditionalJvmArgs, instanceArgs...)
		}

		// Java：只有显式选择 managed / custom 时才覆盖全局。
		javaPath, _, javaErr := resolveJavaPath(config, resolved.VersionID)
		if javaErr != nil {
			return StartLaunchRequest{}, javaErr
		}
		resolved.JavaPath = javaPath
	}

	if strings.TrimSpace(resolved.JavaPath) == "" {
		javaPath, _, javaErr := resolveJavaPath(InstanceLaunchConfig{}, resolved.VersionID)
		if javaErr != nil {
			return StartLaunchRequest{}, javaErr
		}
		resolved.JavaPath = javaPath
	}

	memoryMB := resolved.MemoryMB
	if memoryMB <= 0 {
		memoryMB = launchSettingInt(settings.KeyLaunchMaxMemoryMb, defaultLaunchMemoryMB)
	}
	if memoryMB <= 0 {
		memoryMB = defaultLaunchMemoryMB
	}
	if memoryMB < minLaunchMemoryMB || memoryMB > maxLaunchMemoryMB {
		return StartLaunchRequest{}, newInputError(ErrorCodeLaunchRequest,
			fmt.Sprintf("最大内存必须介于 %d MB 和 %d MB 之间。", minLaunchMemoryMB, maxLaunchMemoryMB))
	}
	// 全局最小内存下限：实例或全局取值低于该值时提升到下限，避免过小堆无法启动。
	if minimumMB := launchSettingInt(settings.KeyLaunchMinMemoryMb, 0); minimumMB > minLaunchMemoryMB && memoryMB < minimumMB {
		if minimumMB > maxLaunchMemoryMB {
			minimumMB = maxLaunchMemoryMB
		}
		memoryMB = minimumMB
	}
	resolved.MemoryMB = memoryMB
	// 全局 JVM 预设：实例选择自定义参数时不叠加，避免覆盖用户意图。
	if !instanceCustomJVM {
		resolved.AdditionalJvmArgs = append(resolved.AdditionalJvmArgs,
			jvmPresetArguments(launchSettingString(settings.KeyLaunchJVMPreset, "standard"))...)
	}
	resolved.AdditionalJvmArgs = withMaxHeap(resolved.AdditionalJvmArgs, memoryMB)
	// 全局窗口参数：实例未自定义时默认使用设置页持久化的全屏/分辨率。
	fullscreen := launchSettingBool(settings.KeyLaunchFullscreen, false)
	width := launchSettingInt(settings.KeyLaunchResolutionWidth, 854)
	height := launchSettingInt(settings.KeyLaunchResolutionHeight, 480)
	if width < settings.MinLaunchResolutionWidth || width > settings.MaxLaunchResolutionWidth {
		width = 854
	}
	if height < settings.MinLaunchResolutionHeight || height > settings.MaxLaunchResolutionHeight {
		height = 480
	}
	resolved.AdditionalGameArgs = withWindowArguments(resolved.AdditionalGameArgs, fullscreen, width, height)

	return resolved, nil
}

// jvmPresetArguments 把持久化的全局 JVM 预设映射为参数列表。
func jvmPresetArguments(preset string) []string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "aikar":
		return []string{
			"-XX:+UseG1GC", "-XX:+ParallelRefProcEnabled", "-XX:MaxGCPauseMillis=200",
			"-XX:+UnlockExperimentalVMOptions", "-XX:+DisableExplicitGC", "-XX:+AlwaysPreTouch",
			"-XX:G1NewSizePercent=30", "-XX:G1MaxNewSizePercent=40", "-XX:G1HeapRegionSize=8M",
			"-XX:G1ReservePercent=20", "-XX:G1HeapWastePercent=5", "-XX:G1MixedGCCountTarget=4",
			"-XX:InitiatingHeapOccupancyPercent=15", "-XX:G1MixedGCLiveThresholdPercent=90",
			"-XX:G1RSetUpdatingPauseTimePercent=5", "-XX:SurvivorRatio=32",
			"-XX:+PerfDisableSharedMem", "-XX:MaxTenuringThreshold=1",
		}
	case "zgc":
		return []string{"-XX:+UseZGC"}
	case "shenandoah":
		return []string{"-XX:+UseShenandoahGC"}
	case "standard", "":
		return nil
	default:
		return nil
	}
}

// withWindowArguments 去除调用方重复的窗口参数后追加全局设置值。
func withWindowArguments(args []string, fullscreen bool, width, height int) []string {
	filtered := make([]string, 0, len(args)+4)
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		switch arg {
		case "--fullscreen":
			continue
		case "--width", "--height":
			skipNext = true
			continue
		}
		filtered = append(filtered, arg)
	}
	if fullscreen {
		filtered = append(filtered, "--fullscreen")
	}
	filtered = append(filtered, "--width", fmt.Sprintf("%d", width), "--height", fmt.Sprintf("%d", height))
	return filtered
}

// RequiredJavaMajorForVersion 返回某个版本声明的 Java 大版本要求；0 表示未知。
//
// 供启动器在装配阶段复用同一套判定（安装器选择 Java 时也要用）：
// 两处各写一份「怎么读版本要求」迟早会漂移。
func RequiredJavaMajorForVersion(versionID string) int {
	if major := requiredJavaMajorVersion(versionID); major > 0 {
		return major
	}
	return legacyJavaMajorForRelease(versionID)
}

// requiredJavaMajorVersion 返回某个版本声明的 Java 大版本要求。
//
// 读的是核心根里的版本 JSON（含继承链合并）：加载器版本的 JSON 通常不重复声明
// javaVersion，要求来自它继承的原版版本，因此必须走合并链而不是只读顶层文件。
//
// 任何读取失败或未声明都返回 0：这是「不知道要求」，调用方应退回原有逻辑，
// 而不是把启动卡死在这里。
func requiredJavaMajorVersion(versionID string) int {
	id := strings.TrimSpace(versionID)
	if id == "" {
		return 0
	}
	resourceRoot, rootErr := resolveResourceRoot()
	if rootErr != nil {
		return 0
	}
	return requiredJavaMajorVersionAt(resourceRoot, id)
}

// requiredJavaMajorForConfig 选择 Java 要求解析根：实例启动/就绪检查有
// CoreDirectory 时只读实例自己的 core；没有 CoreDirectory 的旧调用/测试夹具
// 才退回原有的共享 resource root 兼容路径。
func requiredJavaMajorForConfig(config InstanceLaunchConfig, versionID string) int {
	var major int
	if coreRoot := strings.TrimSpace(config.CoreDirectory); coreRoot != "" {
		major = requiredJavaMajorForCore(coreRoot, versionID)
	} else {
		major = requiredJavaMajorFor(versionID)
	}
	if major > 0 {
		return major
	}
	// 1.17 之前的版本 JSON 没有 javaVersion 字段；不能因为元数据未声明就
	// 把 1.7.10/Forge 这类旧实例交给“已选运行时”（通常是较新的 Java）。
	// 只对确认是 1.16.5 及更早的正式版使用 Java 8 基线；较新版本仍以
	// 元数据声明为准，未知或无法解析的版本返回 0，不猜测。
	baseVersion := strings.TrimSpace(config.BaseMCVersion)
	if baseVersion == "" {
		baseVersion = versionID
	}
	return legacyJavaMajorForRelease(baseVersion)
}

// legacyMinecraftReleasePattern 匹配仍使用 Java 8 基线的旧式正式版本号。
// 仅接受 `1.x`、`1.x.y`、`1.x.y.z` 这类完整版本，不把快照/预发布/加载器
// 版本 id 当成可推断的正式版。
var legacyMinecraftReleasePattern = regexp.MustCompile(`^1\.([0-9]{1,2})(?:\.[0-9]{1,3}){0,3}$`)

// legacyJavaMajorForRelease 返回旧版 Minecraft 的保守 Java 基线。
//
// 1.16.5 及更早的正式版运行在 Java 8 上；1.17 起的需求由版本元数据声明。
func legacyJavaMajorForRelease(version string) int {
	matches := legacyMinecraftReleasePattern.FindStringSubmatch(strings.TrimSpace(version))
	if len(matches) != 2 {
		return 0
	}
	minor := 0
	for _, char := range matches[1] {
		minor = minor*10 + int(char-'0')
	}
	if minor <= 16 {
		return 8
	}
	return 0
}

// requiredJavaMajorVersionAt 从指定核心根读取版本声明的 Java 大版本要求。
func requiredJavaMajorVersionAt(coreRoot, versionID string) int {
	id := strings.TrimSpace(versionID)
	if id == "" || strings.TrimSpace(coreRoot) == "" {
		return 0
	}
	traits, traitsErr := AssessVersionTraits(coreRoot, id)
	if traitsErr != nil {
		return 0
	}
	if traits.JavaMajorVersion <= 0 {
		return 0
	}
	return traits.JavaMajorVersion
}

// withMaxHeap removes caller-provided heap-size flags and appends the
// instance-owned maximum heap size. This makes the instance memory setting the
// single source of truth and prevents duplicate -Xmx flags from producing
// order-dependent JVM behaviour.
func withMaxHeap(args []string, memoryMB int) []string {
	result := make([]string, 0, len(args)+1)
	skipNext := false
	for _, arg := range args {
		if skipNext {
			skipNext = false
			continue
		}
		trimmed := strings.TrimSpace(arg)
		lower := strings.ToLower(trimmed)
		if lower == "-xmx" || lower == "-xx:maxheapsize" {
			skipNext = true
			continue
		}
		if strings.HasPrefix(lower, "-xmx") || strings.HasPrefix(lower, "-xx:maxheapsize=") {
			continue
		}
		result = append(result, arg)
	}
	return append(result, fmt.Sprintf("-Xmx%dM", memoryMB))
}
