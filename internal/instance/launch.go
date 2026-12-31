package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/launch"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/settings"
)

// launchDataRoot is replaceable in tests; production always uses artifact.DataRoot.
var launchDataRoot = artifact.DataRoot

// settingBoolForLaunch 是启动前检查开关的读取接缝；生产指向设置服务。
var settingBoolForLaunch = settings.BoolSetting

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
	LWJGL2Arm64Mode     launch.LWJGL2Arm64Mode
	Installed           bool
}

func normalizeLWJGL2Arm64InstanceMode(mode launch.LWJGL2Arm64Mode) launch.LWJGL2Arm64Mode {
	switch mode {
	case launch.LWJGL2Arm64FollowGlobal, launch.LWJGL2Arm64Auto, launch.LWJGL2Arm64ForceOn, launch.LWJGL2Arm64Off:
		return mode
	default:
		return launch.LWJGL2Arm64FollowGlobal
	}
}

// ResolveLaunchConfig reads instance.json as the source of truth and returns
// the absolute game directory plus launch settings.
//
// The SQLite index is deliberately not consulted here. If the user moved or
// deleted the instance folder, the launch must fail explicitly instead of
// launching a path remembered only by an old index row.
func ResolveLaunchConfig(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(nil, instanceID, verifyLaunchConfig)
}

// ResolveLaunchConfigForStart 抢占同实例的后台核验，并执行正式启动的权威检查。
//
// 作为 *InstanceService 的方法，由组合根在装配启动解析器时绑定到当前实例服务，
// 不再依赖包级默认实例单例。
func (s *InstanceService) ResolveLaunchConfigForStart(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(s, instanceID, prioritizeLaunchConfig)
}

// ResolveJavaLaunchConfig 只读取启动配置与安装标记，Java 预检不扫描核心或迁移文件。
func ResolveJavaLaunchConfig(instanceID string) (LaunchConfig, error) {
	return resolveLaunchConfig(nil, instanceID, readLaunchConfig)
}

type launchConfigMode uint8

const (
	readLaunchConfig launchConfigMode = iota
	verifyLaunchConfig
	prioritizeLaunchConfig
)

func resolveLaunchConfig(service *InstanceService, instanceID string, mode launchConfigMode) (LaunchConfig, error) {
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
		reservation, acquired = service.prioritizeCoreVerification(root, id)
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
		if reservation.service != nil {
			// 旧 Forge 清单曾漏记 universal / fmlcore 等运行期文件；只对疑似
			// 缺失的实例重算安装计划并补齐，修复已经安装但无法启动的实例。
			changed, ensureErr := reservation.service.ensureLegacyForgeRuntimeArtifacts(
				reservation.ctx, id, manifest.MCVersion, manifest.Loader, manifest.LoaderVersion, launchVersionID)
			if ensureErr != nil {
				return LaunchConfig{}, fmt.Errorf("补全加载器运行文件失败：%w", ensureErr)
			}
			if changed {
				reservation.service.invalidateLaunchVerification(id, reservation.generation)
			}
			// Forge 1.16.3–1.16.5 的旧 ModLauncher 在 Java 8u321+ 上会调用
			// 已被 JDK 移除的构造器；启动前准备 ModLauncher 8.1.3，classpath
			// 阶段再把旧的 8.x 替换掉。仅对声明了 Forge 的实例读取版本元数据。
			if manifest.Loader == string(loader.KindForge) {
				compatChanged, compatErr := reservation.service.ensureForgeModLauncherCompatibility(
					reservation.ctx, id, launchVersionID)
				if compatErr != nil {
					return LaunchConfig{}, fmt.Errorf("补全 Forge ModLauncher 兼容文件失败：%w", compatErr)
				}
				if compatChanged {
					reservation.service.invalidateLaunchVerification(id, reservation.generation)
				}
			}
		}
		// 默认只做存在性/大小检查并在失败时自动补全；上次异常退出过的实例
		// 消费标记后升级为完整哈希校验。用户显式关闭启动前检查时跳过这一层。
		if !settingBoolForLaunch(settings.KeyLaunchSkipFileCheck, false) {
			fullVerify := consumeInstanceLaunchAbnormal(root, id)
			level := core.VerifyFast
			if fullVerify {
				level = core.VerifyFull
			}
			complete, entry, ok := verifyCoreForLaunch(reservation.ctx, root, id, launchVersionID, level)
			if reservation.ctx.Err() != nil {
				return LaunchConfig{}, errors.New("实例核心核验已取消，请重试启动")
			}
			// 先记录本次核验结论，补全失败时列表也能立即反映真实状态。
			if ok && reservation.service != nil {
				reservation.service.recordLaunchVerification(id, reservation.generation, entry)
			} else if reservation.service != nil {
				reservation.service.invalidateLaunchVerification(id, reservation.generation)
			}
			needsNativeRepair := reservation.service != nil &&
				reservation.service.versionDeclaresNatives(launchVersionID) &&
				!reservation.service.nativesReady(id)
			if (!complete || needsNativeRepair) && reservation.service != nil {
				report, repairErr := reservation.service.repairInstance(reservation.ctx, id, nil)
				if repairErr != nil {
					if reservation.ctx.Err() != nil {
						return LaunchConfig{}, errors.New("实例核心核验已取消，请重试启动")
					}
					return LaunchConfig{}, fmt.Errorf("补全实例文件失败：%w", repairErr)
				}
				if report.NeedsReinstall {
					reason := strings.TrimSpace(report.Reason)
					if reason == "" {
						reason = "缺少无法自动恢复的加载器文件"
					}
					return LaunchConfig{}, fmt.Errorf("实例文件无法自动修复：%s。请到实例详情执行校验并修复或重新安装。", reason)
				}
				complete, entry, ok = verifyCoreForLaunch(reservation.ctx, root, id, launchVersionID, core.VerifyFast)
				if reservation.ctx.Err() != nil {
					return LaunchConfig{}, errors.New("实例核心核验已取消，请重试启动")
				}
			}
			installed = complete && !entry.LegacyClientJarBad
			if ok && reservation.service != nil {
				reservation.service.recordLaunchVerification(id, reservation.generation, entry)
			} else if reservation.service != nil {
				reservation.service.invalidateLaunchVerification(id, reservation.generation)
			}
			if !installed && reservation.service != nil && !complete {
				return LaunchConfig{}, errors.New("实例文件缺失或损坏，自动修复后仍不完整。请到实例详情执行校验并修复或重新安装。")
			}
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
		LWJGL2Arm64Mode:     normalizeLWJGL2Arm64InstanceMode(manifest.LWJGL2Arm64Mode),
		Installed:           installed,
	}, nil
}
