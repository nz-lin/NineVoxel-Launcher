package content

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// NewWailsService 创建实例内容与 Modrinth 目录服务，供应用装配时注册。
//
// 返回的 *Service 同时暴露 GetInstanceContent、SearchProjects、InstallProject、
// SetContentEnabled、RemoveContent 与 MoveContent；Wails 绑定生成器据此生成
// 前端可调用接口。Service 的数据根在首次调用时解析，装配阶段不做磁盘访问。
func NewWailsService() application.Service {
	service := &Service{}
	defaultContentService = service
	return application.NewService(service)
}

var defaultContentService *Service

// ShutdownDefaultContentService 取消所有内容任务并等待后台协程退出。
func ShutdownDefaultContentService() {
	service := defaultContentService
	if service == nil {
		return
	}
	service.tasksMu.Lock()
	service.closing = true
	cancels := make([]context.CancelFunc, 0, len(service.taskCancels))
	for _, cancel := range service.taskCancels {
		cancels = append(cancels, cancel)
	}
	service.tasksMu.Unlock()
	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	service.taskWG.Wait()
}
