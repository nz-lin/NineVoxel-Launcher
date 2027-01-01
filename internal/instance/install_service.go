package instance

import (
	"example.com/ninevoxel/launcher/internal/launch"
)

// InstallService 是安装与核心子域服务：实例安装/取消、加载器安装与切换、核心修复/核验/重建、清理、空间预估与启动前检查。
//
// 子域服务共享进程内唯一的实例后端（数据库、锁与工作线程），对外只暴露本子域的方法，
// 可经 NewInstallService 用显式依赖独立构造并用假依赖单测。
type InstallService struct {
	backend *instanceBackend
}

// NewInstallService 用显式依赖独立构造安装与核心子域服务。
func NewInstallService(deps Deps) *InstallService {
	return &InstallService{backend: newBackend(deps)}
}

// newInstallService 用共享后端构造子域服务（供 InstanceService 壳装配）。
func newInstallService(backend *instanceBackend) *InstallService {
	return &InstallService{backend: backend}
}

// ClearEndedInstallationTasks 收起任务中心里已结束的实例安装记录。
//
// 只清除用于展示历史阶段（completed / failed / cancelled）的 InstallationStage，
// 不卸载实例、不删除文件，也不抹掉 failed 的 InstallationError：实例页仍能据此
// 提供重试入口。仍在 installing 的任务保持运行，但记录清理时间，使它稍后结束
// 时不再重新残留一条“已结束”阶段。返回实际收起的已结束记录数。
func (s *InstallService) ClearEndedInstallationTasks() (int, error) {
	return s.backend.ClearEndedInstallationTasks()
}

// CheckLaunchJava 检查实例启动所需的 Java 是否可用。
//
// 返回 Ready=false 时界面应弹出「安装或指定 Java」的对话框，并用
// RequiredJavaMajor 预选要下载的大版本。它不是错误：缺 Java 是可预期的、
// 用户可自行解决的状态。
func (s *InstallService) CheckLaunchJava(req JavaReadinessRequest) (launch.JavaReadiness, error) {
	return s.backend.CheckLaunchJava(req)
}

// ResolveLaunchConfigForStart 抢占同实例的后台核验，并执行正式启动的权威检查。
//
// 作为 *instanceBackend 的方法，由组合根在装配启动解析器时绑定到当前实例服务，
// 不再依赖包级默认实例单例。
func (s *InstallService) ResolveLaunchConfigForStart(instanceID string) (LaunchConfig, error) {
	return s.backend.ResolveLaunchConfigForStart(instanceID)
}

// UninstallLoader returns an instance to the vanilla core. Loader-only version
// files are removed and jar mods are disabled so the next launch is truly vanilla.
func (s *InstallService) UninstallLoader(req IDRequest) (Instance, error) {
	return s.backend.UninstallLoader(req)
}

// UpdateLoader switches an instance to a new loader release and starts a real
// reinstall. The old loader directory is removed only after the new install succeeds.
func (s *InstallService) UpdateLoader(req ChangeLoaderRequest) (Instance, error) {
	return s.backend.UpdateLoader(req)
}

// RebuildCoreForUser 重建当前选中实例自己的游戏核心。
//
// 保留无参签名供设置页使用：实际执行的是「当前选中实例」的实例级核心
// 重建（instances/<id>/core），不再替换数据根下的共享目录。需要显式指定
// 实例时使用 RebuildInstanceCore。
func (s *InstallService) RebuildCoreForUser() (RebuildCoreResult, error) {
	return s.backend.RebuildCoreForUser()
}

// RebuildInstanceCore 重建单个实例自己的核心。
//
// 与旧共享核心重建的区别：只读取并替换 instances/<id>/core，不触碰其他
// 实例，也不替换数据根下的共享下载缓存。运行中的实例直接拒绝。
func (s *InstallService) RebuildInstanceCore(req IDRequest) (RebuildCoreResult, error) {
	return s.backend.RebuildInstanceCore(req)
}

// CleanupUnusedCore 回收无人引用的核心版本目录。
//
// 只删「由启动器安装」（存在合法清单）且无人引用的版本；用户手动放入的目录、
// 仍被实例引用的版本、正在运行使用的版本一律跳过。
func (s *InstallService) CleanupUnusedCore() (ReclaimReport, error) {
	return s.backend.CleanupUnusedCore()
}

// CleanupUnusedCoreForUser 回收无人引用的核心版本。
//
// 供设置页的「清理未使用核心」入口调用。返回统计而不是静默执行：用户点这个
// 按钮就是为了知道「到底释放了多少、为什么有些没删」。
func (s *InstallService) CleanupUnusedCoreForUser() (ReclaimReport, error) {
	return s.backend.CleanupUnusedCoreForUser()
}

// RepairInstanceForUser 修复实例依赖的核心资源。
//
// 与安装不同，修复只补齐缺失或损坏的文件；当问题超出修复能力
// （加载器产物或版本元数据损坏）时，返回 NeedsReinstall 让界面引导用户重装。
func (s *InstallService) RepairInstanceForUser(req RepairInstanceRequest) (RepairReport, error) {
	return s.backend.RepairInstanceForUser(req)
}

// VerifyInstance 校验实例依赖的核心资源完整性。
//
// 逐文件计算哈希（L2）：这是「知道到底坏没坏」的唯一方式，
// 只比对存在性与大小会漏掉内容被替换的情况。
func (s *InstallService) VerifyInstance(req VerifyInstanceRequest) (VerifyInstanceResult, error) {
	return s.backend.VerifyInstance(req)
}

// CancelInstall 取消一个正在排队/下载/执行的实例安装任务。
// 取消会同时终止该实例操作组下的下载队列任务；后台 worker 会在清理后
// 将实例写为可重试的 failed，并通过独立安装阶段明确区分取消与失败。
func (s *InstallService) CancelInstall(req IDRequest) (Instance, error) {
	return s.backend.CancelInstall(req)
}

func (s *InstallService) InstallInstance(req IDRequest) (Instance, error) {
	return s.backend.InstallInstance(req)
}

// PreviewInstanceCoreSpace 在重建实例核心前预估磁盘空间，不执行任何写入。
func (s *InstallService) PreviewInstanceCoreSpace(req IDRequest) (CoreSpacePreview, error) {
	return s.backend.PreviewInstanceCoreSpace(req)
}
