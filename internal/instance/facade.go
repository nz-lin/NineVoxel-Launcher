package instance

import (
	"example.com/ninevoxel/launcher/internal/launch"
)

// InstanceService 是实例子系统对外的 Wails 绑定壳。
//
// 壳本身不保存任何领域状态：按子域拆分的 CatalogService / InstallService / TrashService /
// PlayStatsService / BatchService 各自持有同一份实例后端，InstanceService 的每个绑定方法
// 只做参数转发，因此前端绑定路径、方法名与签名保持完全不变。
type InstanceService struct {
	backend   *instanceBackend
	catalog   *CatalogService
	installer *InstallService
	trash     *TrashService
	playStats *PlayStatsService
	batch     *BatchService
}

// New 按显式依赖构造实例子系统并装配各子域服务（供组合根与测试使用）。
//
// 生产路径的数据库连接使用进程级共享池（database.Default），由组合根在打开
// 共享池并完成迁移之后调用；测试可直接构造 &instanceBackend{root: ...} 隔离数据根。
func New(deps Deps) *InstanceService {
	backend := newBackend(deps)
	return &InstanceService{
		backend:   backend,
		catalog:   newCatalogService(backend),
		installer: newInstallService(backend),
		trash:     newTrashService(backend),
		playStats: newPlayStatsService(backend),
		batch:     newBatchService(backend),
	}
}

// BatchDeleteInstances 逐个把实例移入回收站。
//
// 复用单实例删除，保留取消安装、核心引用回收、选中项重建等既有语义。
// 运行中的实例会被跳过；其他实例继续处理，最终列表以数据库为准。
func (s *InstanceService) BatchDeleteInstances(req BatchDeleteRequest) (BatchResult, error) {
	return s.batch.BatchDeleteInstances(req)
}

// BatchUpdateInstances 批量修改分组和/或收藏状态。
//
// 每个实例单独校验运行状态并落盘，某个实例失败不会回滚已成功的其他实例；
// 调用方必须展示逐项结果，不能把部分成功显示成全部成功。
func (s *InstanceService) BatchUpdateInstances(req BatchUpdateRequest) (BatchResult, error) {
	return s.batch.BatchUpdateInstances(req)
}

// BatchCreateInstances 批量创建独立的实例壳并排队安装。
//
// 相同 (Minecraft 版本, 加载器, 加载器版本) 已存在时跳过，重复提交同一批次不会
// 重复堆积。创建失败只影响当前条目。为防一次性创建大量实例后同时跑几十个安装
// JVM，后台安装由两个 worker 逐个启动，每完成一个才开始下一个；下载仍共用全局队列。
func (s *InstanceService) BatchCreateInstances(req BatchCreateRequest) (BatchCreateResult, error) {
	return s.batch.BatchCreateInstances(req)
}

// ClearEndedInstallationTasks 收起任务中心里已结束的实例安装记录。
//
// 只清除用于展示历史阶段（completed / failed / cancelled）的 InstallationStage，
// 不卸载实例、不删除文件，也不抹掉 failed 的 InstallationError：实例页仍能据此
// 提供重试入口。仍在 installing 的任务保持运行，但记录清理时间，使它稍后结束
// 时不再重新残留一条“已结束”阶段。返回实际收起的已结束记录数。
func (s *InstanceService) ClearEndedInstallationTasks() (int, error) {
	return s.installer.ClearEndedInstallationTasks()
}

// CheckLaunchJava 检查实例启动所需的 Java 是否可用。
//
// 返回 Ready=false 时界面应弹出「安装或指定 Java」的对话框，并用
// RequiredJavaMajor 预选要下载的大版本。它不是错误：缺 Java 是可预期的、
// 用户可自行解决的状态。
func (s *InstanceService) CheckLaunchJava(req JavaReadinessRequest) (launch.JavaReadiness, error) {
	return s.installer.CheckLaunchJava(req)
}

// ResolveLaunchConfigForStart 抢占同实例的后台核验，并执行正式启动的权威检查。
//
// 作为 *instanceBackend 的方法，由组合根在装配启动解析器时绑定到当前实例服务，
// 不再依赖包级默认实例单例。
func (s *InstanceService) ResolveLaunchConfigForStart(instanceID string) (LaunchConfig, error) {
	return s.installer.ResolveLaunchConfigForStart(instanceID)
}

// UninstallLoader returns an instance to the vanilla core. Loader-only version
// files are removed and jar mods are disabled so the next launch is truly vanilla.
func (s *InstanceService) UninstallLoader(req IDRequest) (Instance, error) {
	return s.installer.UninstallLoader(req)
}

// UpdateLoader switches an instance to a new loader release and starts a real
// reinstall. The old loader directory is removed only after the new install succeeds.
func (s *InstanceService) UpdateLoader(req ChangeLoaderRequest) (Instance, error) {
	return s.installer.UpdateLoader(req)
}

// DeleteVersionPatch 删除实例的版本声明覆盖，恢复核心声明。
func (s *InstanceService) DeleteVersionPatch(req IDRequest) (VersionPatchDocument, error) {
	return s.catalog.DeleteVersionPatch(req)
}

// ReadVersionPatch 读取实例当前的版本声明覆盖。
func (s *InstanceService) ReadVersionPatch(req IDRequest) (VersionPatchDocument, error) {
	return s.catalog.ReadVersionPatch(req)
}

// SaveVersionPatch 保存实例当前的版本声明覆盖。
//
// 写入前必须通过 launch 的合并校验：语法正确但语义非法的补丁会让实例
// 直接无法启动，不能等到下次启动才发现。
func (s *InstanceService) SaveVersionPatch(req SaveVersionPatchRequest) (VersionPatchDocument, error) {
	return s.catalog.SaveVersionPatch(req)
}

// RecordPlaySession 记录一次已结束的游戏会话。
func (s *InstanceService) RecordPlaySession(record launch.PlaySessionRecord) error {
	return s.playStats.RecordPlaySession(record)
}

// RebuildCoreForUser 重建当前选中实例自己的游戏核心。
//
// 保留无参签名供设置页使用：实际执行的是「当前选中实例」的实例级核心
// 重建（instances/<id>/core），不再替换数据根下的共享目录。需要显式指定
// 实例时使用 RebuildInstanceCore。
func (s *InstanceService) RebuildCoreForUser() (RebuildCoreResult, error) {
	return s.installer.RebuildCoreForUser()
}

// RebuildInstanceCore 重建单个实例自己的核心。
//
// 与旧共享核心重建的区别：只读取并替换 instances/<id>/core，不触碰其他
// 实例，也不替换数据根下的共享下载缓存。运行中的实例直接拒绝。
func (s *InstanceService) RebuildInstanceCore(req IDRequest) (RebuildCoreResult, error) {
	return s.installer.RebuildInstanceCore(req)
}

// CleanupUnusedCore 回收无人引用的核心版本目录。
//
// 只删「由启动器安装」（存在合法清单）且无人引用的版本；用户手动放入的目录、
// 仍被实例引用的版本、正在运行使用的版本一律跳过。
func (s *InstanceService) CleanupUnusedCore() (ReclaimReport, error) {
	return s.installer.CleanupUnusedCore()
}

// CleanupUnusedCoreForUser 回收无人引用的核心版本。
//
// 供设置页的「清理未使用核心」入口调用。返回统计而不是静默执行：用户点这个
// 按钮就是为了知道「到底释放了多少、为什么有些没删」。
func (s *InstanceService) CleanupUnusedCoreForUser() (ReclaimReport, error) {
	return s.installer.CleanupUnusedCoreForUser()
}

// RepairInstanceForUser 修复实例依赖的核心资源。
//
// 与安装不同，修复只补齐缺失或损坏的文件；当问题超出修复能力
// （加载器产物或版本元数据损坏）时，返回 NeedsReinstall 让界面引导用户重装。
func (s *InstanceService) RepairInstanceForUser(req RepairInstanceRequest) (RepairReport, error) {
	return s.installer.RepairInstanceForUser(req)
}

// VerifyInstance 校验实例依赖的核心资源完整性。
//
// 逐文件计算哈希（L2）：这是「知道到底坏没坏」的唯一方式，
// 只比对存在性与大小会漏掉内容被替换的情况。
func (s *InstanceService) VerifyInstance(req VerifyInstanceRequest) (VerifyInstanceResult, error) {
	return s.installer.VerifyInstance(req)
}

// CancelInstall 取消一个正在排队/下载/执行的实例安装任务。
// 取消会同时终止该实例操作组下的下载队列任务；后台 worker 会在清理后
// 将实例写为可重试的 failed，并通过独立安装阶段明确区分取消与失败。
func (s *InstanceService) CancelInstall(req IDRequest) (Instance, error) {
	return s.installer.CancelInstall(req)
}

func (s *InstanceService) CreateInstance(c Config) (Instance, error) {
	return s.catalog.CreateInstance(c)
}

// CreateInstanceGroup 创建一个新的实例分组。
func (s *InstanceService) CreateInstanceGroup(req CreateInstanceGroupRequest) (InstanceGroupList, error) {
	return s.catalog.CreateInstanceGroup(req)
}

// DeleteInstance moves the instance and its files into the instance recycle bin.
//
// 正在安装的实例会先取消下载并等待安装协程退出，再归档目录；
// 这样用户不必等安装完成就能移除实例。
func (s *InstanceService) DeleteInstance(req IDRequest) (List, error) {
	return s.catalog.DeleteInstance(req)
}

// DeleteInstanceGroup 删除分组；非空分组必须把实例迁移到目标分组。
func (s *InstanceService) DeleteInstanceGroup(req DeleteInstanceGroupRequest) (InstanceGroupList, error) {
	return s.catalog.DeleteInstanceGroup(req)
}

func (s *InstanceService) InstallInstance(req IDRequest) (Instance, error) {
	return s.installer.InstallInstance(req)
}

// ListInstanceGroups 返回所有实例分组。
func (s *InstanceService) ListInstanceGroups() (InstanceGroupList, error) {
	return s.catalog.ListInstanceGroups()
}

func (s *InstanceService) ListInstances() (List, error) {
	return s.catalog.ListInstances()
}

// OpenInstanceFolder resolves the backend-owned game directory before opening it.
func (s *InstanceService) OpenInstanceFolder(req IDRequest) error {
	return s.catalog.OpenInstanceFolder(req)
}

func (s *InstanceService) SelectInstance(req IDRequest) (List, error) {
	return s.catalog.SelectInstance(req)
}

func (s *InstanceService) ServiceShutdown() error {
	return s.backend.ServiceShutdown()
}

func (s *InstanceService) UpdateInstance(req UpdateRequest) (Instance, error) {
	return s.catalog.UpdateInstance(req)
}

// PreviewInstanceCoreSpace 在重建实例核心前预估磁盘空间，不执行任何写入。
func (s *InstanceService) PreviewInstanceCoreSpace(req IDRequest) (CoreSpacePreview, error) {
	return s.installer.PreviewInstanceCoreSpace(req)
}

func (s *InstanceService) DeleteInstancePermanently(req TrashIDRequest) (TrashList, error) {
	return s.trash.DeleteInstancePermanently(req)
}

func (s *InstanceService) EmptyInstanceTrash() (TrashList, error) {
	return s.trash.EmptyInstanceTrash()
}

func (s *InstanceService) ListInstanceTrash() (TrashList, error) {
	return s.trash.ListInstanceTrash()
}

func (s *InstanceService) RestoreInstanceFromTrash(req TrashIDRequest) (List, error) {
	return s.trash.RestoreInstanceFromTrash(req)
}
