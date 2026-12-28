package instance

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/launch"
	"example.com/ninevoxel/launcher/internal/loader"
)

// launchDataRoot is replaceable in tests; production always uses artifact.DataRoot.
var launchDataRoot = artifact.DataRoot

// LaunchConfig is the filesystem-level configuration needed to launch one
// instance. It is intentionally not exposed through the Wails service: the
// game directory is an absolute path and must stay in the backend.
type LaunchConfig struct {
	GameDirectory string
	// CoreDirectory 是实例自己的核心目录（instances/<id>/core）。
	CoreDirectory string
	MCVersion     string
	// BaseMCVersion 是实例选择的原版 Minecraft 版本（不含加载器）。
	BaseMCVersion string
	MemoryMB      int
	MemoryMode    launch.MemoryMode
	JVMArgs       string
	JVMMode       launch.JVMMode
	// PatchDirectory 是实例补丁目录的绝对路径；空表示没有实例级覆盖。
	PatchDirectory string
	// JavaMode 决定 Java 来源；只在 managed / custom 时才采用下面两个字段。
	//
	// 必须一起返回：之前只返回路径不返回模式，启动侧无法区分「用户显式指定」
	// 与「未指定」，表现为实例专属 Java 保存后仍然跟随全局。
	JavaMode            launch.JavaMode
	CustomJavaPath      string
	CustomJavaRuntimeID string
	Installed           bool
}

// ResolveLaunchConfig reads instance.json as the source of truth and returns
// the absolute game directory plus launch settings.
//
// The SQLite index is deliberately not consulted here. If the user moved or
// deleted the instance folder, the launch must fail explicitly instead of
// launching a path remembered only by an old index row.
func ResolveLaunchConfig(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(instanceID, verifyLaunchConfig)
}

// ResolveLaunchConfigForStart 抢占同实例的后台核验，并执行正式启动的权威检查。
func ResolveLaunchConfigForStart(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(instanceID, prioritizeLaunchConfig)
}

// ResolveJavaLaunchConfig 只读取启动配置与安装标记，Java 预检不扫描核心或迁移文件。
func ResolveJavaLaunchConfig(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(instanceID, readLaunchConfig)
}

type launchConfigMode uint8

const (
	readLaunchConfig launchConfigMode = iota
	verifyLaunchConfig
	prioritizeLaunchConfig
)

func resolveLaunchConfig(instanceID string, mode launchConfigMode) (LaunchConfig, error) {
	id := strings.TrimSpace(instanceID)
	if !validateInstanceID(id) {
		return LaunchConfig{}, errors.New("实例标识无效")
	}

	root, rootErr := launchDataRoot()
	if rootErr != nil {
		return LaunchConfig{}, errors.New("无法访问实例数据目录")
	}
	var reservation *coreLaunchVerification
	if mode == prioritizeLaunchConfig {
		var acquired bool
		reservation, acquired = prioritizeCoreVerification(root, id)
		if !acquired {
			return LaunchConfig{}, errors.New("实例核心核验已取消，请重试启动")
		}
		defer reservation.release()
	}
	instanceDirectory, pathErr := artifact.ResolveInsideRoot(root, activeInstanceRel(id))
	if pathErr != nil {
		return LaunchConfig{}, errors.New("实例目录无效")
	}
	manifest, manifestErr := readInstanceManifest(instanceDirectory)
	if errors.Is(manifestErr, errManifestNotFound) {
		return LaunchConfig{}, errInstanceNotFound
	}
	if manifestErr != nil {
		return LaunchConfig{}, manifestErr
	}
	if manifest.ID != id {
		return LaunchConfig{}, errors.New("实例清单标识不匹配")
	}
	if manifest.TrashedAtMS > 0 {
		return LaunchConfig{}, errors.New("实例位于回收站，无法启动")
	}

	gameDirectory, err := artifact.ResolveInsideRoot(root, activeGameRel(id))
	if err != nil {
		return LaunchConfig{}, errors.New("实例游戏目录无效")
	}
	if info, statErr := filepath.Abs(gameDirectory); statErr == nil {
		gameDirectory = info
	}
	coreDirectory, coreErr := artifact.ResolveInsideRoot(root, instanceCoreRel(id))
	if coreErr != nil {
		return LaunchConfig{}, errors.New("实例核心目录无效")
	}
	if info, statErr := filepath.Abs(coreDirectory); statErr == nil {
		coreDirectory = info
	}

	launchVersionID := strings.TrimSpace(manifest.VersionID)
	if launchVersionID == "" {
		launchVersionID = manifest.MCVersion
	}
	if _, pathErr := artifact.ValidateRelativePath(launchVersionID); pathErr != nil || strings.ContainsAny(launchVersionID, `/\\:`) {
		return LaunchConfig{}, errors.New("实例启动版本标识无效")
	}
	// 旧开发数据可能仍把版本放在共享核心：在实例首次解析启动配置时按清单
	// 把必需文件迁移到实例自己的 core；之后启动只读取实例 core。
	// 只有实例 core 从未物化（没有清单）时才迁移；已有清单但文件损坏时
	// 不在这里静默重拷，交给校验/修复流程如实报告。
	if mode != readLaunchConfig && manifest.InstallationState == "installed" && !instanceCoreHasManifest(root, id, launchVersionID) {
		_ = migrateLegacyInstanceCore(root, id, launchVersionID)
	}
	installed := manifest.InstallationState == "installed"
	// 旧清单漏记 NeoForge universal，升级应用后首次启动先做一次幂等补记，
	// 避免要求用户重新下载几十 MB 的加载器。只在正式启动路径写盘。
	if installed && mode == prioritizeLaunchConfig {
		if _, upgradeErr := upgradeLegacyNeoForgeRuntime(root, id, launchVersionID); upgradeErr != nil {
			return LaunchConfig{}, upgradeErr
		}
	}
	if installed && mode == verifyLaunchConfig {
		installed = instanceCoreVersionInstalled(root, id, launchVersionID)
	}
	if installed && mode == prioritizeLaunchConfig {
		complete, entry, ok := verifyCoreForLaunch(reservation.ctx, root, id, launchVersionID)
		if reservation.ctx.Err() != nil {
			return LaunchConfig{}, errors.New("实例核心核验已取消，请重试启动")
		}
		installed = complete && !entry.LegacyClientJarBad
		if ok && reservation.service != nil {
			reservation.service.recordLaunchVerification(id, reservation.generation, entry)
		} else if reservation.service != nil {
			reservation.service.invalidateLaunchVerification(id, reservation.generation)
		}
	}
	// Forge 1.5.2 的 FML 从游戏目录 lib/ 读取旧库。启动前从受清单管理的
	// 实例核心里补回缺失文件，文件内容已按固定 SHA-1 校验。
	if installed && mode == prioritizeLaunchConfig &&
		manifest.Loader == string(loader.KindForge) && manifest.MCVersion == "1.5.2" {
		if _, legacyErr := ensureLegacyFMLInGameDir(root, id, launchVersionID); legacyErr != nil {
			return LaunchConfig{}, legacyErr
		}
	}
	// 模式字段可能为空（旧数据或前端的部分提交）：归一化为「跟随全局」，
	// 避免空字符串在 switch 里落空后行为不确定。
	javaMode := manifest.JavaMode
	if javaMode != launch.JavaManaged && javaMode != launch.JavaCustom {
		javaMode = launch.JavaFollowGlobal
	}
	memoryMode := manifest.MemoryMode
	if memoryMode != launch.MemoryCustom {
		memoryMode = launch.MemoryFollowGlobal
	}
	jvmMode := manifest.JVMMode
	if jvmMode != launch.JVMCustom {
		jvmMode = launch.JVMFollowGlobal
	}
	// 补丁目录只在存在时返回：不存在的目录交给 launch 侧按「无覆盖」处理，
	// 而不是让每次读取都先 Stat 一个必然不存在的路径。
	patchDirectory := ""
	if patchAbsolute, pathErr := artifact.ResolveInsideRoot(root, patchesRel(id)); pathErr == nil {
		if info, statErr := os.Stat(patchAbsolute); statErr == nil && info.IsDir() {
			if absolute, absErr := filepath.Abs(patchAbsolute); absErr == nil {
				patchDirectory = absolute
			}
		}
	}
	return LaunchConfig{
		GameDirectory:       gameDirectory,
		CoreDirectory:       coreDirectory,
		MCVersion:           launchVersionID,
		BaseMCVersion:       manifest.MCVersion,
		MemoryMB:            manifest.MemoryMB,
		MemoryMode:          memoryMode,
		JVMArgs:             manifest.JVMArgs,
		JVMMode:             jvmMode,
		PatchDirectory:      patchDirectory,
		JavaMode:            javaMode,
		CustomJavaPath:      manifest.CustomJavaPath,
		CustomJavaRuntimeID: manifest.CustomJavaRuntimeID,
		Installed:           installed,
	}, nil
}
