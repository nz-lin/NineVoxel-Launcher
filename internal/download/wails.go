// 本文件是下载模块的装配入口与 Wails v3 服务壳：把队列能力暴露成可绑定方法。
//
// 依赖显式化（W2-2）：
//   - 外部依赖由 Deps 声明、经 New 注入，不再有包级 setter（原 SetPlanSource 已删除）；
//   - 队列、事件发射器与日志器收拢到 Module 实例字段（原包级 sync.Once 单例已删除）；
//   - DownloadService 只是 Module 的 Wails 绑定壳：绑定方法与签名保持不变。
//     同一进程只由组合根构造一个 Module——多队列会让并发上限翻倍，违反 D-31。
package download

import (
	"context"
	"sync"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/events"
	"example.com/ninevoxel/launcher/internal/logging"
	"example.com/ninevoxel/launcher/internal/source"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Deps 是下载模块的外部依赖声明。
//
// 由组合根 internal/app 构造唯一一份并经 New 注入；模块内不再保留包级 setter。
type Deps struct {
	// PlanSource 按版本 ID 解析下载计划（由 version 模块提供，避免 download 依赖 version）。
	PlanSource PlanSource
	// Selector 是共享来源选择器（与 version 模块共用同一实例）；nil 时使用固定仅官方选择器。
	Selector *source.Selector
}

// Module 是下载模块实例：持有队列生命周期、事件发射器与日志器。
type Module struct {
	// planSource 是 New 注入的计划来源；为空时「按版本创建下载」返回计划未接入错误。
	planSource PlanSource

	// selector 是 New 注入的来源选择器（原 source.DefaultSelector 已移除）。
	selector *source.Selector

	// logger 带固定组件标签 download：日志检索面板按组件过滤，名字漂移会让过滤失效。
	logger *logging.Logger

	queueOnce sync.Once
	queue     *Queue
	queueErr  *Error

	emitterOnce sync.Once
	emitter     *events.Emitter
}

// New 按显式依赖构造下载模块实例。
//
// 构造阶段不访问磁盘、不启动队列：队列在第一次使用（或启动钩子恢复）时惰性建立，
// 数据根不可用等失败按既有语义通过返回值错误暴露。
func New(deps Deps) *Module {
	selector := deps.Selector
	if selector == nil {
		selector = source.NewSelector(source.SelectorOptions{
			ModeProvider: func() source.Mode { return source.ModeOfficial },
		})
	}
	return &Module{
		planSource: deps.PlanSource,
		selector:   selector,
		logger:     logging.Default.WithComponent("download"),
	}
}

// WailsService 返回绑定到前端的下载服务壳。
func (m *Module) WailsService() application.Service {
	return application.NewService(&DownloadService{m: m})
}

// Shutdown 取消全部下载任务并等待队列工作协程退出。
// 由组合根的退出钩子调用；未初始化队列时为空操作。
func (m *Module) Shutdown() {
	if m == nil {
		return
	}
	if queue := m.queue; queue != nil {
		_ = queue.Close()
	}
}

// log 返回带组件标签的日志器。
func (m *Module) log() *logging.Logger {
	if m != nil && m.logger != nil {
		return m.logger
	}
	return moduleLog()
}

// moduleLog 返回下载模块的组件日志器。
//
// 不依赖 Module 实例：启动期恢复钩子（先于任何模块调用运行）与模块实例共用同一组件标签。
func moduleLog() *logging.Logger {
	return logging.Default.WithComponent("download")
}

// taskEmitter 返回事件发射器，并惰性绑定当前 Wails 应用。
func (m *Module) taskEmitter() *events.Emitter {
	m.emitterOnce.Do(func() {
		m.emitter = events.NewEmitter()
		if app := application.Get(); app != nil {
			m.emitter.BindApp(app)
		}
	})
	return m.emitter
}

// emitTaskChanged 发射任务状态变化事件。
//
// 调用时机由队列保证：状态与任务表都写完才发事件，
// 因此前端收到事件后立刻查询快照，读到的一定是新状态。
func (m *Module) emitTaskChanged(task Task, progress float64) {
	if task.ParentTaskID != "" {
		return
	}
	emitter := m.taskEmitter()
	if emitter == nil {
		return
	}
	payload := events.DownloadTaskChangedPayload{
		TaskID:    task.ID,
		State:     string(task.State),
		Progress:  progress,
		ErrorCode: task.ErrorCode,
	}
	if _, emitErr := events.Emit(emitter, events.EventDownloadTaskChanged, payload); emitErr != nil {
		// 应用尚未就绪时发射失败属正常路径（例如命令行模式），不视为错误。
		m.log().Warn("下载任务事件发射失败", logging.Fields{
			Event:         events.EventDownloadTaskChanged,
			ErrorCode:     "EVENT_EMIT",
			Attributes:    map[string]string{"taskId": task.ID},
			CorrelationID: "",
		})
	}
}

// sharedDownloadQueue 返回队列，必要时启动它（每个 Module 生命周期只建立一次）。
func (m *Module) sharedDownloadQueue() (*Queue, *Error) {
	m.queueOnce.Do(func() {
		root, rootErr := artifact.DataRoot()
		if rootErr != nil {
			m.queueErr = newSystemError(ErrorCodeCommit, messageCommitFailed, false)
			return
		}
		transport := NewHTTPTransport(HTTPTransportOptions{
			Sink:     NewStagingSink(root),
			Logger:   m.log(),
			Selector: m.selector,
		})
		committer := NewCommitter(CommitOptions{DataRoot: root})
		queue := NewQueue(QueueOptions{
			MaxRetries: defaultMaxRetries,
			PlanSource: m.planSource,
			Transfer: func(ctx context.Context, task Task) TransferResult {
				target, pathErr := artifact.ResolveInsideRoot(root, task.TargetRelPath)
				if pathErr == nil {
					if _, verifyErr := VerifyFile(target, VerifyExpectation{ExpectedSize: task.ExpectedSize, ExpectedSHA1: task.ExpectedSHA1, ExpectedSHA256: task.ExpectedSHA256}); verifyErr == nil {
						return TransferResult{Downloaded: max(0, task.ExpectedSize-task.DownloadedSize), TotalSize: task.ExpectedSize}
					}
				}
				return transport.Transfer(ctx, task)
			},
			Commit: committer.Commit,
			Sink:   m.emitTaskChanged,
			Logf: func(format string, args ...any) {
				m.log().Info("下载队列事件", logging.Fields{
					Event:      "download.queue",
					Attributes: map[string]string{"detail": format},
				})
			},
		})
		if startErr := queue.Start(context.Background()); startErr != nil {
			m.queueErr = startErr
			return
		}
		m.queue = queue
	})
	if m.queueErr != nil {
		return nil, m.queueErr
	}
	return m.queue, nil
}

// queueOrError 取队列，失败时返回统一错误。
func (m *Module) queueOrError() (*Queue, error) {
	queue, queueErr := m.sharedDownloadQueue()
	if queueErr != nil {
		return nil, queueErr
	}
	if queue == nil {
		return nil, newSystemError(ErrorCodeDatabaseOpen, messageDatabaseUnavailable, false)
	}
	return queue, nil
}

// DownloadService 是下载队列的 Wails 服务壳。
//
// 只做转发，所有状态在 Module 实例里；导出方法集合即前端绑定面，
// 与改造前保持逐字一致。
type DownloadService struct {
	m *Module
}

// StartDownloadPlan 按安装计划创建下载任务。
//
// 返回的 TaskAccepted 中 duplicate=true 表示命中去重规则（同一目标路径与
// 哈希的任务已在运行），此时 taskId 指向已存在的父任务。
func (s *DownloadService) StartDownloadPlan(req StartDownloadPlanRequest) (TaskAccepted, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return TaskAccepted{}, queueErr
	}
	accepted, planErr := queue.EnqueuePlan(context.Background(), req)
	if planErr != nil {
		s.m.log().Warn("下载任务创建失败", logging.Fields{
			Event:     "download.plan.rejected",
			ErrorCode: planErr.Code,
			Attributes: map[string]string{
				"versionId": req.VersionID,
			},
		})
		return TaskAccepted{}, planErr
	}
	s.m.log().Info("下载任务已创建", logging.Fields{
		Event: "download.plan.accepted",
		Attributes: map[string]string{
			"versionId": req.VersionID,
			"taskId":    accepted.TaskID,
			"duplicate": boolText(accepted.Duplicate),
		},
	})
	return accepted, nil
}

// PauseDownloadTask 暂停任务（保留已下载字节）。
func (s *DownloadService) PauseDownloadTask(req TaskIDRequest) (DownloadTaskView, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return DownloadTaskView{}, queueErr
	}
	view, pauseErr := queue.Pause(req.TaskID)
	if pauseErr != nil {
		s.m.logTaskActionFailure("download.pause.rejected", req.TaskID, pauseErr)
		return DownloadTaskView{}, pauseErr
	}
	return view, nil
}

// ResumeDownloadTask 恢复被暂停的任务。
func (s *DownloadService) ResumeDownloadTask(req TaskIDRequest) (DownloadTaskView, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return DownloadTaskView{}, queueErr
	}
	view, resumeErr := queue.Resume(req.TaskID)
	if resumeErr != nil {
		s.m.logTaskActionFailure("download.resume.rejected", req.TaskID, resumeErr)
		return DownloadTaskView{}, resumeErr
	}
	return view, nil
}

// CancelDownloadTask 取消任务（终态，不可恢复）。
func (s *DownloadService) CancelDownloadTask(req TaskIDRequest) (DownloadTaskView, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return DownloadTaskView{}, queueErr
	}
	view, cancelErr := queue.Cancel(req.TaskID)
	if cancelErr != nil {
		s.m.logTaskActionFailure("download.cancel.rejected", req.TaskID, cancelErr)
		return DownloadTaskView{}, cancelErr
	}
	return view, nil
}

// ClearCompletedDownloadTasks 删除全部已完成任务及其持久化记录。
func (s *DownloadService) ClearCompletedDownloadTasks() (ClearDownloadResult, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return ClearDownloadResult{}, queueErr
	}
	return ClearDownloadResult{Removed: queue.ClearCompleted(context.Background())}, nil
}

// GetDownloadTask 查询单个任务。
func (s *DownloadService) GetDownloadTask(req TaskIDRequest) (DownloadTaskView, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return DownloadTaskView{}, queueErr
	}
	view, getErr := queue.Get(req.TaskID)
	if getErr != nil {
		return DownloadTaskView{}, getErr
	}
	return view, nil
}

// ListDownloadTasks 查询任务列表（limit 上限 100）。
func (s *DownloadService) ListDownloadTasks(filter DownloadTaskFilter) (DownloadTaskList, error) {
	queue, queueErr := s.m.queueOrError()
	if queueErr != nil {
		return DownloadTaskList{}, queueErr
	}
	return queue.List(filter), nil
}

// logTaskActionFailure 记录一次被拒绝的任务操作。
//
// 只记任务 ID 与错误码：任务 ID 不可反推路径，错误码可聚合统计；
// 路径与下载地址一律不进日志（D-17 的脱敏口径同样适用于下载模块）。
func (m *Module) logTaskActionFailure(event string, taskID string, cause *Error) {
	m.log().Warn("下载任务操作被拒绝", logging.Fields{
		Event:     event,
		ErrorCode: cause.Code,
		Attributes: map[string]string{
			"taskId": taskID,
		},
	})
}

// boolText 把布尔值转成日志用文本。
func boolText(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

// StartTransferPlan 提交一份完全由后端准备好的下载计划（供实例安装/修复流程使用）。
func (m *Module) StartTransferPlan(ctx context.Context, plan TransferPlan) (TaskAccepted, error) {
	q, err := m.queueOrError()
	if err != nil {
		return TaskAccepted{}, err
	}
	accepted, appErr := q.EnqueueTransferPlan(ctx, StartDownloadPlanRequest{VersionID: plan.VersionID, PlanHash: plan.PlanHash, OperationID: plan.OperationID}, plan)
	if appErr != nil {
		return TaskAccepted{}, appErr
	}
	return accepted, nil
}

// GetTransferTask 查询单个任务（供实例安装/修复流程轮询进度使用）。
func (m *Module) GetTransferTask(id string) (DownloadTaskView, error) {
	q, err := m.queueOrError()
	if err != nil {
		return DownloadTaskView{}, err
	}
	view, appErr := q.Get(id)
	if appErr != nil {
		return DownloadTaskView{}, appErr
	}
	return view, nil
}

// CancelDownloadOperation 取消某个操作组下所有未结束的计划任务。
//
// 供实例删除等内部流程使用；operationID 由创建任务时写入。
func (m *Module) CancelDownloadOperation(operationID string) error {
	queue, err := m.queueOrError()
	if err != nil {
		return err
	}
	queue.CancelOperation(operationID)
	return nil
}
