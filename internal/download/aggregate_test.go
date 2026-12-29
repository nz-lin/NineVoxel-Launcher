package download

import (
	"context"
	"testing"
	"time"
)

// TestPlanViewAggregatesChildBytesAndSpeed 验证父任务视图用子任务字节数聚合。
func TestPlanViewAggregatesChildBytesAndSpeed(t *testing.T) {
	queue := newTestQueue(t, QueueOptions{
		PlanSource: fakePlanSource(
			PlanItem{TaskType: TaskTypeClientJar, SourceURI: "https://a.example/a.jar", TargetRelPath: "versions/a.jar", ExpectedSize: 100},
			PlanItem{TaskType: TaskTypeLibrary, SourceURI: "https://b.example/b.jar", TargetRelPath: "libraries/b.jar", ExpectedSize: 200},
		),
		Transfer: func(_ context.Context, task Task) TransferResult {
			return TransferResult{Downloaded: task.ExpectedSize, TotalSize: task.ExpectedSize}
		},
		Commit: instantCommit,
	})
	accepted, enqueueErr := queue.EnqueueTransferPlan(
		context.Background(),
		StartDownloadPlanRequest{VersionID: "1.20.1", OperationID: "op-1"},
		TransferPlan{VersionID: "1.20.1", PlanHash: "plan-hash-1", OperationID: "op-1", Items: []PlanItem{
			{TaskType: TaskTypeClientJar, SourceURI: "https://a.example/a.jar", TargetRelPath: "versions/a.jar", ExpectedSize: 100},
			{TaskType: TaskTypeLibrary, SourceURI: "https://b.example/b.jar", TargetRelPath: "libraries/b.jar", ExpectedSize: 200},
		}},
	)
	if enqueueErr != nil {
		t.Fatalf("入队失败：%s", enqueueErr.Code)
	}
	waitForAllChildrenTerminal(t, queue, 10*time.Second)

	view, appErr := queue.Get(accepted.TaskID)
	if appErr != nil {
		t.Fatalf("读取父任务失败：%s", appErr.Code)
	}
	if view.TotalBytes == nil || *view.TotalBytes != 300 {
		t.Fatalf("总字节数 = %v，期望 300", view.TotalBytes)
	}
	if view.DownloadedBytes != 300 {
		t.Fatalf("已下载字节数 = %d，期望 300", view.DownloadedBytes)
	}
	if view.Progress == nil || *view.Progress != 1 {
		t.Fatalf("进度 = %v，期望 1", view.Progress)
	}
	if view.OperationID != "op-1" {
		t.Fatalf("operationId = %q，期望 op-1", view.OperationID)
	}
	if view.ArtifactCount != 2 || view.CompletedCount != 2 {
		t.Fatalf("制品进度 = %d/%d，期望 2/2", view.CompletedCount, view.ArtifactCount)
	}
}

// TestPlanViewDerivesRunningStateAndSpeed 验证父任务不把内部 queued 暴露给界面。
func TestPlanViewDerivesRunningStateAndSpeed(t *testing.T) {
	queue := NewQueue(QueueOptions{Now: func() int64 { return 1000 }})
	queue.tasks["parent"] = &Task{
		ID: "parent", TaskType: TaskTypePlan, State: StateQueued, ExpectedSize: 2,
	}
	queue.tasks["child-active"] = &Task{
		ID: "child-active", ParentTaskID: "parent", State: StateDownloading,
		ExpectedSize: 200, DownloadedSize: 100, SpeedBytesPerSecond: 1024,
	}
	queue.tasks["child-queued"] = &Task{
		ID: "child-queued", ParentTaskID: "parent", State: StateQueued, ExpectedSize: 100,
	}

	view, appErr := queue.Get("parent")
	if appErr != nil {
		t.Fatalf("读取父任务失败：%s", appErr.Code)
	}
	if view.State != string(StateDownloading) {
		t.Fatalf("父任务展示状态 = %q，期望 downloading", view.State)
	}
	if view.SpeedBytesPerSecond == nil || *view.SpeedBytesPerSecond != 1024 {
		t.Fatalf("父任务聚合速度 = %v，期望 1024", view.SpeedBytesPerSecond)
	}
	if view.DownloadedBytes != 100 || view.TotalBytes == nil || *view.TotalBytes != 300 {
		t.Fatalf("父任务聚合字节 = %d/%v，期望 100/300", view.DownloadedBytes, view.TotalBytes)
	}
	if view.ArtifactCount != 2 || view.CompletedCount != 0 {
		t.Fatalf("父任务制品进度 = %d/%d，期望 0/2", view.CompletedCount, view.ArtifactCount)
	}

	filtered := queue.List(DownloadTaskFilter{ParentsOnly: true, States: []string{string(StateDownloading)}})
	if filtered.Total != 1 || filtered.Tasks[0].ID != "parent" {
		t.Fatalf("按 downloading 过滤父任务 = %+v，期望只命中 parent", filtered.Tasks)
	}
}

// TestPlanViewDerivesPausedAndQueuedStates 验证混合子任务状态不会提前显示为运行中。
func TestPlanViewDerivesPausedAndQueuedStates(t *testing.T) {
	cases := []struct {
		name     string
		children []State
		want     State
	}{
		{name: "全部排队", children: []State{StateQueued, StateQueued}, want: StateQueued},
		{name: "全部暂停", children: []State{StatePaused, StatePaused}, want: StatePaused},
		{name: "排队优先于暂停", children: []State{StatePaused, StateQueued}, want: StateQueued},
		{name: "任一传输即为下载中", children: []State{StateVerifying, StateDownloading}, want: StateDownloading},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			queue := NewQueue(QueueOptions{})
			queue.tasks["parent"] = &Task{ID: "parent", TaskType: TaskTypePlan, State: StateQueued, ExpectedSize: int64(len(tc.children))}
			for index, state := range tc.children {
				id := "child-" + string(rune('a'+index))
				queue.tasks[id] = &Task{ID: id, ParentTaskID: "parent", State: state, ExpectedSize: 10}
			}
			view, appErr := queue.Get("parent")
			if appErr != nil {
				t.Fatalf("读取父任务失败：%s", appErr.Code)
			}
			if view.State != string(tc.want) {
				t.Fatalf("展示状态 = %q，期望 %q", view.State, tc.want)
			}
		})
	}
}

// TestChildProgressUpdatesParentBytesAndSpeed 验证大文件传输过程中父任务即时更新。
func TestChildProgressUpdatesParentBytesAndSpeed(t *testing.T) {
	nowMs := int64(1000)
	queue := NewQueue(QueueOptions{Now: func() int64 { return nowMs }})
	queue.tasks["parent"] = &Task{ID: "parent", TaskType: TaskTypePlan, State: StateQueued, ExpectedSize: 1}
	queue.tasks["child"] = &Task{
		ID: "child", ParentTaskID: "parent", State: StateDownloading,
		ExpectedSize: 4 << 20, lastSampleAtMs: 1000, lastSampleBytes: 0,
	}

	nowMs = 2000
	queue.observeTransferProgress("child", "example.test", 2<<20)
	view, appErr := queue.Get("parent")
	if appErr != nil {
		t.Fatalf("读取父任务失败：%s", appErr.Code)
	}
	if view.State != string(StateDownloading) {
		t.Fatalf("进度回调后父任务状态 = %q，期望 downloading", view.State)
	}
	if view.DownloadedBytes != 2<<20 {
		t.Fatalf("进度回调后父任务字节 = %d，期望 %d", view.DownloadedBytes, 2<<20)
	}
	if view.Progress == nil || *view.Progress != 0.5 {
		t.Fatalf("进度回调后父任务进度 = %v，期望 0.5", view.Progress)
	}
	if view.SpeedBytesPerSecond == nil || *view.SpeedBytesPerSecond != 2<<20 {
		t.Fatalf("进度回调后父任务速度 = %v，期望 %d", view.SpeedBytesPerSecond, 2<<20)
	}

	// 模拟断点续传：实时回调已经报告完整 4 MiB，而本轮 TransferResult 只返回
	// 本次新增的 2 MiB。结算结果应取完整进度，不能把两段重复相加。
	queue.observeTransferProgress("child", "example.test", 4<<20)
	queue.applyTransferResult("child", TransferResult{Downloaded: 2 << 20, TotalSize: 4 << 20})
	queue.mu.Lock()
	child := *queue.tasks["child"]
	queue.mu.Unlock()
	if child.DownloadedSize != 4<<20 {
		t.Fatalf("传输结算后字节 = %d，期望 %d（不能重复累加实时进度）", child.DownloadedSize, 4<<20)
	}
}

// TestChildEventRefreshesPlanParent 验证子任务事件被转发为父任务事件且按规则节流。
func TestChildEventRefreshesPlanParent(t *testing.T) {
	nowMs := int64(1000)
	events := make([]Task, 0, 4)
	queue := NewQueue(QueueOptions{
		Now:  func() int64 { return nowMs },
		Sink: func(task Task, _ float64) { events = append(events, task) },
	})
	queue.tasks["parent"] = &Task{ID: "parent", TaskType: TaskTypePlan, State: StateQueued, ExpectedSize: 1}
	queue.tasks["child"] = &Task{
		ID: "child", ParentTaskID: "parent", State: StateDownloading,
		ExpectedSize: 100, liveDownloaded: 50, SpeedBytesPerSecond: 2048,
	}

	queue.emit(*queue.tasks["child"])
	if len(events) != 1 {
		t.Fatalf("子任务进度事件数 = %d，期望转发 1 条父任务事件", len(events))
	}
	if events[0].ID != "parent" || events[0].State != StateDownloading {
		t.Fatalf("转发事件 = %+v，期望 parent/downloading", events[0])
	}
	if events[0].SpeedBytesPerSecond != 2048 {
		t.Fatalf("转发事件速度 = %d，期望 2048", events[0].SpeedBytesPerSecond)
	}

	// 同一状态、同一进度在节流窗口内不重复发送。
	queue.emit(*queue.tasks["child"])
	if len(events) != 1 {
		t.Fatalf("节流窗口内不应重复发送，实际事件数 %d", len(events))
	}
	nowMs += progressEmitIntervalMs
	queue.emit(*queue.tasks["child"])
	if len(events) != 2 {
		t.Fatalf("窗口结束后应发送进度，实际事件数 %d", len(events))
	}

	// 子任务进入校验后，父任务状态变化必须立即发送。
	queue.tasks["child"].State = StateVerifying
	queue.emit(*queue.tasks["child"])
	if len(events) != 3 || events[2].State != StateVerifying {
		t.Fatalf("状态变化后事件 = %+v，期望 verifying 立即发送", events)
	}
}

// TestApplyTransferResultComputesSpeed 验证单任务速度采样。
func TestApplyTransferResultComputesSpeed(t *testing.T) {
	nowMs := int64(1000)
	queue := NewQueue(QueueOptions{Now: func() int64 { return nowMs }})
	queue.tasks["task-1"] = &Task{
		ID:              "task-1",
		State:           StateDownloading,
		ExpectedSize:    2048,
		DownloadedSize:  0,
		lastSampleAtMs:  1000,
		lastSampleBytes: 0,
	}
	nowMs = 2000
	queue.applyTransferResult("task-1", TransferResult{Downloaded: 2048, TotalSize: 2048})

	queue.mu.Lock()
	speed := queue.tasks["task-1"].SpeedBytesPerSecond
	queue.mu.Unlock()
	if speed != 2048 {
		t.Fatalf("速度 = %d B/s，期望 2048", speed)
	}
}

// TestSpeedSamplingUsesMinimumWindow 验证并发小文件不会制造瞬时速度尖峰。
func TestSpeedSamplingUsesMinimumWindow(t *testing.T) {
	nowMs := int64(1000)
	queue := NewQueue(QueueOptions{Now: func() int64 { return nowMs }})
	queue.tasks["task-1"] = &Task{
		ID:              "task-1",
		State:           StateDownloading,
		ExpectedSize:    4 << 20,
		lastSampleAtMs:  1000,
		lastSampleBytes: 0,
	}

	nowMs = 1100
	queue.applyTransferResult("task-1", TransferResult{Downloaded: 1 << 20, TotalSize: 4 << 20})

	queue.mu.Lock()
	speedAfterFirst := queue.tasks["task-1"].SpeedBytesPerSecond
	queue.mu.Unlock()
	if speedAfterFirst != 0 {
		t.Fatalf("窗口未满时不应产出速度，实际 %d B/s", speedAfterFirst)
	}

	nowMs = 1600
	queue.applyTransferResult("task-1", TransferResult{Downloaded: 1 << 20, TotalSize: 4 << 20})

	queue.mu.Lock()
	speedAfterWindow := queue.tasks["task-1"].SpeedBytesPerSecond
	queue.mu.Unlock()
	const expected = int64(2<<20) * 1000 / 600
	if speedAfterWindow != expected {
		t.Fatalf("窗口速度 = %d B/s，期望 %d B/s", speedAfterWindow, expected)
	}
}

// TestClearCompletedRemovesCompletedTasks 验证清除已完成任务会同时清理父子记录。
func TestClearCompletedRemovesCompletedTasks(t *testing.T) {
	queue := newTestQueue(t, QueueOptions{
		PlanSource: singleItemPlan("https://clear.example/client.jar"),
		Transfer: func(_ context.Context, task Task) TransferResult {
			return TransferResult{Downloaded: task.ExpectedSize, TotalSize: task.ExpectedSize}
		},
		Commit: instantCommit,
	})
	if _, err := queue.EnqueuePlan(context.Background(), StartDownloadPlanRequest{VersionID: "1.20.1"}); err != nil {
		t.Fatalf("入队失败：%s", err.Code)
	}
	waitForAllChildrenTerminal(t, queue, 10*time.Second)
	if total := queue.List(DownloadTaskFilter{}).Total; total != 2 {
		t.Fatalf("清理前任务数 = %d，期望 2", total)
	}
	removed := queue.ClearCompleted(context.Background())
	if removed != 2 {
		t.Fatalf("清理数量 = %d，期望 2", removed)
	}
	if total := queue.List(DownloadTaskFilter{}).Total; total != 0 {
		t.Fatalf("清理后任务数 = %d，期望 0", total)
	}
}

// TestCancelOperationCancelsPlan 验证按 operationId 取消整次安装。
func TestCancelOperationCancelsPlan(t *testing.T) {
	queue := newTestQueue(t, QueueOptions{
		PlanSource: singleItemPlan("https://cancel.example/client.jar"),
		Transfer: func(ctx context.Context, _ Task) TransferResult {
			<-ctx.Done()
			return TransferResult{Err: ctx.Err(), ErrorCode: ErrorCodeNetwork, Retryable: false}
		},
		Commit: instantCommit,
	})
	accepted, enqueueErr := queue.EnqueueTransferPlan(
		context.Background(),
		StartDownloadPlanRequest{VersionID: "1.20.1", OperationID: "op-cancel"},
		TransferPlan{VersionID: "1.20.1", PlanHash: "plan-hash-1", OperationID: "op-cancel", Items: []PlanItem{
			{TaskType: TaskTypeClientJar, SourceURI: "https://cancel.example/client.jar", TargetRelPath: "versions/client.jar", ExpectedSize: 1024},
		}},
	)
	if enqueueErr != nil {
		t.Fatalf("入队失败：%s", enqueueErr.Code)
	}
	time.Sleep(20 * time.Millisecond)
	if cancelled := queue.CancelOperation("op-cancel"); cancelled != 1 {
		t.Fatalf("取消计划数 = %d，期望 1", cancelled)
	}
	waitForAllChildrenTerminal(t, queue, 10*time.Second)
	view, appErr := queue.Get(accepted.TaskID)
	if appErr != nil {
		t.Fatalf("读取父任务失败：%s", appErr.Code)
	}
	if view.State != string(StateCancelled) {
		t.Fatalf("父任务状态 = %q，期望 cancelled", view.State)
	}
}
