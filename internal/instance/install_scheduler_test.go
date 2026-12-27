package instance

import (
	"context"
	"testing"
	"time"
)

func TestInstallLimiterBoundsAndPrioritizesManualRetry(t *testing.T) {
	limiter := newInstallLimiter(2)
	if !limiter.acquire(context.Background(), false) || !limiter.acquire(context.Background(), false) {
		t.Fatal("前两个安装应立即占用名额")
	}
	granted := make(chan string, 3)
	for _, wait := range []struct {
		name string
		high bool
	}{{"批量1", false}, {"批量2", false}, {"手动重试", true}} {
		go func(name string, high bool) {
			if limiter.acquire(context.Background(), high) {
				granted <- name
			}
		}(wait.name, wait.high)
		time.Sleep(15 * time.Millisecond) // 保证入队顺序确定
	}
	if active, _, low := limiter.snapshot(); active != 2 || low != 2 {
		t.Fatalf("等待阶段状态异常 active=%d low=%d", active, low)
	}
	limiter.release()
	select {
	case got := <-granted:
		if got != "手动重试" {
			t.Fatalf("释放名额应优先给手动重试，实际 %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("释放后未唤醒等待者")
	}
	limiter.release()
	select {
	case got := <-granted:
		if got != "批量1" {
			t.Fatalf("批量等待者应按进入顺序获得名额，实际 %s", got)
		}
	case <-time.After(time.Second):
		t.Fatal("释放后未唤醒批量任务")
	}
	limiter.release()
	<-granted
	limiter.release()
	limiter.release()
	if active, high, low := limiter.snapshot(); active != 0 || high != 0 || low != 0 {
		t.Fatalf("全部释放后名额泄漏 active=%d high=%d low=%d", active, high, low)
	}
}

func TestInstallLimiterCancellationRemovesWaiterWithoutLeakingSlot(t *testing.T) {
	limiter := newInstallLimiter(1)
	if !limiter.acquire(context.Background(), false) {
		t.Fatal("首个任务应获得名额")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool, 1)
	go func() { done <- limiter.acquire(ctx, true) }()
	deadline := time.Now().Add(time.Second)
	for {
		_, high, _ := limiter.snapshot()
		if high == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("高优先级等待者未入队")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	if <-done {
		t.Fatal("已取消的等待者不应获得名额")
	}
	limiter.release()
	if active, high, low := limiter.snapshot(); active != 0 || high != 0 || low != 0 {
		t.Fatalf("取消后名额/队列未清理 active=%d high=%d low=%d", active, high, low)
	}
}
