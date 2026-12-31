package content

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"time"
)

// 内容安装任务：状态 queued / running / success / failed / cancelled；
// 阶段 resolving / checking_dependencies / downloading / verifying /
// writing / committing / completed。任务在后台 goroutine 运行，前端轮询
// ListContentTasks 或等待完成。

const (
	TaskStatusQueued    = "queued"
	TaskStatusRunning   = "running"
	TaskStatusSuccess   = "success"
	TaskStatusFailed    = "failed"
	TaskStatusCancelled = "cancelled"

	PhaseResolving            = "resolving"
	PhaseCheckingDependencies = "checking_dependencies"
	PhaseDownloading          = "downloading"
	PhaseVerifying            = "verifying"
	PhaseWriting              = "writing"
	PhaseCommitting           = "committing"
	PhaseCompleted            = "completed"
)

func (s *Service) ensureTaskRuntimeLocked() {
	if s.tasks == nil {
		s.tasks = map[string]*ContentTask{}
	}
	if s.taskCancels == nil {
		s.taskCancels = map[string]context.CancelFunc{}
	}
	if s.taskDone == nil {
		s.taskDone = map[string]chan struct{}{}
	}
}

func (s *Service) taskSnapshotLocked(taskID string) ContentTask {
	task := s.tasks[taskID]
	if task == nil {
		return ContentTask{}
	}
	copyTask := *task
	if task.Result != nil {
		resultCopy := *task.Result
		resultCopy.Files = append([]InstalledFile{}, task.Result.Files...)
		copyTask.Result = &resultCopy
	}
	return copyTask
}

func (s *Service) updateTask(taskID string, mutate func(*ContentTask)) {
	s.tasksMu.Lock()
	task := s.tasks[taskID]
	if task == nil {
		s.tasksMu.Unlock()
		return
	}
	mutate(task)
	s.taskEventSeq++
	task.Sequence = s.taskEventSeq
	task.UpdatedAtMs = s.currentTime().UnixMilli()
	snapshot := *task
	s.tasksMu.Unlock()
	// 事件在释放任务表锁之后发射，避免事件总线阻塞任务推进或造成锁顺序反转。
	emitContentTaskChanged(snapshot)
}

// ListContentTasks 返回全部内容安装任务（按创建顺序）。
func (s *Service) ListContentTasks() []ContentTask {
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()
	result := make([]ContentTask, 0, len(s.taskOrder))
	for _, id := range s.taskOrder {
		if task := s.tasks[id]; task != nil {
			result = append(result, s.taskSnapshotLocked(id))
		}
	}
	return result
}

// GetContentTask 返回单个任务快照。
func (s *Service) GetContentTask(taskID string) (ContentTask, error) {
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()
	task := s.tasks[taskID]
	if task == nil {
		return ContentTask{}, errors.New("内容任务不存在")
	}
	return s.taskSnapshotLocked(taskID), nil
}

// StartInstallTask 创建并启动一个后台内容安装任务，立即返回任务快照。
func (s *Service) StartInstallTask(req InstallRequest) (ContentTask, error) {
	if _, err := s.resolveInstance(req.InstanceID); err != nil {
		return ContentTask{}, err
	}
	kind, ok := normalizeKind(req.Kind)
	if !ok {
		return ContentTask{}, errors.New("不支持的内容类别")
	}
	if !validModrinthID(req.ProjectID) {
		return ContentTask{}, errors.New("Modrinth 项目标识无效")
	}
	if err := s.checkInstanceMutable(req.InstanceID); err != nil {
		return ContentTask{}, err
	}
	req.Kind = kind
	now := s.currentTime().UnixMilli()
	s.tasksMu.Lock()
	if s.closing {
		s.tasksMu.Unlock()
		return ContentTask{}, errors.New("应用正在退出，无法开始新的内容任务")
	}
	s.ensureTaskRuntimeLocked()
	s.taskSeq++
	taskID := fmt.Sprintf("ctask-%d-%d", s.taskSeq, now)
	task := &ContentTask{
		TaskID:      taskID,
		InstanceID:  req.InstanceID,
		ProjectID:   req.ProjectID,
		Kind:        kind,
		VersionID:   req.VersionID,
		Phase:       PhaseResolving,
		Status:      TaskStatusQueued,
		Attempt:     1,
		CreatedAtMs: now,
		UpdatedAtMs: now,
		Request:     req,
	}
	s.taskEventSeq++
	task.Sequence = s.taskEventSeq
	s.tasks[taskID] = task
	s.taskOrder = append(s.taskOrder, taskID)
	done := make(chan struct{})
	s.taskDone[taskID] = done
	ctx, cancel := context.WithCancel(context.Background())
	s.taskCancels[taskID] = cancel
	snapshot := s.taskSnapshotLocked(taskID)
	s.taskWG.Add(1)
	s.tasksMu.Unlock()

	// 顺序保证：queued 快照与事件必须在后台 goroutine 启动之前发出。
	// 否则 worker 可能先发出 running，随后主线程发出的 queued 迟到并覆盖前端状态。
	emitContentTaskChanged(snapshot)
	go func() {
		defer s.taskWG.Done()
		s.runContentTask(ctx, taskID, req, done)
	}()
	return snapshot, nil
}

// CancelContentTask 取消一个排队中或运行中的内容任务。
func (s *Service) CancelContentTask(taskID string) (ContentTask, error) {
	s.tasksMu.Lock()
	task := s.tasks[taskID]
	if task == nil {
		s.tasksMu.Unlock()
		return ContentTask{}, errors.New("内容任务不存在")
	}
	switch task.Status {
	case TaskStatusSuccess, TaskStatusFailed, TaskStatusCancelled:
		snapshot := s.taskSnapshotLocked(taskID)
		s.tasksMu.Unlock()
		return snapshot, nil
	}
	if cancel := s.taskCancels[taskID]; cancel != nil {
		cancel()
	}
	task.Error = "正在取消任务…"
	s.taskEventSeq++
	task.Sequence = s.taskEventSeq
	task.UpdatedAtMs = s.currentTime().UnixMilli()
	snapshot := s.taskSnapshotLocked(taskID)
	payload := *task
	s.tasksMu.Unlock()
	emitContentTaskChanged(payload)
	return snapshot, nil
}

// RetryContentTask 以相同请求创建一个新的安装任务（重试）。
func (s *Service) RetryContentTask(taskID string) (ContentTask, error) {
	s.tasksMu.Lock()
	task := s.tasks[taskID]
	if task == nil {
		s.tasksMu.Unlock()
		return ContentTask{}, errors.New("内容任务不存在")
	}
	req := task.Request
	attempt := task.Attempt
	s.tasksMu.Unlock()
	_ = attempt
	return s.StartInstallTask(req)
}

func (s *Service) runContentTask(ctx context.Context, taskID string, req InstallRequest, done chan struct{}) {
	defer close(done)
	s.tasksMu.Lock()
	delete(s.taskCancels, taskID)
	cancelCtx, cancel := context.WithCancel(ctx)
	s.taskCancels[taskID] = cancel
	s.tasksMu.Unlock()
	defer func() {
		cancel()
		s.tasksMu.Lock()
		delete(s.taskCancels, taskID)
		s.tasksMu.Unlock()
	}()

	// 同一实例的安装任务串行执行；不同实例可并行。
	s.mu.Lock()
	s.ensureRuntimeStateLocked()
	gates := s.gates
	s.mu.Unlock()
	unlockGate := gates.lock(req.InstanceID)
	defer unlockGate()
	// 取得实例执行闸门后才从 queued 进入 running。
	s.updateTask(taskID, func(task *ContentTask) {
		task.Status = TaskStatusRunning
		task.Phase = PhaseResolving
	})

	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		s.finishTask(taskID, TaskStatusFailed, err)
		return
	}
	if err := s.checkInstanceMutable(req.InstanceID); err != nil {
		s.finishTask(taskID, TaskStatusFailed, err)
		return
	}
	result, err := s.executeInstallTask(cancelCtx, taskID, paths, req)
	if err != nil {
		if cancelCtx.Err() != nil || errors.Is(err, context.Canceled) {
			s.finishTask(taskID, TaskStatusCancelled, errors.New("任务已取消"))
			return
		}
		s.finishTask(taskID, TaskStatusFailed, err)
		return
	}
	s.updateTask(taskID, func(task *ContentTask) {
		task.Status = TaskStatusSuccess
		task.Phase = PhaseCompleted
		task.Error = ""
		task.Current = task.Total
		copyResult := result
		task.Result = &copyResult
	})
}

func (s *Service) finishTask(taskID, status string, cause error) {
	s.updateTask(taskID, func(task *ContentTask) {
		task.Status = status
		if cause != nil {
			task.Error = cause.Error()
		}
	})
}

// executeInstallTask 执行解析、下载、写盘与提交。
func (s *Service) executeInstallTask(ctx context.Context, taskID string, paths instancePaths, req InstallRequest) (InstallResult, error) {
	kind := req.Kind
	report := func(phase string, current, total int) {
		s.updateTask(taskID, func(task *ContentTask) {
			task.Phase = phase
			task.Current = current
			task.Total = total
		})
	}
	report(PhaseResolving, 0, 0)
	indexBefore, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return InstallResult{}, err
	}
	plan, planned, indexAfter, err := s.buildDependencyPlan(ctx, paths, kind, req)
	if err != nil {
		return InstallResult{}, err
	}
	// 解析成功后记录项目标题，供任务面板显示可读名称而不是 Modrinth 项目 ID。
	if plan.RootTitle != "" {
		s.updateTask(taskID, func(task *ContentTask) {
			task.ProjectTitle = plan.RootTitle
		})
	}
	total := len(planned)
	report(PhaseCheckingDependencies, 0, total)
	if err := ctx.Err(); err != nil {
		return InstallResult{}, err
	}
	if total == 0 {
		message := "该版本已安装，无需重复下载"
		if len(plan.Keep) == 0 {
			message = "没有需要安装的文件"
		}
		return InstallResult{Files: []InstalledFile{}, Message: message}, nil
	}
	if err := s.checkInstanceMutable(req.InstanceID); err != nil {
		return InstallResult{}, err
	}

	// 下载阶段：只写目标目录内的隐藏临时文件，不持有实例写锁。
	txnID := s.transactionID()
	for index := range planned {
		if err := ctx.Err(); err != nil {
			cleanupPlannedTemps(planned)
			return InstallResult{}, err
		}
		planItem := &planned[positionSafe(index, len(planned))]
		report(PhaseDownloading, index, total)
		dir := filepath.Dir(planItem.target)
		if err := ensureContentDirectory(dir); err != nil {
			cleanupPlannedTemps(planned)
			return InstallResult{}, err
		}
		tempAbs := filepath.Join(dir, fmt.Sprintf(".nv-download-%s-%d", txnID, index))
		planItem.tempAbs = tempAbs
		planItem.tempRel = filepath.ToSlash(filepath.Join(filepath.Base(dir), filepath.Base(tempAbs)))
		_, written, digest, downloadErr := s.downloadToVerified(ctx, planItem.file, tempAbs)
		if downloadErr != nil {
			cleanupPlannedTemps(planned)
			return InstallResult{}, fmt.Errorf("下载 %s 失败：%w", planItem.fileName, downloadErr)
		}
		planItem.size = written
		planItem.sha512 = digest
	}
	// 用实际上传后的哈希更新索引记录（下载元数据与内容一致时不变）。
	report(PhaseVerifying, total, total)
	if err := ctx.Err(); err != nil {
		cleanupPlannedTemps(planned)
		return InstallResult{}, err
	}

	// 写入阶段：获取实例写锁后再次检查运行状态与索引快照。
	s.mu.Lock()
	s.ensureRuntimeStateLocked()
	writeLocks := s.writeLocks
	s.mu.Unlock()
	unlock := writeLocks.lock(req.InstanceID)
	defer unlock()
	if err := s.checkInstanceMutable(req.InstanceID); err != nil {
		cleanupPlannedTemps(planned)
		return InstallResult{}, err
	}
	report(PhaseWriting, 0, total)
	files, err := s.installFiles(ctx, paths, kind, planned, indexBefore, indexAfter, func(current, all int) {
		report(PhaseCommitting, current, all)
	})
	if err != nil {
		cleanupPlannedTemps(planned)
		return InstallResult{}, err
	}
	return InstallResult{Files: files, Message: fmt.Sprintf("安装完成，共 %d 个文件", len(files))}, nil
}

// positionSafe 保留索引语义的辅助函数（防止未来切片重排后越界）。
func positionSafe(index, length int) int {
	if index < 0 {
		return 0
	}
	if index >= length {
		return length - 1
	}
	return index
}

// InstallProject 同步安装一个 Modrinth 项目及其全部 required 依赖。
//
// 内部走内容任务系统，保留同步签名供既有调用方与测试使用。
func (s *Service) InstallProject(req InstallRequest) (InstallResult, error) {
	task, err := s.StartInstallTask(req)
	if err != nil {
		return InstallResult{}, err
	}
	s.tasksMu.Lock()
	done := s.taskDone[task.TaskID]
	s.tasksMu.Unlock()
	if done == nil {
		return InstallResult{}, errors.New("内容任务未启动")
	}
	timer := time.NewTimer(30 * time.Minute)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
		_, _ = s.CancelContentTask(task.TaskID)
		return InstallResult{}, errors.New("内容安装超时")
	}
	s.tasksMu.Lock()
	defer s.tasksMu.Unlock()
	final := s.tasks[task.TaskID]
	if final == nil {
		return InstallResult{}, errors.New("内容任务状态丢失")
	}
	switch final.Status {
	case TaskStatusSuccess:
		if final.Result != nil {
			return *final.Result, nil
		}
		return InstallResult{}, nil
	case TaskStatusCancelled:
		return InstallResult{}, errors.New("安装已取消")
	default:
		if final.Error != "" {
			return InstallResult{}, errors.New(final.Error)
		}
		return InstallResult{}, errors.New("安装失败")
	}
}

// sortedTaskIDs 用于测试/调试时稳定排序。
func sortedTaskIDs(tasks []ContentTask) []string {
	ids := make([]string, 0, len(tasks))
	for _, task := range tasks {
		ids = append(ids, task.TaskID)
	}
	sort.Strings(ids)
	return ids
}
