package instance

import (
	"errors"
	"os"
	"path/filepath"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/launch"
)

// 本文件实现实例级核心隔离的**调用编排**：每个实例拥有独立的
// versions / loaders / libraries / assets / core-index 目录，位于
// instances/<id>/core。
//
// 数据根下的核心目录只作为下载/构建缓存与旧开发数据的迁移来源；所有核心
// 文件的复制、校验、清单提交、索引复制、目录创建与删除全部委托给
// internal/core，本文件不再自行实现文件复制/删除逻辑。

// instanceCoreRel 返回实例核心目录相对数据根的路径。
func instanceCoreRel(instanceID string) string {
	return activeInstanceRel(instanceID) + "/core"
}

// instanceCoreRootFor 返回实例核心目录的绝对路径并校验边界。
func (s *InstanceService) instanceCoreRootFor(instanceID string) (string, error) {
	if !validateInstanceID(instanceID) {
		return "", errors.New("实例标识无效")
	}
	return managedPath(s.root, instanceCoreRel(instanceID))
}

// instanceCoreRootPackage 是无服务实例时的纯路径计算（启动配置解析使用）。
func instanceCoreRootPackage(root, instanceID string) string {
	return filepath.Join(root, "instances", instanceID, "core")
}

// instanceCoreVersionInstalled 判断实例自己的 core 是否包含可用版本：
// 版本 JSON 与安装清单都必须存在，且清单快速校验通过。
//
// 不再接受「只有版本 JSON、没有清单」的目录：清单是核心完整的唯一判据，
// 半份迁移或复制中断的 core 不能被视为已安装。
func instanceCoreVersionInstalled(root, instanceID, versionID string) bool {
	if versionID == "" || !validateInstanceID(instanceID) {
		return false
	}
	coreRoot := instanceCoreRootPackage(root, instanceID)
	versionDir, found, dirErr := artifact.ResolveVersionDir(coreRoot, versionID)
	if dirErr != nil || !found {
		return false
	}
	absolute, err := artifact.ResolveInsideRoot(coreRoot, versionDir+"/"+versionID+".json")
	if err != nil {
		return false
	}
	info, statErr := os.Stat(absolute)
	if statErr != nil || !info.Mode().IsRegular() {
		return false
	}
	manifest, manifestFound, manifestErr := core.ReadManifest(coreRoot, versionID)
	if manifestErr != nil || !manifestFound {
		return false
	}
	report, verifyErr := core.VerifyManifest(coreRoot, manifest, core.VerifyFast)
	return verifyErr == nil && report.Complete() && manifestCoversRuntimeLibraries(coreRoot, manifest)
}

// migrateLegacyInstanceCore 把旧开发布局中共享核心的版本文件复制进实例
// 自己的 core。
//
// 迁移是复制而不是移动：旧数据保持原样，迁移失败/中途退出不会删除或破坏
// 旧缓存。只有复制全部成功、逐文件校验通过并写出清单后，实例才被视为
// 已安装；未完成时下一次调用会从复制步骤重新开始（幂等覆盖）。
func migrateLegacyInstanceCore(root, instanceID, versionID string) error {
	if versionID == "" || !validateInstanceID(instanceID) {
		return nil
	}
	coreRoot := instanceCoreRootPackage(root, instanceID)
	if instanceCoreVersionInstalled(root, instanceID, versionID) {
		return nil
	}
	_, err := core.MaterializeVersion(core.MaterializeOptions{
		SourceRoot:   root,
		TargetRoot:   coreRoot,
		VersionID:    versionID,
		AllowPartial: false,
	})
	return err
}

// materializeInstanceCore 按数据根缓存清单把实例运行所需的全部文件复制到
// 实例自己的 core，并写入实例级安装清单。
//
// strict 为 true 时任一必需文件缺失或校验失败即返回错误且不写清单（安装/迁移
// 正式路径）；为 false 时尽量复制已存在的文件并写入清单，由随后的校验报告
// 缺失项（修复入口）。
func (s *InstanceService) materializeInstanceCore(instanceID, versionID string, strict bool) error {
	coreRoot, err := s.instanceCoreRootFor(instanceID)
	if err != nil {
		return err
	}
	_, materializeErr := core.MaterializeVersion(core.MaterializeOptions{
		SourceRoot:   s.root,
		TargetRoot:   coreRoot,
		VersionID:    versionID,
		AllowPartial: !strict,
	})
	if materializeErr != nil {
		return materializeErr
	}
	if _, syncErr := s.syncMapToResources(instanceID, versionID); syncErr != nil {
		return syncErr
	}
	return nil
}

// ensureInstanceCoreMaterialized 确保实例 core 已有该版本的安装清单；
// 没有时从下载缓存按清单生成（缓存文件缺失时允许部分物化，随后校验会报告问题）。
func (s *InstanceService) ensureInstanceCoreMaterialized(instanceID, versionID string) error {
	coreRoot, err := s.instanceCoreRootFor(instanceID)
	if err != nil {
		return err
	}
	if _, found, readErr := core.ReadManifest(coreRoot, versionID); readErr != nil {
		// 实例清单损坏不能静默重写：交给修复/重装流程如实报告。
		return errors.New("实例核心安装清单损坏")
	} else if found {
		return nil
	}
	return s.materializeInstanceCore(instanceID, versionID, false)
}

// instanceCoreHasManifest 判断实例 core 是否已经存在该版本的清单文件。
//
// 用于区分「旧布局迁移（实例 core 从未物化）」与「已物化的核心损坏」：
// 只有前者允许从共享缓存做一次性迁移复制；后者必须由校验/修复流程报告问题，
// 不能在解析启动配置时静默把损坏文件补回来。
func instanceCoreHasManifest(root, instanceID, versionID string) bool {
	if versionID == "" || !validateInstanceID(instanceID) {
		return false
	}
	_, found, err := core.ReadManifest(instanceCoreRootPackage(root, instanceID), versionID)
	return err == nil && found
}

// ensureInstanceCoreDirs 在创建实例时初始化自洽的核心目录骨架。
func (s *InstanceService) ensureInstanceCoreDirs(instanceID string) error {
	coreRoot, err := s.instanceCoreRootFor(instanceID)
	if err != nil {
		return err
	}
	return core.EnsureLayout(coreRoot)
}

// instanceCoreInstalled 是带服务状态的实例核心可用性判断（供列表与安装状态使用）。
func (s *InstanceService) instanceCoreInstalled(instanceID, versionID string) bool {
	return instanceCoreVersionInstalled(s.root, instanceID, versionID)
}

// removeInstanceCoreVersion 删除实例自己 core 中不再需要的旧加载器版本目录。
//
// 只作用于当前实例 core，不触碰其他实例与共享下载缓存；删除经由
// core.RemoveVersionDir（带路径与运行租约校验）。运行中的实例由调用方提前拒绝。
func (s *InstanceService) removeInstanceCoreVersion(instanceID, versionID string) {
	if versionID == "" || !safeVersionDirectoryName(versionID) {
		return
	}
	coreRoot, err := s.instanceCoreRootFor(instanceID)
	if err != nil {
		return
	}
	versionDir, found, dirErr := artifact.ResolveVersionDir(coreRoot, versionID)
	if dirErr != nil || !found {
		return
	}
	_ = core.RemoveVersionDir(coreRoot, versionDir)
}

// CheckInstanceMutable 是实例写操作的统一运行状态检查。
//
// 只要实例存在尚未结束的启动生命周期（preparing / starting_process /
// running / stopping 等），写操作必须被拒绝。调用方应在前端入口和后端
// Wails 方法中都调用本函数，并在取得实例级锁后再次检查。
// launchActiveState 是测试注入接缝：生产路径由 InstanceService.launchActivity（组合根注入
// launch 模块方法）查询；直接调用包级 CheckInstanceMutable 的单测可替换它注入运行状态。
var launchActiveState func(instanceID string) (string, bool)

// CheckInstanceMutable 是不依赖实例服务句柄的运行状态检查（供无法取得服务句柄的路径使用）。
//
// 生产路径（实例服务方法）走 (*InstanceService).checkInstanceMutableLocked，经注入的
// launch 模块查询；本函数只读取测试接缝，未注入时按未运行处理。
func CheckInstanceMutable(instanceID string) error {
	if launchActiveState != nil {
		if _, active := launchActiveState(instanceID); active {
			return launch.ErrInstanceRunning
		}
	}
	return nil
}

// InstanceRunningWriteMessage 是运行中拒绝写入时对用户展示的统一文案。
const InstanceRunningWriteMessage = launch.InstanceRunningWriteMessage

// launchActive 查询实例当前是否处于启动生命周期内：优先使用注入的 launch 模块。
func (s *InstanceService) launchActive(instanceID string) (string, bool) {
	if s != nil && s.launchActivity != nil {
		return s.launchActivity(instanceID)
	}
	if launchActiveState != nil {
		return launchActiveState(instanceID)
	}
	return "", false
}

// checkInstanceMutableLocked 检查运行状态：实例处于启动生命周期内时拒绝写入。
func (s *InstanceService) checkInstanceMutableLocked(instanceID string) error {
	if _, active := s.launchActive(instanceID); active {
		return launch.ErrInstanceRunning
	}
	return nil
}
