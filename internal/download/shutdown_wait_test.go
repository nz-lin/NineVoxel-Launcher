package download

import (
	"context"
	"testing"
	"time"
)

// TestCloseWaitsForInFlightTransferWorker 验证关闭队列会取消并等待正在传输的
// worker 真正退出（不是只发取消信号后留下后台 goroutine）。
func TestCloseWaitsForInFlightTransferWorker(t *testing.T) {
	started := make(chan struct{})
	exited := make(chan struct{})
	q := newTestQueue(t, QueueOptions{
		Commit: instantCommit,
		Transfer: func(ctx context.Context, _ Task) TransferResult {
			close(started)
			<-ctx.Done()
			close(exited)
			return TransferResult{Err: ctx.Err()}
		},
	})
	accepted, err := q.EnqueueTransferPlan(context.Background(), StartDownloadPlanRequest{VersionID: "1.21"}, TransferPlan{
		VersionID: "1.21", PlanHash: "shutdown-wait",
		Items: []PlanItem{{TaskType: TaskTypeLibrary, SourceURI: "https://example.com/a.jar", TargetRelPath: "artifacts/objects/aa/a", ExpectedSize: 10}},
	})
	if err != nil || accepted.TaskID == "" {
		t.Fatalf("enqueue failed: %+v %v", accepted, err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("transfer worker did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- q.Close() }()
	select {
	case closeErr := <-closed:
		if closeErr != nil {
			t.Fatal(closeErr)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Queue.Close did not return after cancellation")
	}
	select {
	case <-exited:
	default:
		t.Fatal("Queue.Close returned before in-flight transfer worker exited")
	}
}
