package instance

import (
	"context"
	"sync"
)

// installLimiter 是跨单个/批量/重试所有入口的全局安装闸门。
//
// 等待者分为高优先级（用户主动重试/新建）与低优先级（批量后台补齐）。释放名额时
// 先唤醒高优先级，因此后来点击的重试可以越过尚未开始的批量任务，但仍严格受全局
// 上限约束。任务在等待期间被取消会从队列移除，不占名额也不启动安装器 JVM。
type installLimiter struct {
	mu     sync.Mutex
	limit  int
	active int
	high   []chan struct{}
	low    []chan struct{}
}

func newInstallLimiter(limit int) *installLimiter {
	if limit < 1 {
		limit = 1
	}
	return &installLimiter{limit: limit}
}

func (l *installLimiter) acquire(ctx context.Context, highPriority bool) bool {
	l.mu.Lock()
	if l.active < l.limit {
		l.active++
		l.mu.Unlock()
		return true
	}
	wait := make(chan struct{})
	if highPriority {
		l.high = append(l.high, wait)
	} else {
		l.low = append(l.low, wait)
	}
	l.mu.Unlock()
	select {
	case <-wait:
		return true
	case <-ctx.Done():
		l.mu.Lock()
		if l.removeWaiterLocked(wait) {
			l.mu.Unlock()
			return false
		}
		l.mu.Unlock()
		// 取消与名额转移同时发生：名额已保留给本任务，必须归还，不能泄漏。
		l.release()
		return false
	}
}

func (l *installLimiter) removeWaiterLocked(wait chan struct{}) bool {
	remove := func(queue []chan struct{}) ([]chan struct{}, bool) {
		for index, candidate := range queue {
			if candidate == wait {
				return append(queue[:index], queue[index+1:]...), true
			}
		}
		return queue, false
	}
	var removed bool
	l.high, removed = remove(l.high)
	if !removed {
		l.low, removed = remove(l.low)
	}
	return removed
}

func (l *installLimiter) release() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.high) > 0 {
		next := l.high[0]
		l.high = l.high[1:]
		close(next)
		return
	}
	if len(l.low) > 0 {
		next := l.low[0]
		l.low = l.low[1:]
		close(next)
		return
	}
	if l.active > 0 {
		l.active--
	}
}

func (l *installLimiter) snapshot() (active, highWaiting, lowWaiting int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.active, len(l.high), len(l.low)
}
