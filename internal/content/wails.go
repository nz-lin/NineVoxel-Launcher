package content

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Deps 是内容模块的外部依赖声明。
//
// 由组合根 internal/app 构造唯一一份并经 New / NewWailsService 注入；
// 模块内不再保留可变的包级注入点。
type Deps struct {
	// InstanceActivity 查询实例是否处于启动生命周期；nil 表示视为始终空闲（仅测试/离线场景）。
	InstanceActivity InstanceActivity
}

// New 按显式依赖构造内容服务实例。
//
// 数据根仍在首次调用时解析，构造阶段不做磁盘访问；运行期状态表在构造时一次性建立。
func New(deps Deps) *Service {
	service := &Service{activity: deps.InstanceActivity}
	service.ensureRuntimeStateLocked()
	return service
}

// ServiceShutdown 取消所有内容任务并等待后台协程退出。
//
// 方法名属于 Wails 预留的服务接口名（ServiceName / ServiceStartup / ServiceShutdown / ServeHTTP），
// 不会被生成到前端绑定，仅由组合根的退出钩子调用。
func (s *Service) ServiceShutdown() {
	if s == nil {
		return
	}
	s.tasksMu.Lock()
	s.closing = true
	cancels := make([]context.CancelFunc, 0, len(s.taskCancels))
	for _, cancel := range s.taskCancels {
		cancels = append(cancels, cancel)
	}
	s.tasksMu.Unlock()
	for _, cancel := range cancels {
		if cancel != nil {
			cancel()
		}
	}
	s.taskWG.Wait()
}

// NewWailsService 创建实例内容与 Modrinth 目录服务，供应用装配时注册。
//
// 返回的 *Service 同时暴露 GetInstanceContent、SearchProjects、InstallProject、
// SetContentEnabled、RemoveContent 与 MoveContent；Wails 绑定生成器据此生成
// 前端可调用接口。Service 的数据根在首次调用时解析，装配阶段不做磁盘访问。
func NewWailsService(deps Deps) application.Service {
	return application.NewService(New(deps))
}
