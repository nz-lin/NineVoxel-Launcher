package instance

import (
	"context"

	"example.com/ninevoxel/launcher/internal/download"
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

// Deps 是实例模块的外部依赖声明。
//
// 由组合根 internal/app 构造并经 New 注入；模块内不再保留包级 setter。
type Deps struct {
	// Downloads 是下载队列；安装/修复路径必需，nil 时这些路径返回明确错误。
	Downloads Downloads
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
