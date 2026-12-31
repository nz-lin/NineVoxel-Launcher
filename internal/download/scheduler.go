package download

// concurrencyController 管理下载队列的并发窗口与自适应调节（AIMD）。
//
// 从 Queue 中拆出后，并发窗口状态只在这里读写；方法默认要求调用方持有
// Queue.mu（字段名不带 Locked 是因为它们只在本包内部使用，注释已说明锁约定）。
type concurrencyController struct {
	globalLimit    int
	perHostLimit   int
	adaptive       int
	hostRunning    map[string]int
	hostAdaptive   map[string]int
	lastRampAtMs   int64
	rampIntervalMs int64
}

func newConcurrencyController(options QueueOptions) concurrencyController {
	return concurrencyController{
		globalLimit:    options.GlobalConcurrency,
		perHostLimit:   options.PerHostConcurrency,
		adaptive:       min(initialGlobalConcurrency, options.GlobalConcurrency),
		hostRunning:    make(map[string]int, 8),
		hostAdaptive:   make(map[string]int, 8),
		rampIntervalMs: progressRampIntervalMs,
	}
}

// hostWindow 返回主机当前并发窗口。
func (c *concurrencyController) hostWindow(host string) int {
	if limit, exists := c.hostAdaptive[host]; exists {
		return limit
	}
	return min(initialPerHostConcurrency, c.perHostLimit)
}

// runningOf 返回主机当前运行数。
func (c *concurrencyController) runningOf(host string) int { return c.hostRunning[host] }

// acquire 记录任务开始运行时占用的并发名额。
func (c *concurrencyController) acquire(host string) { c.hostRunning[host]++ }

// release 释放任务占用的主名额。
func (c *concurrencyController) release(host string) {
	if c.hostRunning[host] > 0 {
		c.hostRunning[host]--
	}
}

// canSchedule 报告当前全局运行数是否仍允许调度新任务。
func (c *concurrencyController) canSchedule(running int) bool {
	return running < c.adaptive
}

// hostCanSchedule 报告指定主机是否仍允许调度新任务。
func (c *concurrencyController) hostCanSchedule(host string) bool {
	return c.hostRunning[host] < c.hostWindow(host)
}

// rampBaseline 返回上次扩窗的时间；0 表示当前传输周期尚未记录。
func (c *concurrencyController) rampBaseline() int64 { return c.lastRampAtMs }

// markRamp 把当前时间记为新的扩窗基线。
func (c *concurrencyController) markRamp(nowMs int64) { c.lastRampAtMs = nowMs }

// onProgress 在单次传输有新落盘进展时尝试逐步扩窗。
//
// 只有确有未调度任务（由调用方判断）且窗口已占满时才扩，返回是否发生了扩窗。
func (c *concurrencyController) onProgress(running int, host string, nowMs int64) bool {
	raised := false
	if running >= c.adaptive && c.adaptive < c.globalLimit {
		c.adaptive++
		raised = true
	}
	if window := c.hostWindow(host); c.hostRunning[host] >= window && window < c.perHostLimit {
		c.hostAdaptive[host] = window + 1
		raised = true
	}
	if raised {
		c.lastRampAtMs = nowMs
	}
	return raised
}

// onSuccess 在传输成功后各加一档全局与主机并发，不超过硬上限。
func (c *concurrencyController) onSuccess(host string) {
	if c.adaptive < c.globalLimit {
		c.adaptive++
	}
	if limit := c.hostWindow(host); limit < c.perHostLimit {
		c.hostAdaptive[host] = limit + 1
	}
}

// onFailure 在可重试失败时减半全局与主机并发，最低保留 1，并重置扩窗基线。
func (c *concurrencyController) onFailure(host string, nowMs int64) {
	c.lastRampAtMs = nowMs
	if c.adaptive > 1 {
		c.adaptive /= 2
		if c.adaptive < 1 {
			c.adaptive = 1
		}
	}
	if limit := c.hostWindow(host); limit > 1 {
		limit /= 2
		if limit < 1 {
			limit = 1
		}
		c.hostAdaptive[host] = limit
	}
}

// planAggregator 保存计划父任务的聚合事件节流状态。
//
// 方法默认要求调用方持有 Queue.mu。
type planAggregator struct {
	progress map[string]*progressState
}

func newPlanAggregator() planAggregator {
	return planAggregator{progress: make(map[string]*progressState, 16)}
}

// shouldEmit 判断聚合事件是否需要发送：状态变化立即发，同状态按节流规则。
func (a *planAggregator) shouldEmit(task Task, ratio float64, nowMs int64) bool {
	state := a.progress[task.ID]
	if state == nil {
		a.progress[task.ID] = &progressState{
			lastEmitMs: nowMs,
			lastRatio:  ratio,
			lastState:  task.State,
		}
		return true
	}
	if state.lastState != task.State {
		state.lastState = task.State
		state.lastEmitMs = nowMs
		state.lastRatio = ratio
		return true
	}
	if nowMs-state.lastEmitMs >= progressEmitIntervalMs || ratio-state.lastRatio >= progressEmitDelta {
		state.lastEmitMs = nowMs
		state.lastRatio = ratio
		return true
	}
	return false
}

// markEmitted 更新聚合事件节流基线。
func (a *planAggregator) markEmitted(task Task, ratio float64, nowMs int64) {
	state := a.progress[task.ID]
	if state == nil {
		state = &progressState{}
		a.progress[task.ID] = state
	}
	state.lastEmitMs = nowMs
	state.lastRatio = ratio
	state.lastState = task.State
}

// clear 删除指定任务的节流状态。
func (a *planAggregator) clear(id string) { delete(a.progress, id) }
