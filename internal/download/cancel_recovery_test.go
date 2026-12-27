package download

import (
	"context"
	"testing"
	"time"
)

// 本文件覆盖 Forge 取消后 queued 任务的清理：
//   - 取消安装操作组时，queued/尚未开始的子任务与父计划进入 cancelled；
//   - 重启恢复把失去调度上下文的 queued 任务收敛为 cancelled；
//   - 重启后下载计数归零；
//   - 重试创建全新的计划任务，不复用取消过的任务。

// activeTransferStates 是顶部「下载中」计数会统计的所有未结束状态。
var activeTransferStates = []string{
	string(StateQueued), string(StateResolving), string(StateDownloading),
	string(StatePaused), string(StateVerifying), string(StateCommitting),
}

// TestRecoverCancelsQueuedAndRequeuedTasks 验证启动恢复不会把任务留在 queued。
func TestRecoverCancelsQueuedAndRequeuedTasks(t *testing.T) {
	ctx := context.Background()
	dataRoot := t.TempDir()
	store := newMemoryTaskStore()
	nowMs := int64(1700000000000)

	tasks := []Task{
		{ID: "plan-q", TaskType: TaskTypePlan, State: StateQueued, ExpectedSize: 4, OperationID: "inst-a"},
		{ID: "child-q", ParentTaskID: "plan-q", TaskType: TaskTypeLibrary, State: StateQueued, OperationID: "inst-a"},
		{ID: "child-stale", ParentTaskID: "plan-q", TaskType: TaskTypeClientJar, State: StateDownloading, OperationID: "inst-a"},
		// paused 但没有任何暂存：DecideRecovery 会 requeue，启动恢复必须改为取消。
		{ID: "child-paused", ParentTaskID: "plan-q", TaskType: TaskTypeLibrary, State: StatePaused, OperationID: "inst-a"},
	}
	for _, task := range tasks {
		if err := store.Save(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	result, recoverErr := Recover(ctx, RecoveryOptions{
		DataRoot: dataRoot,
		Store:    store,
		Now:      func() int64 { return nowMs },
	})
	if recoverErr != nil {
		t.Fatalf("恢复失败：%s", recoverErr.Code)
	}
	if result.Recovered != len(tasks) {
		t.Fatalf("收敛任务数 = %d，期望 %d（%+v）", result.Recovered, len(tasks), result.Decisions)
	}
	loaded, err := store.LoadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range loaded {
		if task.State != StateCancelled {
			t.Fatalf("任务 %s 状态 = %s，期望 cancelled", task.ID, task.State)
		}
		if task.CompletedAtMs != nowMs {
			t.Fatalf("任务 %s CompletedAtMs = %d，期望 %d", task.ID, task.CompletedAtMs, nowMs)
		}
	}

	// 重启一个队列实例，确认列表里不再有活跃任务。
	queue := NewQueue(QueueOptions{Store: store})
	if startErr := queue.Start(ctx); startErr != nil {
		t.Fatalf("队列启动失败：%s", startErr.Code)
	}
	defer queue.Close()
	if active := queue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100}); active.Total != 0 {
		t.Fatalf("重启后仍有 %d 个活跃任务：%+v", active.Total, active.Tasks)
	}
}

// TestStartCancelsPersistedQueuedTasks 验证即使没有经过 Recover，队列启动加载
// 历史 queued 任务时也会把它们收敛为 cancelled 并落库。
func TestStartCancelsPersistedQueuedTasks(t *testing.T) {
	ctx := context.Background()
	store := newMemoryTaskStore()
	if err := store.Save(ctx, Task{ID: "old-plan", TaskType: TaskTypePlan, State: StateQueued}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, Task{ID: "old-child", ParentTaskID: "old-plan", TaskType: TaskTypeLibrary, State: StateQueued}); err != nil {
		t.Fatal(err)
	}
	queue := NewQueue(QueueOptions{Store: store})
	if startErr := queue.Start(ctx); startErr != nil {
		t.Fatalf("队列启动失败：%s", startErr.Code)
	}
	defer queue.Close()
	loaded, err := store.LoadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, task := range loaded {
		if task.State != StateCancelled {
			t.Fatalf("启动后任务 %s = %s，期望 cancelled", task.ID, task.State)
		}
	}
	if active := queue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100}); active.Total != 0 {
		t.Fatalf("启动后活跃任务数 = %d，期望 0", active.Total)
	}
}

// TestStartRepairsCompletedPlanWithQueuedChild 复现旧版本留下的真实不一致：
// 父计划已 completed，而同一计划仍有 queued 子任务。启动收敛子任务时还必须
// 把父任务改为 cancelled，更新要同步落库，避免界面继续显示「已完成」。
func TestStartRepairsCompletedPlanWithQueuedChild(t *testing.T) {
	ctx := context.Background()
	store := newMemoryTaskStore()
	tasks := []Task{
		{ID: "old-plan", TaskType: TaskTypePlan, State: StateCompleted, ExpectedSize: 2, DownloadedSize: 2},
		{ID: "old-child-done", ParentTaskID: "old-plan", TaskType: TaskTypeLibrary, State: StateCompleted},
		{ID: "old-child-queued", ParentTaskID: "old-plan", TaskType: TaskTypeLibrary, State: StateQueued},
	}
	for _, task := range tasks {
		if err := store.Save(ctx, task); err != nil {
			t.Fatal(err)
		}
	}
	queue := NewQueue(QueueOptions{Store: store})
	if err := queue.Start(ctx); err != nil {
		t.Fatalf("队列启动失败：%s", err.Code)
	}
	defer queue.Close()

	loaded, err := store.LoadAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]Task, len(loaded))
	for _, task := range loaded {
		byID[task.ID] = task
	}
	if byID["old-plan"].State != StateCancelled {
		t.Fatalf("父计划应随 queued 子任务降为 cancelled，实际 %s", byID["old-plan"].State)
	}
	if byID["old-child-queued"].State != StateCancelled {
		t.Fatalf("历史 queued 子任务应为 cancelled，实际 %s", byID["old-child-queued"].State)
	}
	if active := queue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100}); active.Total != 0 {
		t.Fatalf("启动后不应残留活跃任务：%+v", active.Tasks)
	}
}

// TestLateChildCancellationRepairsCompletedParent 覆盖运行中修复：父任务曾经
// completed，随后清理取消尚未结束的子任务时，父任务必须同步降级。
func TestLateChildCancellationRepairsCompletedParent(t *testing.T) {
	queue := newTestQueue(t, QueueOptions{})
	queue.mu.Lock()
	queue.tasks["parent"] = &Task{ID: "parent", TaskType: TaskTypePlan, State: StateCompleted, ExpectedSize: 2, DownloadedSize: 2}
	queue.tasks["completed"] = &Task{ID: "completed", ParentTaskID: "parent", TaskType: TaskTypeLibrary, State: StateCompleted}
	queue.tasks["queued"] = &Task{ID: "queued", ParentTaskID: "parent", TaskType: TaskTypeLibrary, State: StateQueued}
	queue.mu.Unlock()

	if _, err := queue.Cancel("queued"); err != nil {
		t.Fatalf("取消失败：%s", err.Code)
	}
	parent, _ := queue.snapshotOf("parent")
	if parent.State != StateCancelled {
		t.Fatalf("迟到的子任务取消应把 completed 父任务修正为 cancelled，实际 %s", parent.State)
	}
	if active := queue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100}); active.Total != 0 {
		t.Fatalf("清理后有余留活跃任务：%+v", active.Tasks)
	}
}

// TestCancelOperationClearsQueuedAndRetryAfterRestart 复现真实验收场景：
// 安装计划一部分在下载、一部分还在 queued；取消后所有任务进入 cancelled，
// 重启后计数归零，重试创建全新的计划并完成。
func TestCancelOperationClearsQueuedAndRetryAfterRestart(t *testing.T) {
	ctx := context.Background()
	store := newMemoryTaskStore()
	blockingTransfer := func(transferCtx context.Context, _ Task) TransferResult {
		<-transferCtx.Done()
		return TransferResult{Err: transferCtx.Err()}
	}
	firstQueue := NewQueue(QueueOptions{
		GlobalConcurrency:  1,
		PerHostConcurrency: 1,
		Store:              store,
		Transfer:           blockingTransfer,
		Commit:             instantCommit,
		BackoffBase:        time.Millisecond,
		BackoffMax:         5 * time.Millisecond,
	})
	if startErr := firstQueue.Start(ctx); startErr != nil {
		t.Fatalf("队列启动失败：%s", startErr.Code)
	}

	plan := TransferPlan{
		VersionID:   "1.20.1-forge-47.4.32",
		OperationID: "inst-forge-cancel",
		PlanHash:    "forge-plan",
		Items: []PlanItem{
			{TaskType: TaskTypeLibrary, SourceURI: "https://example.com/a.jar", TargetRelPath: "libraries/a.jar", ExpectedSize: 10},
			{TaskType: TaskTypeLibrary, SourceURI: "https://example.com/b.jar", TargetRelPath: "libraries/b.jar", ExpectedSize: 10},
		},
	}
	accepted, enqueueErr := firstQueue.EnqueueTransferPlan(ctx, StartDownloadPlanRequest{
		VersionID: plan.VersionID, OperationID: "inst-forge-cancel",
	}, plan)
	if enqueueErr != nil {
		t.Fatalf("入队失败：%s", enqueueErr.Code)
	}
	waitUntil(t, 2*time.Second, "one downloading and one queued", func() bool {
		var downloading, queued int
		for _, task := range childTasks(snapshotTasks(firstQueue)) {
			switch task.State {
			case StateDownloading:
				downloading++
			case StateQueued:
				queued++
			}
		}
		return downloading == 1 && queued == 1
	})

	cancelledPlans := firstQueue.CancelOperation("inst-forge-cancel")
	if cancelledPlans != 1 {
		t.Fatalf("取消的计划数 = %d，期望 1", cancelledPlans)
	}
	for _, task := range snapshotTasks(firstQueue) {
		if task.State != StateCancelled {
			t.Fatalf("任务 %s（%s）状态 = %s，期望 cancelled", task.ID, task.TaskType, task.State)
		}
	}
	report := firstQueue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100})
	if report.Total != 0 {
		t.Fatalf("取消后仍有 %d 个活跃任务：%+v", report.Total, report.Tasks)
	}
	if closeErr := firstQueue.Close(); closeErr != nil {
		t.Fatalf("关闭第一个队列失败：%v", closeErr)
	}

	// 重启：新队列加载同一持久化存储，计数应为 0。
	secondQueue := NewQueue(QueueOptions{
		Store: store,
		Transfer: func(_ context.Context, task Task) TransferResult {
			return TransferResult{Downloaded: task.ExpectedSize, TotalSize: task.ExpectedSize}
		},
		Commit: instantCommit,
	})
	if startErr := secondQueue.Start(ctx); startErr != nil {
		t.Fatalf("第二个队列启动失败：%s", startErr.Code)
	}
	defer secondQueue.Close()
	afterRestart := secondQueue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100})
	if afterRestart.Total != 0 {
		t.Fatalf("重启后仍有 %d 个活跃任务：%+v", afterRestart.Total, afterRestart.Tasks)
	}
	oldParents := secondQueue.List(DownloadTaskFilter{ParentsOnly: true, States: []string{string(StateCancelled)}, Limit: 100})
	if oldParents.Total != 1 || oldParents.Tasks[0].ID != accepted.TaskID {
		t.Fatalf("旧计划应保留为 cancelled：%+v", oldParents)
	}

	// 重试：必须创建新的计划任务（新 ID），并且能够完成。
	retryAccepted, retryErr := secondQueue.EnqueueTransferPlan(ctx, StartDownloadPlanRequest{
		VersionID: plan.VersionID, OperationID: "inst-forge-cancel",
	}, plan)
	if retryErr != nil {
		t.Fatalf("重试入队失败：%s", retryErr.Code)
	}
	if retryAccepted.Duplicate || retryAccepted.TaskID == accepted.TaskID {
		t.Fatalf("重试复用了已取消的计划：old=%s new=%s duplicate=%t", accepted.TaskID, retryAccepted.TaskID, retryAccepted.Duplicate)
	}
	waitUntil(t, 2*time.Second, "retry completed", func() bool {
		view, getErr := secondQueue.Get(retryAccepted.TaskID)
		return getErr == nil && view.State == string(StateCompleted)
	})
	if active := secondQueue.List(DownloadTaskFilter{States: activeTransferStates, Limit: 100}); active.Total != 0 {
		t.Fatalf("重试完成后活跃任务数 = %d，期望 0", active.Total)
	}
}

// TestCancelOperationSweepsChildrenWhenPlanBlockedByCommit 验证计划因某个子任务
// 正在提交而无法整体取消时，其余 queued 子任务仍被取消，父计划落到 cancelled。
func TestCancelOperationSweepsChildrenWhenPlanBlockedByCommit(t *testing.T) {
	queue := newTestQueue(t, QueueOptions{})
	queue.mu.Lock()
	queue.tasks["parent"] = &Task{ID: "parent", TaskType: TaskTypePlan, State: StateQueued, OperationID: "op"}
	queue.tasks["committing"] = &Task{ID: "committing", ParentTaskID: "parent", TaskType: TaskTypeLibrary, State: StateCommitting, OperationID: "op"}
	queue.tasks["queued"] = &Task{ID: "queued", ParentTaskID: "parent", TaskType: TaskTypeLibrary, State: StateQueued, OperationID: "op"}
	queue.mu.Unlock()

	if count := queue.CancelOperation("op"); count != 1 {
		t.Fatalf("取消的计划数 = %d，期望 1", count)
	}
	for _, id := range []string{"parent", "queued"} {
		task, _ := queue.snapshotOf(id)
		if task.State != StateCancelled {
			t.Fatalf("任务 %s 状态 = %s，期望 cancelled", id, task.State)
		}
	}
	committing, _ := queue.snapshotOf("committing")
	if committing.State != StateCommitting {
		t.Fatalf("提交中的任务不应被改写：%s", committing.State)
	}
	// 另一个操作组不受影响。
	queue.mu.Lock()
	queue.tasks["other"] = &Task{ID: "other", TaskType: TaskTypePlan, State: StateQueued, OperationID: "other-op"}
	queue.mu.Unlock()
	if count := queue.CancelOperation("op"); count != 0 {
		t.Fatalf("重复取消应为 0，实际 %d", count)
	}
	other, _ := queue.snapshotOf("other")
	if other.State != StateQueued {
		t.Fatalf("其他操作组被误取消：%s", other.State)
	}
}
