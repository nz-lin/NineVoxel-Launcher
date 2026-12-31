package instance

import (
	"context"
	"errors"

	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/events"
	"example.com/ninevoxel/launcher/internal/launch"
	"example.com/ninevoxel/launcher/internal/source"
	"example.com/ninevoxel/launcher/internal/version"
)

// Downloads 是实例安装/修复流程所需的下载队列能力。
//
// 接口定义在消费方（instance）：实现由组合根注入（download 模块实例），
// instance 不再直接调用 download 的包级函数，也不再依赖隐含的全局队列。
type Downloads interface {
	// StartTransferPlan 提交一份下载计划并返回受理结果。
	StartTransferPlan(ctx context.Context, plan download.TransferPlan) (download.TaskAccepted, error)
	// GetTransferTask 查询单个下载任务（轮询进度与终态）。
	GetTransferTask(id string) (download.DownloadTaskView, error)
	// CancelDownloadOperation 取消某个操作组下所有未结束的计划任务。
	CancelDownloadOperation(operationID string) error
}

// Versions 是实例安装/修复所需的版本子系统能力。
//
// 由组合根注入版本模块实例：instance 只声明用到的两个方法，不依赖版本模块其余能力。
type Versions interface {
	// PrepareInstallation 解析版本安装信息（下载计划、natives 安装步骤与 Java 需求）。
	PrepareInstallation(versionID string) (version.Installation, error)
	// EnsureVersionMetadata 确保指定 Minecraft 版本的版本 JSON 已就位。
	EnsureVersionMetadata(versionID string) *version.AppError
}

// InstallJavaResolver 解析加载器安装器所需的 Java 路径。
//
// 语义与启动优先级一致：实例运行时 → 实例路径 → 全局路径 → 按 MC 版本声明自动匹配。
// 第三个参数是 MC 版本：没有显式配置时按该版本声明的 Java 要求自动匹配。
// 安装器对 Java 版本同样敏感——用 Java 25 跑 1.7.10 的 Forge installer 会直接失败。
type InstallJavaResolver func(customPath, customRuntimeID, mcVersion string) (string, error)

// Deps 是实例模块的外部依赖声明。
//
// 由组合根 internal/app 构造并经 New 注入；模块内不再保留包级 setter。
type Deps struct {
	// Downloads 是下载队列；安装/修复路径必需，nil 时这些路径返回明确错误。
	Downloads Downloads
	// InstallJava 解析加载器安装器使用的 Java；nil 时安装器安装路径返回明确错误。
	InstallJava InstallJavaResolver
	// Versions 是版本子系统；nil 时安装/修复/元数据获取路径返回明确错误。
	Versions Versions
	// Selector 是共享来源选择器（与 version/download 模块共用）；nil 时使用固定仅官方选择器。
	Selector *source.Selector
	// LaunchActivity 查询实例的启动生命周期状态（由 launch 模块注入）；nil 时按未运行处理。
	LaunchActivity func(instanceID string) (string, bool)
	// JavaReadiness 解析实例启动所需 Java 可用性（由 launch 模块注入）。
	JavaReadiness func(instanceID string) (launch.JavaReadiness, *launch.Error)
	// RebuildEmitter 是核心重建进度事件发射器；由组合根创建并绑定应用实例。
	// nil 时模块内部自建一个未绑定发射器（单测与无界面场景）。
	RebuildEmitter *events.Emitter
}

// defaultInstanceSelector 是未注入选择器时（单测直接构造 &InstanceService{}）使用的固定仅官方选择器。
var defaultInstanceSelector = source.NewSelector(source.SelectorOptions{
	ModeProvider: func() source.Mode { return source.ModeOfficial },
})

// sourceSelector 返回实例模块使用的来源选择器；未注入时退回固定仅官方选择器。
func (s *InstanceService) sourceSelector() *source.Selector {
	if s != nil && s.selector != nil {
		return s.selector
	}
	return defaultInstanceSelector
}

// ensureMinecraftMetadata 确保 Minecraft 版本元数据就位（供 loader.EnsureProfile 使用）。
func (s *InstanceService) ensureMinecraftMetadata(versionID string) *version.AppError {
	if s == nil || s.versions == nil {
		return &version.AppError{
			Code:      version.ErrorCodeVersionJSON,
			Message:   "版本服务尚未接入，无法获取版本元数据。",
			Retryable: true,
			Category:  version.CategorySystem,
		}
	}
	return s.versions.EnsureVersionMetadata(versionID)
}

// prepareInstallation 解析版本安装信息；版本服务尚未注入时返回明确错误。
func (s *InstanceService) prepareInstallation(versionID string) (version.Installation, error) {
	if s == nil || s.versions == nil {
		return version.Installation{}, errors.New("版本服务尚未接入，无法解析版本安装信息")
	}
	return s.versions.PrepareInstallation(versionID)
}

// cancelInstanceDownloads 取消该实例操作组下所有未结束的下载任务。
//
// 未注入下载队列（仅测试会以 &InstanceService{root: ...} 构造）时为空操作。
func (s *InstanceService) cancelInstanceDownloads(instanceID string) {
	if s == nil || s.downloads == nil {
		return
	}
	_ = s.downloads.CancelDownloadOperation(instanceID)
}
