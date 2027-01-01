package instance

import (
	"context"
	"sync"
)

// verificationScheduler 是核心核验的全局有界队列与派发器。
//
// 它只负责排队、批处理暂缓、并发窗口与 worker 生命周期计数，不持有缓存
// 与实例状态；扫描实现由 run 回调注入（instanceBackend.runCoreVerification）。
// 队列锁独立于 instanceBackend.mu，派发与执行不阻塞实例域操作。
type verificationScheduler struct {
	mu      sync.Mutex
	ctx     context.Context
	workers *sync.WaitGroup
	run     func(*coreVerificationTask)

	active int
	batch  int
	high   []*coreVerificationTask
	low    []*coreVerificationTask
}

// configure 绑定服务生命周期上下文、worker 等待组与执行回调。
func (q *verificationScheduler) configure(
	ctx context.Context,
	workers *sync.WaitGroup,
	run func(*coreVerificationTask),
) {
	q.mu.Lock()
	q.ctx = ctx
	q.workers = workers
	q.run = run
	q.mu.Unlock()
}

// enqueue 把任务放入队列；高优先级供刚重试/安装的实例使用。
func (q *verificationScheduler) enqueue(task *coreVerificationTask, priority bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if priority {
		q.high = append(q.high, task)
	} else {
		q.low = append(q.low, task)
	}
	if q.batch == 0 {
		q.dispatchLocked()
	}
}

// beginBatch/endBatch 在一次列表收集期间暂缓派发，让高优先级目标先入队。
func (q *verificationScheduler) beginBatch() {
	q.mu.Lock()
	q.batch++
	q.mu.Unlock()
}

func (q *verificationScheduler) endBatch() {
	q.mu.Lock()
	if q.batch > 0 {
		q.batch--
	}
	if q.batch == 0 {
		q.dispatchLocked()
	}
	q.mu.Unlock()
}

func (q *verificationScheduler) dispatchLocked() {
	if q.batch > 0 {
		return
	}
	if q.ctx != nil && q.ctx.Err() != nil {
		q.discardLocked()
		return
	}
	for q.active < verificationMaxConcurrent && (len(q.high) > 0 || len(q.low) > 0) {
		var task *coreVerificationTask
		if len(q.high) > 0 {
			task = q.high[0]
			q.high = q.high[1:]
		} else {
			task = q.low[0]
			q.low = q.low[1:]
		}
		q.active++
		q.workers.Add(1)
		go q.execute(task)
	}
}

func (q *verificationScheduler) execute(task *coreVerificationTask) {
	defer q.workers.Done()
	q.run(task)
	q.mu.Lock()
	if q.active > 0 {
		q.active--
	}
	q.dispatchLocked()
	q.mu.Unlock()
}

func (q *verificationScheduler) discardLocked() {
	for _, task := range append(q.high, q.low...) {
		task.run.cancel()
		close(task.run.done)
	}
	q.high = nil
	q.low = nil
}

// removeQueued 移除尚未开始的核验；已开始的任务返回 false，
// 由 runCoreVerification 在正常退出时关闭 done。
func (q *verificationScheduler) removeQueued(run *coreVerificationRun) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	remove := func(queue []*coreVerificationTask) ([]*coreVerificationTask, bool) {
		for index, task := range queue {
			if task.run == run {
				return append(queue[:index], queue[index+1:]...), true
			}
		}
		return queue, false
	}
	var removed bool
	q.high, removed = remove(q.high)
	if !removed {
		q.low, removed = remove(q.low)
	}
	return removed
}
