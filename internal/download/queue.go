// 本文件实现下载队列：优先级调度、并发闸门、暂停/恢复/取消、重试退避。
//
// 传输与提交都通过可注入的函数接缝完成（TransferFunc / CommitFunc），
// 因此本文件完全可以在离线环境下测试：真实 HTTP、断点续传、staging 写入、
// 哈希校验与原子提交分别属于 P3-05 与 P3-06。
package download

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// TransferFunc 是传输接缝，由 P3-05 提供真实实现（HTTP、Range 续传、镜像回退）。
//
// 本卡只依赖这个接口做调度与状态推进；未注入时队列进入「传输未接入」的
// 明确失败路径，而不是伪造成功。
type TransferFunc func(ctx context.Context, task Task) TransferResult

// CommitFunc 是提交接缝，由 P3-06 提供真实实现（哈希校验、原子提交）。
//
// 未注入时任务停在 verifying：状态机允许 verifying 长期存在吗？不允许无限期，
// 因此本卡在未注入时把任务置为 failed 并给出明确错误码——见 runTask 的说明。
type CommitFunc func(ctx context.Context, task Task) *Error

// PlanItem 是安装计划里的一个待下载制品（由 P3-02 的计划转换而来）。
type PlanItem struct {
	// ArtifactID 为制品标识，可为空（计划级条目）。
	ArtifactID string

	// TaskType 为任务类型，取值见 TaskType* 常量。
	TaskType string

	// SourceURI 为下载地址（只在后端流转）。
	SourceURI string

	// TargetRelPath 为最终目标相对路径（相对数据根）。
	TargetRelPath string

	// TargetKind 为 shared 或 version。
	TargetKind string

	// ExpectedSize / ExpectedSHA1 / ExpectedSHA256 为校验元数据。
	ExpectedSize   int64
	ExpectedSHA1   string
	ExpectedSHA256 string
}

// TransferPlan 是一次「按计划入队」的完整描述。
type TransferPlan struct {
	// VersionID 为所属版本。
	VersionID string

	// OperationID 把同一次安装的多个计划归为一组；空串表示不分组。
	OperationID string

	// PlanHash 为计划哈希（D-26），用于幂等与计划漂移检测。
	PlanHash string

	// Items 为待下载条目。
	Items []PlanItem
}

// PlanSource 是计划来源接缝，由 P3-02 的计划解析导出接口注入。
//
// 之所以用函数而不是直接调用 version 包：P3-02 目前没有导出的
// install plan 结构（detail.go 内全是私有类型），硬依赖会让本包无法编译；
// 用接缝既保持解耦，也让本卡能在离线环境下用假计划测试。
type PlanSource func(ctx context.Context, req StartDownloadPlanRequest) (TransferPlan, *Error)

// 队列默认参数与动态调度边界。
const (
	// defaultGlobalConcurrency 为全局并发硬上限。
	defaultGlobalConcurrency = 16

	// initialGlobalConcurrency 为队列启动时的保守并发数。
	initialGlobalConcurrency = 4

	// defaultPerHostConcurrency 为同一主机并发硬上限。
	defaultPerHostConcurrency = 8

	// initialPerHostConcurrency 为新主机的保守并发数。
	initialPerHostConcurrency = 4

	// progressRampIntervalMs 是传输持续有进展时每次提升并发的最小间隔。
	//
	// 不能只等整个文件完成才升并发：如果最先调度的是两个大 JAR，窗口会一直
	// 停在初始值，后续小文件只能排队。成功落盘的数据达到阈值后逐步加一，
	// 仍受全局与同主机硬上限约束；可重试失败仍按原有逻辑减半。
	progressRampIntervalMs = 750

	// defaultMaxRetries 为失败后的最大重试次数。
	defaultMaxRetries = 3

	// defaultBackoffBase 为首次重试的等待时间，之后指数增长。
	defaultBackoffBase = time.Second

	// defaultBackoffMax 为单次退避等待的上限。
	defaultBackoffMax = 30 * time.Second

	// progressEmitIntervalMs 为进度事件的最小发射间隔（毫秒）。
	progressEmitIntervalMs = 250

	// progressEmitDelta 为进度事件的最小增量（0~1）。
	progressEmitDelta = 0.01

	// speedSampleIntervalMs 是速度采样的最小时间窗口。
	//
	// 传输接缝只在单个文件完成后返回字节数。大量小文件并发完成时，若每次
	// 完成都刷新采样基线，几毫秒内就会产生几十 MB 的“瞬时速度”。速度必须
	// 按至少 500ms 的窗口计算，才能与界面上的总大小和实际耗时相符。
	speedSampleIntervalMs = 500

	// maxListLimit 为任务列表单页上限（冻结清单 §1.3）。
	maxListLimit = 100
)

// hostUnknownBucket 是无法解析主机名时使用的统一并发桶。
//
// 不能因为地址解析失败就跳过每主机限制：那样一批坏地址会瞬间
// 占满全局并发，把正常任务挤掉。
const hostUnknownBucket = "unknown"

// QueueOptions 是队列构造参数，测试通过它注入更小的退避基准与假接缝。
type QueueOptions struct {
	// GlobalConcurrency 为全局并发硬上限，≤0 时取默认值 16，最大不超过 16。
	GlobalConcurrency int

	// PerHostConcurrency 为同主机并发硬上限，≤0 时取默认值 8，且不超过 8。
	PerHostConcurrency int

	// MaxRetries 为最大重试次数；0 表示禁用重试，<0 时取默认值 3。
	MaxRetries int

	// BackoffBase 为退避基准，≤0 时取默认值 1s；测试传 time.Millisecond。
	BackoffBase time.Duration

	// BackoffMax 为退避上限，≤0 时取默认值 30s。
	BackoffMax time.Duration

	// Transfer 为传输实现，nil 表示尚未接入（P3-05）。
	Transfer TransferFunc

	// Commit 为提交实现，nil 表示尚未接入（P3-06）。
	Commit CommitFunc

	// PlanSource 为计划来源，nil 表示尚未接入（P3-02）。
	PlanSource PlanSource

	// Store 为任务持久化实现，nil 时由工厂按数据根打开（失败降级内存）。
	Store TaskStore

	// Now 为时钟，nil 时用 time.Now；测试可注入以断言时间戳行为。
	Now func() int64

	// Sink 接收任务状态变化通知，nil 表示不发射事件。
	Sink func(task Task, progress float64)

	// Logf 接收诊断日志，nil 表示不记录。
	Logf func(format string, args ...any)
}

// progressState 记录单任务的进度事件节流状态。
type progressState struct {
	lastEmitMs int64
	lastRatio  float64
	lastState  State
}

// Queue 是下载任务队列。
//
// 并发模型：一把互斥锁保护全部簿记（任务表、待调度列表、运行中计数），
// 调度循环与工作协程都只在锁内做簿记，真正的传输与落库在锁外进行，
// 避免慢 IO 拖住入队与查询。
type Queue struct {
	enqueueMu sync.Mutex
	mu        sync.Mutex

	options    QueueOptions
	tasks      map[string]*Task
	ownedPlans map[string]bool
	// seq 为入队序号，用于同优先级下的稳定排序。
	seq map[string]int64
	// pending 为待调度任务 ID（按入队顺序追加，派出时按优先级挑选）。
	pending []string
	// running 为正在运行的任务集合（含重试等待中的任务）。
	running map[string]struct{}
	// hostRunning 为各主机当前运行数。
	hostRunning map[string]int
	// hostAdaptiveConcurrency 独立记录各主机的动态并发值。
	hostAdaptiveConcurrency map[string]int
	// adaptiveConcurrency 是 AIMD 调度当前允许的全局并发数。
	adaptiveConcurrency int
	// cancels 保存运行中任务的取消函数。
	cancels map[string]context.CancelFunc
	// progress 保存进度事件节流状态。
	progress map[string]*progressState
	// aggregateProgress 保存计划父任务的聚合事件节流状态。
	//
	// 子任务的状态/进度事件统一转发为父任务事件；单独记账可避免与子任务
	// 自身的进度节流相互覆盖。
	aggregateProgress map[string]*progressState

	ctx    context.Context
	cancel context.CancelFunc
	kick   chan struct{}

	started bool
	closed  bool
	wg      sync.WaitGroup
	store   TaskStore
	// storageDegraded 表示存储不可用、已降级为内存模式。
	storageDegraded bool

	// lastProgressRampAtMs 是传输进展扩窗的上次时间；0 表示当前传输周期尚未记录。
	lastProgressRampAtMs int64
}

// NewQueue 构造队列（尚未启动调度循环）。
func NewQueue(options QueueOptions) *Queue {
	normalized := normalizeQueueOptions(options)
	ctx, cancel := context.WithCancel(context.Background())
	return &Queue{
		options:                 normalized,
		tasks:                   make(map[string]*Task, 64),
		ownedPlans:              make(map[string]bool),
		seq:                     make(map[string]int64, 64),
		running:                 make(map[string]struct{}, 8),
		hostRunning:             make(map[string]int, 8),
		hostAdaptiveConcurrency: make(map[string]int, 8),
		adaptiveConcurrency:     min(initialGlobalConcurrency, normalized.GlobalConcurrency),
		cancels:                 make(map[string]context.CancelFunc, 8),
		progress:                make(map[string]*progressState, 64),
		aggregateProgress:       make(map[string]*progressState, 16),
		ctx:                     ctx,
		cancel:                  cancel,
		kick:                    make(chan struct{}, 1),
	}
}

// normalizeQueueOptions 补齐默认值并做边界收敛。
func normalizeQueueOptions(options QueueOptions) QueueOptions {
	if options.GlobalConcurrency <= 0 {
		options.GlobalConcurrency = defaultGlobalConcurrency
	}
	if options.GlobalConcurrency > defaultGlobalConcurrency {
		options.GlobalConcurrency = defaultGlobalConcurrency
	}
	if options.PerHostConcurrency <= 0 {
		options.PerHostConcurrency = defaultPerHostConcurrency
	}
	if options.PerHostConcurrency > defaultPerHostConcurrency {
		options.PerHostConcurrency = defaultPerHostConcurrency
	}
	if options.PerHostConcurrency > options.GlobalConcurrency {
		options.PerHostConcurrency = options.GlobalConcurrency
	}
	if options.MaxRetries < 0 {
		options.MaxRetries = defaultMaxRetries
	}
	if options.BackoffBase <= 0 {
		options.BackoffBase = defaultBackoffBase
	}
	if options.BackoffMax <= 0 {
		options.BackoffMax = defaultBackoffMax
	}
	if options.Now == nil {
		options.Now = func() int64 { return time.Now().UnixMilli() }
	}
	if options.Logf == nil {
		options.Logf = func(string, ...any) {}
	}
	return options
}

// BackoffBase 返回实际生效的退避基准（供测试与诊断确认注入是否生效）。
func (q *Queue) BackoffBase() time.Duration {
	return q.options.BackoffBase
}

// now 是统一的取时入口。
func (q *Queue) now() int64 {
	return q.options.Now()
}

// Start 启动调度循环并载入历史任务。
//
// 历史任务只载入到内存用于展示：真正的「重启恢复矩阵」属 P3-07，
// 本卡不自动续传，避免在未知的半成品 staging 上继续写字节。
func (q *Queue) Start(ctx context.Context) *Error {
	q.mu.Lock()
	if q.started {
		q.mu.Unlock()
		return nil
	}
	q.started = true
	store := q.options.Store
	q.mu.Unlock()

	if store == nil {
		opened, openErr := taskStoreFactory(ctx)
		if openErr != nil {
			// 降级为内存存储：任务记录不落盘，但队列照常工作。
			store = newMemoryTaskStore()
			q.mu.Lock()
			q.storageDegraded = true
			q.mu.Unlock()
			q.options.Logf("download: 任务存储不可用，已降级为内存模式（%s）", openErr.Code)
		} else {
			store = opened
		}
	}
	q.mu.Lock()
	q.store = store
	q.mu.Unlock()

	if loaded, loadErr := store.LoadAll(ctx); loadErr == nil {
		// 历史任务只用于展示，不会自动重排。旧进程留下的 queued 任务没有
		// 任何 worker 会继续执行；加载时直接收敛为 cancelled 终态并落库，
		// 避免重启后永久显示「下载 1」。
		nowMs := q.now()
		cancelled := make([]Task, 0)
		q.mu.Lock()
		for index := range loaded {
			task := loaded[index]
			if _, exists := q.tasks[task.ID]; exists {
				continue
			}
			copied := task
			if copied.State == StateQueued {
				copied.State = StateCancelled
				copied.UpdatedAtMs = nowMs
				copied.CompletedAtMs = nowMs
				copied.SpeedBytesPerSecond = 0
				cancelled = append(cancelled, copied)
			}
			q.tasks[task.ID] = &copied
			q.seq[task.ID] = int64(index)
		}
		// 历史数据中可能存在「父已完成、子仍 queued」的旧不一致。上面把 queued
		// 收敛为 cancelled 后，已完成父任务也必须按全部子任务重新聚合，不能继续
		// 以 completed 展示一个还有取消/未完成子项的计划。
		repaired := q.repairCompletedParentsLocked(nowMs)
		q.mu.Unlock()
		for _, task := range cancelled {
			q.persist(task)
			q.emit(task)
		}
		for _, task := range repaired {
			q.persist(task)
			q.emit(task)
		}
	} else {
		q.options.Logf("download: 历史任务载入失败，按空队列启动")
	}

	q.wg.Add(1)
	go func() {
		defer q.wg.Done()
		q.loop()
	}()
	return nil
}

// repairCompletedParentsLocked 修正载入历史中停在 completed 的不一致父计划。
// 仅在至少一个子任务非 completed 时改成 cancelled 或 failed，并保留失败原因。
func (q *Queue) repairCompletedParentsLocked(nowMs int64) []Task {
	repaired := make([]Task, 0)
	for _, parent := range q.tasks {
		if parent.TaskType != TaskTypePlan || parent.State != StateCompleted {
			continue
		}
		total, completed, failed, cancelled := 0, 0, 0, 0
		failureCode, failureMessage := "", ""
		for _, child := range q.tasks {
			if child.ParentTaskID != parent.ID {
				continue
			}
			total++
			switch child.State {
			case StateCompleted:
				completed++
			case StateFailed:
				failed++
				if failureCode == "" {
					failureCode = child.ErrorCode
					failureMessage = child.ErrorMessageSafe
				}
			case StateCancelled:
				cancelled++
			}
		}
		// 只修正所有子任务都已终态的旧记录；仍有历史运行中任务时留给
		// 正常的恢复流程处理，不能提前把父任务改成 cancelled 造成新不一致。
		if total == 0 || completed == total || completed+failed+cancelled < total {
			continue
		}
		if failed > 0 {
			parent.State = StateFailed
			parent.ErrorCode = failureCode
			parent.ErrorMessageSafe = failureMessage
		} else {
			parent.State = StateCancelled
			parent.ErrorCode = ""
			parent.ErrorMessageSafe = ""
		}
		parent.UpdatedAtMs = nowMs
		parent.CompletedAtMs = nowMs
		parent.SpeedBytesPerSecond = 0
		repaired = append(repaired, *parent)
	}
	return repaired
}

// Close 停止调度循环并等待退出。
func (q *Queue) Close() error {
	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		q.wg.Wait()
		return nil
	}
	q.closed = true
	store := q.store
	q.mu.Unlock()

	q.cancel()
	// 取消 ctx 后等待调度循环、全部传输/提交工作协程真正退出，
	// 这样应用关闭时不会留下仍持有网络连接或文件句柄的 goroutine。
	q.wg.Wait()
	if store != nil {
		return store.Close()
	}
	return nil
}

// StorageDegraded 表示任务存储是否已降级为内存模式。
func (q *Queue) StorageDegraded() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.storageDegraded
}

// loop 是调度循环：收到信号后尽量把空闲并发填满。
func (q *Queue) loop() {
	for {
		select {
		case <-q.ctx.Done():
			return
		case <-q.kick:
			q.dispatch()
		}
	}
}

// kick 唤醒调度循环（非阻塞：已有信号时直接合并）。
func (q *Queue) kickLoop() {
	select {
	case q.kick <- struct{}{}:
	default:
	}
}

// dispatch 派出所有当前可运行的任务。
func (q *Queue) dispatch() {
	for {
		q.mu.Lock()
		if q.closed {
			q.mu.Unlock()
			return
		}
		task, ok := q.pickLocked()
		if !ok {
			q.mu.Unlock()
			return
		}
		host := hostOf(task.SourceURI)
		q.running[task.ID] = struct{}{}
		q.hostRunning[host]++
		q.removePendingLocked(task.ID)
		taskCopy := *task
		q.mu.Unlock()

		q.wg.Add(1)
		go func(task Task) {
			defer q.wg.Done()
			q.runTask(task)
		}(taskCopy)
	}
}

// observeTransferProgress 在单个大文件仍传输时，按周期逐步扩大运行窗口。
//
// 仅在确有未调度任务且当前全局/对应主机窗口已占满时扩窗，避免无需求的空增；
// 每次回调都必须对应新落盘字节，停滞的连接不会获得扩窗。HTTP 传输在每写入
// 约 1 MiB 以及文件完成时回调，开销远低于逐块加锁。
func (q *Queue) observeTransferProgress(id, host string, downloaded int64) {
	now := q.now()
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists || IsTerminal(task.State) || downloaded <= task.lastProgressObserved {
		q.mu.Unlock()
		return
	}
	firstForTask := task.lastProgressObserved == 0
	task.lastProgressObserved = downloaded
	if downloaded > task.liveDownloaded {
		task.liveDownloaded = downloaded
	}
	task.UpdatedAtMs = now
	updateSpeedSample(
		&task.SpeedBytesPerSecond,
		&task.lastSampleAtMs,
		&task.lastSampleBytes,
		downloadedBytesOf(*task),
		now,
	)
	snapshot := *task
	if len(q.pending) == 0 {
		q.mu.Unlock()
		q.emit(snapshot)
		return
	}
	if firstForTask || q.lastProgressRampAtMs == 0 {
		// 每个任务/每次重试先重新观察一个完整间隔，避免首块字节或失败后
		// 旧时间戳造成立即扩窗。
		q.lastProgressRampAtMs = now
		q.mu.Unlock()
		q.emit(snapshot)
		return
	}
	if now-q.lastProgressRampAtMs < progressRampIntervalMs {
		q.mu.Unlock()
		q.emit(snapshot)
		return
	}
	raised := false
	if len(q.running) >= q.adaptiveConcurrency && q.adaptiveConcurrency < q.options.GlobalConcurrency {
		q.adaptiveConcurrency++
		raised = true
	}
	if window := q.hostConcurrencyLocked(host); q.hostRunning[host] >= window && window < q.options.PerHostConcurrency {
		q.hostAdaptiveConcurrency[host] = window + 1
		raised = true
	}
	if raised {
		q.lastProgressRampAtMs = now
	}
	q.mu.Unlock()
	q.emit(snapshot)
	if raised {
		q.kickLoop()
	}
}

// pickLocked 挑出优先级最高且满足并发限制的待调度任务。
//
// 排序键：(优先级, 入队序号)。同优先级按入队先后，保证行为可复现。
func (q *Queue) pickLocked() (*Task, bool) {
	if len(q.pending) == 0 {
		return nil, false
	}
	if len(q.running) >= q.adaptiveConcurrency {
		return nil, false
	}
	candidates := make([]string, len(q.pending))
	copy(candidates, q.pending)
	sort.SliceStable(candidates, func(i, j int) bool {
		left, right := q.tasks[candidates[i]], q.tasks[candidates[j]]
		if left == nil || right == nil {
			return candidates[i] < candidates[j]
		}
		leftPriority, rightPriority := left.Priority(), right.Priority()
		if leftPriority != rightPriority {
			return leftPriority < rightPriority
		}
		return q.seq[candidates[i]] < q.seq[candidates[j]]
	})
	for _, id := range candidates {
		task, exists := q.tasks[id]
		if !exists || task.State != StateQueued {
			q.removePendingLocked(id)
			continue
		}
		if _, running := q.running[id]; running {
			continue
		}
		host := hostOf(task.SourceURI)
		if q.hostRunning[host] >= q.hostConcurrencyLocked(host) {
			continue
		}
		if len(q.running) >= q.adaptiveConcurrency {
			return nil, false
		}
		return task, true
	}
	return nil, false
}

// hostConcurrencyLocked 返回主机当前并发窗口；调用方必须持有 q.mu。
func (q *Queue) hostConcurrencyLocked(host string) int {
	if limit, exists := q.hostAdaptiveConcurrency[host]; exists {
		return limit
	}
	return min(initialPerHostConcurrency, q.options.PerHostConcurrency)
}

// removePendingLocked 从待调度列表移除指定任务。
func (q *Queue) removePendingLocked(id string) {
	for index, candidate := range q.pending {
		if candidate == id {
			q.pending = append(q.pending[:index], q.pending[index+1:]...)
			return
		}
	}
}

// enqueuePendingLocked 把任务加入待调度列表并记录序号。
func (q *Queue) enqueuePendingLocked(id string) {
	if _, exists := q.seq[id]; !exists {
		q.seq[id] = q.now()<<16 + int64(len(q.seq))
	}
	q.pending = append(q.pending, id)
}

// hostOf 从下载地址解析主机名，失败时归入统一桶。
func hostOf(sourceURI string) string {
	if sourceURI == "" {
		return hostUnknownBucket
	}
	parsed, err := url.Parse(sourceURI)
	if err != nil || parsed.Host == "" {
		return hostUnknownBucket
	}
	return strings.ToLower(parsed.Host)
}

// runTask 是单任务的工作协程：状态推进 → 传输（含重试）→ 校验/提交。
func (q *Queue) runTask(task Task) {
	taskCtx, cancel := context.WithCancel(q.ctx)
	q.mu.Lock()
	q.cancels[task.ID] = cancel
	q.mu.Unlock()

	defer func() {
		cancel()
		q.mu.Lock()
		delete(q.cancels, task.ID)
		delete(q.running, task.ID)
		host := hostOf(task.SourceURI)
		if q.hostRunning[host] > 0 {
			q.hostRunning[host]--
		}
		q.mu.Unlock()
		q.kickLoop()
	}()

	// queued → resolving：真实地址解析属 P3-05，这里只体现「准备传输」阶段。
	if _, err := q.applyTransition(task.ID, StateResolving); err != nil {
		return
	}
	// resolving → downloading：进入实际传输。
	if _, err := q.applyTransition(task.ID, StateDownloading); err != nil {
		return
	}

	if !q.transferWithRetry(taskCtx, task.ID, hostOf(task.SourceURI)) {
		return
	}
	if taskCtx.Err() != nil {
		return
	}

	// downloading → verifying：传输结束，进入校验。
	if _, err := q.applyTransition(task.ID, StateVerifying); err != nil {
		return
	}

	commit := q.options.Commit
	if commit == nil {
		// 提交实现尚未接入（P3-06）：停在 verifying 会让任务永远「进行中」，
		// 因此明确失败并给出错误码，界面据此提示「校验尚未接入」。
		q.failTask(task.ID, newSystemError(ErrorCodeSize, messageTransferNotImplemented, false))
		return
	}
	if _, err := q.applyTransition(task.ID, StateCommitting); err != nil {
		return
	}
	snapshot, _ := q.snapshotOf(task.ID)
	if commitErr := commit(taskCtx, snapshot); commitErr != nil {
		if taskCtx.Err() != nil {
			// 暂停/取消已由调用方写入状态，这里不再覆盖。
			return
		}
		q.failTask(task.ID, commitErr)
		return
	}
	if _, err := q.applyTransition(task.ID, StateCompleted); err != nil {
		return
	}
	q.bumpParent(task.ID)
}

// transferWithRetry 执行传输并在失败时按退避重试；返回是否成功。
func (q *Queue) transferWithRetry(ctx context.Context, id, host string) bool {
	transfer := q.options.Transfer
	if transfer == nil {
		q.failTask(id, newExternalError(ErrorCodeNetwork, messageTransferNotImplemented, false))
		return false
	}

	retries := 0
	for {
		if ctx.Err() != nil {
			return false
		}
		snapshot, ok := q.snapshotOf(id)
		if !ok {
			return false
		}
		snapshot.onProgress = func(downloaded int64) {
			q.observeTransferProgress(id, host, downloaded)
		}
		snapshot.onSource = func(provider string, fallback bool) {
			q.observeSource(id, provider, fallback)
		}
		result := transfer(ctx, snapshot)
		if ctx.Err() != nil {
			return false
		}
		if result.Err == nil {
			q.observeTransferSuccess(host)
			q.applyTransferResult(id, result)
			return true
		}
		if result.Retryable {
			q.observeTransferFailure(host)
		}
		if !result.Retryable || retries >= q.options.MaxRetries {
			q.failTask(id, transferFailureError(result))
			return false
		}
		retries++
		q.bumpRetryCount(id)
		if !q.waitBackoff(ctx, retries) {
			return false
		}
	}
}

// observeSource 更新运行中任务的实际来源；只在值变化时广播父任务事件。
func (q *Queue) observeSource(id, provider string, fallback bool) {
	if provider == "" {
		return
	}
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return
	}
	if task.SourceProvider == provider && task.SourceFallback == fallback {
		q.mu.Unlock()
		return
	}
	task.SourceProvider = provider
	task.SourceFallback = fallback
	task.UpdatedAtMs = q.now()
	snapshot := *task
	q.mu.Unlock()

	q.persist(snapshot)
	// 来源变化对用户可见，绕过进度节流立即刷新父任务。
	q.forceEmit(snapshot)
}

// observeTransferSuccess 逐步增加全局与对应主机的并发，始终不超过各自硬上限。
func (q *Queue) observeTransferSuccess(host string) {
	q.mu.Lock()
	if q.adaptiveConcurrency < q.options.GlobalConcurrency {
		q.adaptiveConcurrency++
	}
	if limit := q.hostConcurrencyLocked(host); limit < q.options.PerHostConcurrency {
		q.hostAdaptiveConcurrency[host] = limit + 1
	}
	q.mu.Unlock()
}

// observeTransferFailure 在可重试传输失败时减半全局与对应主机并发，最低保留一个任务。
func (q *Queue) observeTransferFailure(host string) {
	q.mu.Lock()
	q.lastProgressRampAtMs = q.now()
	if q.adaptiveConcurrency > 1 {
		q.adaptiveConcurrency /= 2
		if q.adaptiveConcurrency < 1 {
			q.adaptiveConcurrency = 1
		}
	}
	if limit := q.hostConcurrencyLocked(host); limit > 1 {
		limit /= 2
		if limit < 1 {
			limit = 1
		}
		q.hostAdaptiveConcurrency[host] = limit
	}
	q.mu.Unlock()
}

// transferFailureError preserves the structured error returned by the real
// transport. Falling back to a generic message only when no safe error exists
// avoids hiding actionable codes such as DOWNLOAD_SIZE_001.
func transferFailureError(result TransferResult) *Error {
	var cause *Error
	if errors.As(result.Err, &cause) && cause != nil {
		preserved := *cause
		if strings.TrimSpace(preserved.Code) == "" {
			preserved.Code = strings.TrimSpace(result.ErrorCode)
		}
		if preserved.Code == "" {
			preserved.Code = ErrorCodeNetwork
		}
		if strings.TrimSpace(preserved.Message) == "" {
			preserved.Message = transferFailureMessage(preserved.Code)
		}
		return &preserved
	}
	code := strings.TrimSpace(result.ErrorCode)
	if code == "" {
		code = ErrorCodeNetwork
	}
	return newExternalError(code, transferFailureMessage(code), result.Retryable)
}

func transferFailureMessage(code string) string {
	switch code {
	case ErrorCodeSize:
		return messageExpectedSizeInvalid
	case ErrorCodeSource:
		return messageSourceRejected
	case ErrorCodeResume:
		return "续传信息已失效，请重新下载。"
	case ErrorCodeSpace:
		return "磁盘空间不足，无法继续下载。"
	case ErrorCodeVerify:
		return "下载文件校验失败，已放弃本次任务。"
	case ErrorCodeNetwork:
		return messageNetworkInterrupted
	default:
		return "下载失败，请稍后重试。"
	}
}

// backoffDelay 计算第 attempt 次重试前的等待时间：base × 2^(attempt-1)，上限 BackoffMax。
func (q *Queue) backoffDelay(attempt int) time.Duration {
	base := q.options.BackoffBase
	limit := q.options.BackoffMax
	delay := base
	for index := 1; index < attempt; index++ {
		delay *= 2
		if delay >= limit {
			return limit
		}
	}
	if delay > limit {
		return limit
	}
	return delay
}

// waitBackoff 等待退避时间；ctx 取消时立即返回 false。
func (q *Queue) waitBackoff(ctx context.Context, attempt int) bool {
	timer := time.NewTimer(q.backoffDelay(attempt))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// applyTransferResult 累计已下载字节并刷新进度事件。
func (q *Queue) applyTransferResult(id string, result TransferResult) {
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return
	}
	settled := task.DownloadedSize + result.Downloaded
	if task.liveDownloaded > settled {
		settled = task.liveDownloaded
	}
	task.DownloadedSize = settled
	task.liveDownloaded = 0
	if result.TotalSize > 0 {
		task.ExpectedSize = result.TotalSize
	}
	if result.ETag != "" {
		task.ETag = result.ETag
	}
	if result.LastModified != "" {
		task.LastModified = result.LastModified
	}
	if result.Provider != "" {
		task.SourceProvider = string(result.Provider)
	}
	task.SourceFallback = result.Fallback
	task.RetryCount = 0
	task.UpdatedAtMs = q.now()
	updateSpeedSample(
		&task.SpeedBytesPerSecond,
		&task.lastSampleAtMs,
		&task.lastSampleBytes,
		settled,
		task.UpdatedAtMs,
	)
	snapshot := *task
	shouldEmit := q.shouldEmitProgressLocked(snapshot)
	q.mu.Unlock()

	q.persist(snapshot)
	if shouldEmit {
		q.emit(snapshot)
	}
}

// bumpRetryCount 增加重试计数（保持 downloading 状态）。
func (q *Queue) bumpRetryCount(id string) {
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return
	}
	task.RetryCount++
	task.UpdatedAtMs = q.now()
	snapshot := *task
	q.mu.Unlock()

	q.persist(snapshot)
	q.emit(snapshot)
	q.options.Logf("download: 任务 %s 第 %d 次重试", id, snapshot.RetryCount)
}

// failTask 把任务置为 failed 并记录错误码与安全文案。
func (q *Queue) failTask(id string, cause *Error) {
	if cause == nil {
		cause = newSystemError(ErrorCodeNetwork, messageTransferNotImplemented, false)
	}
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return
	}
	if IsTerminal(task.State) {
		// 已进入终态（例如用户刚取消）：不覆盖用户意图，也不报错。
		q.mu.Unlock()
		return
	}
	task.ErrorCode = cause.Code
	task.ErrorMessageSafe = cause.Message
	if err := ValidateTransition(task.State, StateFailed); err != nil {
		// 当前状态不允许直接失败（例如 committing → failed 之外的路径），
		// 保留原状态并记录错误，交给人机界面提示。
		q.mu.Unlock()
		q.options.Logf("download: 任务 %s 无法进入 failed（%s）", id, err.Code)
		return
	}
	task.State = StateFailed
	task.UpdatedAtMs = q.now()
	task.CompletedAtMs = task.UpdatedAtMs
	snapshot := *task
	q.mu.Unlock()

	q.persist(snapshot)
	q.emit(snapshot)
	q.bumpParent(id)
}

// applyTransition 在锁内校验并写入状态迁移，随后落库并发事件。
//
// 顺序严格固定为「先落状态、再发事件」：P2-06 已验证，先发事件会让前端
// 收到通知后立刻查询，却读到旧快照。
func (q *Queue) applyTransition(id string, to State) (Task, *Error) {
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return Task{}, newInputError(ErrorCodeState, messageTaskNotFound)
	}
	if transitionErr := ValidateTransition(task.State, to); transitionErr != nil {
		q.mu.Unlock()
		return Task{}, transitionErr
	}
	task.State = to
	task.UpdatedAtMs = q.now()
	if to == StateDownloading {
		task.SpeedBytesPerSecond = 0
		task.lastSampleAtMs = task.UpdatedAtMs
		task.lastSampleBytes = task.DownloadedSize
	} else {
		task.SpeedBytesPerSecond = 0
	}
	if IsTerminal(to) && task.CompletedAtMs == 0 {
		task.CompletedAtMs = task.UpdatedAtMs
	}
	snapshot := *task
	q.mu.Unlock()

	q.persist(snapshot)
	q.emit(snapshot)
	return snapshot, nil
}

// snapshotOf 返回任务副本。
func (q *Queue) snapshotOf(id string) (Task, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	task, exists := q.tasks[id]
	if !exists {
		return Task{}, false
	}
	return *task, true
}

// shouldEmitProgressLocked 判断进度事件是否应发射（≥250ms 或 ≥1%）。
func (q *Queue) shouldEmitProgressLocked(task Task) bool {
	state, exists := q.progress[task.ID]
	now := task.UpdatedAtMs
	ratio := progressRatio(task)
	if !exists {
		q.progress[task.ID] = &progressState{lastEmitMs: now, lastRatio: ratio}
		return true
	}
	if now-state.lastEmitMs >= progressEmitIntervalMs {
		state.lastEmitMs = now
		state.lastRatio = ratio
		return true
	}
	if ratio-state.lastRatio >= progressEmitDelta || (ratio >= 1 && state.lastRatio < 1) {
		state.lastRatio = ratio
		return true
	}
	return false
}

// progressRatio 计算 0~1 的进度，总大小未知时返回 0。
func progressRatio(task Task) float64 {
	if task.ExpectedSize <= 0 {
		return 0
	}
	ratio := float64(downloadedBytesOf(task)) / float64(task.ExpectedSize)
	if ratio < 0 {
		return 0
	}
	if ratio > 1 {
		return 1
	}
	return ratio
}

// persist 把任务写入存储；失败只记日志（存储是副本，不是真相源）。
func (q *Queue) persist(task Task) {
	q.mu.Lock()
	store := q.store
	q.mu.Unlock()
	if store == nil {
		return
	}
	if err := store.Save(q.ctx, task); err != nil {
		q.options.Logf("download: 任务 %s 落库失败（%s）", task.ID, messageStorageFailed)
	}
}

// emit 发状态变化事件（sink 为 nil 时不发）。
func (q *Queue) emit(task Task) {
	q.emitTask(task, false)
}

// forceEmit 发送聚合事件并跳过进度节流，仅用于父任务聚合字段刚发生关键变化。
func (q *Queue) forceEmit(task Task) {
	q.emitTask(task, true)
}

func (q *Queue) emitTask(task Task, force bool) {
	if q.options.Sink == nil {
		return
	}
	event, ratio, ok := q.aggregateEvent(task)
	if !ok {
		return
	}
	if event.TaskType == TaskTypePlan {
		q.mu.Lock()
		shouldEmit := q.shouldEmitAggregateLocked(event, ratio)
		if force && !shouldEmit {
			q.markAggregateEmittedLocked(event, ratio)
		}
		if !shouldEmit && !force {
			q.mu.Unlock()
			return
		}
		q.mu.Unlock()
	}
	q.options.Sink(event, ratio)
}

// aggregateEvent 把子任务事件归并到所属计划父任务，并返回聚合后的展示状态。
//
// 子任务永远不直接向前端发事件：前端只展示计划父任务。父任务的持久化状态
// 仍负责控制语义（暂停/恢复/取消），事件和视图使用由子任务推导的展示状态。
func (q *Queue) aggregateEvent(task Task) (Task, float64, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	source, exists := q.tasks[task.ID]
	if !exists {
		return task, progressRatio(task), true
	}
	root := source
	if source.ParentTaskID != "" {
		parent, parentExists := q.tasks[source.ParentTaskID]
		if !parentExists {
			return Task{}, 0, false
		}
		root = parent
	}
	if root.TaskType != TaskTypePlan {
		if source.ParentTaskID != "" {
			return Task{}, 0, false
		}
		return *source, progressRatio(*source), true
	}
	children := make([]Task, 0, 8)
	for _, candidate := range q.tasks {
		if candidate.ParentTaskID == root.ID {
			children = append(children, *candidate)
		}
	}
	view := taskToView(*root)
	applyPlanAggregate(&view, *root, children)
	event := *root
	event.State = State(view.State)
	event.SpeedBytesPerSecond = 0
	if view.SpeedBytesPerSecond != nil {
		event.SpeedBytesPerSecond = *view.SpeedBytesPerSecond
	}
	if view.TotalBytes != nil {
		event.ExpectedSize = *view.TotalBytes
	}
	event.DownloadedSize = view.DownloadedBytes
	event.liveDownloaded = 0
	event.UpdatedAtMs = q.now()
	ratio := 0.0
	if view.Progress != nil {
		ratio = *view.Progress
	}
	return event, ratio, true
}

// shouldEmitAggregateLocked 判断聚合事件是否需要发送。
//
// 状态变化必须立即发送；同一状态下的进度按既有 250ms / 1% 规则节流。
// 调用方必须持有 q.mu。
func (q *Queue) shouldEmitAggregateLocked(task Task, ratio float64) bool {
	now := q.now()
	state := q.aggregateProgress[task.ID]
	if state == nil {
		q.aggregateProgress[task.ID] = &progressState{
			lastEmitMs: now,
			lastRatio:  ratio,
			lastState:  task.State,
		}
		return true
	}
	if state.lastState != task.State {
		state.lastState = task.State
		state.lastEmitMs = now
		state.lastRatio = ratio
		return true
	}
	if now-state.lastEmitMs >= progressEmitIntervalMs || ratio-state.lastRatio >= progressEmitDelta {
		state.lastEmitMs = now
		state.lastRatio = ratio
		return true
	}
	return false
}

// markAggregateEmittedLocked 更新聚合事件节流基线，调用方必须持有 q.mu。
func (q *Queue) markAggregateEmittedLocked(task Task, ratio float64) {
	now := q.now()
	state := q.aggregateProgress[task.ID]
	if state == nil {
		state = &progressState{}
		q.aggregateProgress[task.ID] = state
	}
	state.lastEmitMs = now
	state.lastRatio = ratio
	state.lastState = task.State
}

// bumpParent 在子任务进入终态后更新父任务的聚合进度。
func (q *Queue) bumpParent(id string) {
	q.mu.Lock()
	child, exists := q.tasks[id]
	if !exists || child.ParentTaskID == "" {
		q.mu.Unlock()
		return
	}
	parent, parentExists := q.tasks[child.ParentTaskID]
	if !parentExists {
		q.mu.Unlock()
		return
	}
	total, completed, failed, cancelled := 0, 0, 0, 0
	var totalBytes, downloadedBytes int64
	var failureCode, failureMessage string
	for _, candidate := range q.tasks {
		if candidate.ParentTaskID != child.ParentTaskID {
			continue
		}
		total++
		if candidate.ExpectedSize > 0 {
			totalBytes += candidate.ExpectedSize
		}
		if candidate.DownloadedSize > 0 {
			downloadedBytes += candidate.DownloadedSize
		}
		switch candidate.State {
		case StateCompleted:
			completed++
		case StateFailed:
			failed++
			if failureCode == "" {
				failureCode = candidate.ErrorCode
				failureMessage = candidate.ErrorMessageSafe
			}
		case StateCancelled:
			cancelled++
		}
	}
	nowMs := q.now()
	updateSpeedSample(
		&parent.SpeedBytesPerSecond,
		&parent.lastSampleAtMs,
		&parent.lastSampleBytes,
		downloadedBytes,
		nowMs,
	)
	parent.DownloadedSize = int64(completed)
	parent.ExpectedSize = int64(total)
	if total > 0 && completed+failed+cancelled >= total {
		// 父任务的终态按子任务结果聚合：有失败则 failed，全被取消则 cancelled，
		// 否则 completed。这样界面只需看父任务就能判断整批的结局。
		desired := StateCompleted
		switch {
		case failed > 0:
			desired = StateFailed
		case cancelled > 0:
			desired = StateCancelled
		}
		// 已完成计划在收尾时可能被后来的清理取消子任务。若父任务此时仍是
		// completed，应允许按真实子任务结果降为 failed/cancelled；其它终态
		// 不回退（尤其失败原因不能被后来的取消抹掉）。
		if !IsTerminal(parent.State) || (parent.State == StateCompleted && desired != StateCompleted) {
			parent.State = desired
			if desired == StateFailed {
				parent.ErrorCode = failureCode
				parent.ErrorMessageSafe = failureMessage
			} else {
				parent.ErrorCode = ""
				parent.ErrorMessageSafe = ""
			}
			parent.UpdatedAtMs = q.now()
			parent.CompletedAtMs = parent.UpdatedAtMs
			parent.SpeedBytesPerSecond = 0
		}
	}
	parent.UpdatedAtMs = q.now()
	snapshot := *parent
	shouldEmit := IsTerminal(snapshot.State) || q.shouldEmitProgressLocked(snapshot)
	q.mu.Unlock()

	q.persist(snapshot)
	if shouldEmit {
		// 子任务完成时，applyTransition 已先发过一次聚合事件；此时父任务的
		// 完成计数与失败原因刚刚更新，必须强制再发一次，不能被节流吞掉。
		q.forceEmit(snapshot)
	}
}

// updateSpeedSample 以固定时间窗口更新速度。
//
// 采样窗口未满时只累计字节，不刷新基线；窗口满后按实际窗口内的字节增量
// 计算速度，并做一次指数平滑。这样并发小文件不会因为完成时间过于接近
// 而被误算成极高的瞬时速度。
func updateSpeedSample(speed *int64, lastSampleAtMs *int64, lastSampleBytes *int64, downloadedBytes int64, nowMs int64) {
	if speed == nil || lastSampleAtMs == nil || lastSampleBytes == nil {
		return
	}
	if *lastSampleAtMs <= 0 {
		*lastSampleAtMs = nowMs
		*lastSampleBytes = downloadedBytes
		return
	}
	elapsedMs := nowMs - *lastSampleAtMs
	if elapsedMs < speedSampleIntervalMs {
		return
	}
	delta := downloadedBytes - *lastSampleBytes
	if delta <= 0 {
		*speed = 0
	} else {
		instant := delta * 1000 / elapsedMs
		if *speed <= 0 {
			*speed = instant
		} else {
			*speed = (*speed*3 + instant) / 4
		}
	}
	*lastSampleAtMs = nowMs
	*lastSampleBytes = downloadedBytes
}

// EnqueuePlan 按安装计划创建父任务与全部子任务，并返回父任务受理结果。
//
// 去重规则（卡面第 3 条）：同一 targetRelPath + expectedSHA256 且已处于
// downloading / verifying / committing 的制品不再重复入队，返回已有计划任务。
func (q *Queue) EnqueuePlan(ctx context.Context, req StartDownloadPlanRequest) (TaskAccepted, *Error) {
	if strings.TrimSpace(req.VersionID) == "" {
		return TaskAccepted{}, newInputError(ErrorCodePlan, messageVersionIDEmpty)
	}
	planSource := q.options.PlanSource
	if planSource == nil {
		return TaskAccepted{}, newInputError(ErrorCodePlan, messagePlanSourceMissing)
	}
	plan, planErr := planSource(ctx, req)
	if planErr != nil {
		return TaskAccepted{}, planErr
	}
	return q.EnqueueTransferPlan(ctx, req, plan)
}

// EnqueueTransferPlan accepts a backend-only plan; URLs never cross Wails bindings.
func (q *Queue) EnqueueTransferPlan(ctx context.Context, req StartDownloadPlanRequest, plan TransferPlan) (TaskAccepted, *Error) {
	q.enqueueMu.Lock()
	defer q.enqueueMu.Unlock()
	if len(plan.Items) == 0 {
		return TaskAccepted{}, newInputError(ErrorCodePlan, messagePlanEmpty)
	}
	if req.PlanHash != "" && plan.PlanHash != "" && req.PlanHash != plan.PlanHash {
		return TaskAccepted{}, newInputError(ErrorCodePlan, messagePlanHashMismatch)
	}

	now := q.now()
	parentID := newTaskID(now)
	operationID := firstNonEmpty(req.OperationID, plan.OperationID)

	// 去重与路径校验：任何一条计划不合法都整体拒绝，避免半个计划落地。
	q.mu.Lock()
	for _, existing := range q.tasks {
		if !q.ownedPlans[existing.ID] || existing.TaskType != TaskTypePlan || IsTerminal(existing.State) || existing.VersionID != req.VersionID || existing.PlanHash != plan.PlanHash {
			continue
		}
		// A shared library is not sufficient to reuse an unrelated version's plan.
		matches := 0
		for _, child := range q.tasks {
			if child.ParentTaskID != existing.ID {
				continue
			}
			for _, item := range plan.Items {
				if child.TargetRelPath == item.TargetRelPath && child.ExpectedSHA1 == item.ExpectedSHA1 && child.ExpectedSHA256 == item.ExpectedSHA256 && child.ExpectedSize == item.ExpectedSize {
					matches++
					break
				}
			}
		}
		if matches == len(plan.Items) && int(existing.ExpectedSize) == len(plan.Items) {
			accepted := TaskAccepted{TaskID: existing.ID, State: string(existing.State), Duplicate: true, CreatedAtMs: existing.CreatedAtMs}
			q.mu.Unlock()
			return accepted, nil
		}
	}
	q.mu.Unlock()

	for _, item := range plan.Items {
		if _, validateErr := artifact.ValidateRelativePath(item.TargetRelPath); validateErr != nil {
			return TaskAccepted{}, newInputError(ErrorCodePlan, messagePlanHashMismatch)
		}
	}

	parent := &Task{
		ID:              parentID,
		TaskType:        TaskTypePlan,
		State:           StateQueued,
		TargetKind:      normalizeTargetKind(req.TargetKind),
		PlanHash:        plan.PlanHash,
		ExpectedSize:    int64(len(plan.Items)),
		CreatedAtMs:     now,
		UpdatedAtMs:     now,
		VersionID:       req.VersionID,
		OperationID:     operationID,
		SourceURI:       "",
		TargetRelPath:   "",
		DownloadedSize:  0,
		lastSampleAtMs:  now,
		lastSampleBytes: 0,
	}

	children := make([]Task, 0, len(plan.Items))
	for index, item := range plan.Items {
		child := Task{
			ID:             newTaskID(now + int64(index) + 1),
			ParentTaskID:   parentID,
			ArtifactID:     item.ArtifactID,
			TaskType:       item.TaskType,
			State:          StateQueued,
			SourceURI:      item.SourceURI,
			TargetRelPath:  item.TargetRelPath,
			TargetKind:     normalizeTargetKind(firstNonEmpty(item.TargetKind, req.TargetKind)),
			ExpectedSize:   item.ExpectedSize,
			ExpectedSHA1:   item.ExpectedSHA1,
			ExpectedSHA256: item.ExpectedSHA256,
			PlanHash:       plan.PlanHash,
			CreatedAtMs:    now + int64(index) + 1,
			UpdatedAtMs:    now + int64(index) + 1,
			VersionID:      req.VersionID,
			OperationID:    operationID,
		}
		children = append(children, child)
	}

	q.mu.Lock()
	if q.closed {
		q.mu.Unlock()
		return TaskAccepted{}, newInputError(ErrorCodeState, messageQueueClosed)
	}
	q.tasks[parent.ID] = parent
	q.ownedPlans[parent.ID] = true
	q.seq[parent.ID] = now<<16 + int64(len(q.seq))
	for index := range children {
		copied := children[index]
		q.tasks[copied.ID] = &copied
		// 父任务不进入待调度列表：它只聚合子任务进度，不传输任何字节。
		q.enqueuePendingLocked(copied.ID)
	}
	parentSnapshot := *parent
	childSnapshots := make([]Task, len(children))
	copy(childSnapshots, children)
	q.mu.Unlock()

	q.persist(parentSnapshot)
	q.emit(parentSnapshot)
	for index := range childSnapshots {
		q.persist(childSnapshots[index])
		q.emit(childSnapshots[index])
	}
	q.kickLoop()

	return TaskAccepted{
		TaskID:      parentID,
		State:       string(StateQueued),
		Duplicate:   false,
		CreatedAtMs: now,
	}, nil
}

// parentOrSelf 在去重命中时返回父任务 ID（若有），否则返回自身。
func parentOrSelf(parent string, id string) string {
	if parent != "" {
		return parent
	}
	return id
}

// normalizeTargetKind 收敛目标类别取值。
func normalizeTargetKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case TargetKindVersion:
		return TargetKindVersion
	default:
		return TargetKindShared
	}
}

// firstNonEmpty 返回第一个非空字符串。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// isInFlightState 判断状态是否属于「去重生效」的运行中状态。
func isInFlightState(state State) bool {
	switch state {
	case StateDownloading, StateVerifying, StateCommitting:
		return true
	default:
		return false
	}
}

// Pause 暂停任务。
func (q *Queue) Pause(id string) (DownloadTaskView, *Error) {
	if view, err, handled := q.planAction(id, "pause"); handled {
		return view, err
	}
	if strings.TrimSpace(id) == "" {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskIDEmpty)
	}
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskNotFound)
	}
	current := task.State
	q.mu.Unlock()

	if !CanPause(current) {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageStateNotAllowed)
	}
	if _, transitionErr := q.applyTransition(id, StatePaused); transitionErr != nil {
		return DownloadTaskView{}, transitionErr
	}
	q.stopWorker(id)
	return q.viewOf(id)
}

// Resume 恢复被暂停的任务：paused → queued 重新排队。
func (q *Queue) Resume(id string) (DownloadTaskView, *Error) {
	if view, err, handled := q.planAction(id, "resume"); handled {
		return view, err
	}
	if strings.TrimSpace(id) == "" {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskIDEmpty)
	}
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskNotFound)
	}
	current := task.State
	q.mu.Unlock()

	if !CanResume(current) {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageStateNotAllowed)
	}
	if _, transitionErr := q.applyTransition(id, StateQueued); transitionErr != nil {
		return DownloadTaskView{}, transitionErr
	}
	q.mu.Lock()
	q.enqueuePendingLocked(id)
	q.mu.Unlock()
	// 先构造 queued 视图再唤醒调度循环，避免调度器抢先把状态推进到
	// resolving 后导致本次调用返回的视图与“已恢复至 queued”的契约不一致。
	view, viewErr := q.viewOf(id)
	q.kickLoop()
	return view, viewErr
}

// Cancel 取消任务。
//
// 与暂停的区别：取消是终态（cancelled），已下载字节不再续用；
// 提交阶段不可取消，返回 DOWNLOAD_CANCEL_001。
func (q *Queue) Cancel(id string) (DownloadTaskView, *Error) {
	if view, err, handled := q.planAction(id, "cancel"); handled {
		return view, err
	}
	if strings.TrimSpace(id) == "" {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskIDEmpty)
	}
	q.mu.Lock()
	task, exists := q.tasks[id]
	if !exists {
		q.mu.Unlock()
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskNotFound)
	}
	current := task.State
	q.mu.Unlock()

	if current == StateCommitting {
		return DownloadTaskView{}, newInputError(ErrorCodeCancel, messageCancelDuringCommit)
	}
	if IsTerminal(current) || !CanCancel(current) {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageStateNotAllowed)
	}
	if _, transitionErr := q.applyTransition(id, StateCancelled); transitionErr != nil {
		return DownloadTaskView{}, transitionErr
	}
	q.stopWorker(id)
	q.bumpParent(id)
	return q.viewOf(id)
}

// stopWorker 取消指定任务的运行上下文（若在运行）。
func (q *Queue) stopWorker(id string) {
	q.mu.Lock()
	cancel := q.cancels[id]
	q.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// Get 返回单个任务视图。
func (q *Queue) Get(id string) (DownloadTaskView, *Error) {
	if strings.TrimSpace(id) == "" {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskIDEmpty)
	}
	return q.viewOf(id)
}

// viewOf 构造任务视图。
func (q *Queue) viewOf(id string) (DownloadTaskView, *Error) {
	snapshot, exists := q.snapshotOf(id)
	if !exists {
		return DownloadTaskView{}, newInputError(ErrorCodeState, messageTaskNotFound)
	}
	view := buildTaskView(snapshot, q.childrenOf(id))
	return view, nil
}

// buildTaskView 构造单条任务视图；计划任务额外聚合子任务字段。
func buildTaskView(task Task, children []Task) DownloadTaskView {
	view := taskToView(task)
	if task.TaskType == TaskTypePlan {
		applyPlanAggregate(&view, task, children)
		return view
	}
	view.ArtifactCount = 1
	if task.State == StateCompleted {
		view.CompletedCount = 1
	}
	return view
}

// childrenOf 返回某个父任务的全部子任务快照。
func (q *Queue) childrenOf(parentID string) []Task {
	q.mu.Lock()
	defer q.mu.Unlock()
	children := make([]Task, 0)
	for _, task := range q.tasks {
		if task.ParentTaskID == parentID {
			children = append(children, *task)
		}
	}
	return children
}

// applyPlanAggregate 用子任务的真实字节数与速度填充父任务视图。
//
// 父任务的 ExpectedSize / DownloadedSize 被 bumpParent 复用为「制品总数 /
// 已完成数」，因此字节信息必须从子任务求和，不能读父任务本身。
func applyPlanAggregate(view *DownloadTaskView, parent Task, children []Task) {
	view.ArtifactCount = int(parent.ExpectedSize)
	view.CompletedCount = int(parent.DownloadedSize)
	// 父任务本身不调度也不传输，对外展示的状态与速率必须由子任务推导。
	// 持久化的 parent.State 仍用于暂停/恢复/取消等控制语义，二者不能混用。
	view.State = string(effectivePlanState(parent, children))
	view.SpeedBytesPerSecond = nil
	view.SourceProvider, view.SourceFallback = aggregatePlanSource(children)
	if len(children) == 0 {
		view.TotalBytes = nil
		view.DownloadedBytes = 0
		view.Progress = nil
		return
	}
	var totalBytes, downloadedBytes, speedBytes int64
	for _, child := range children {
		if child.ExpectedSize > 0 {
			totalBytes += child.ExpectedSize
		}
		if downloaded := downloadedBytesOf(child); downloaded > 0 {
			downloadedBytes += downloaded
		}
		if child.State == StateDownloading && child.SpeedBytesPerSecond > 0 {
			speedBytes += child.SpeedBytesPerSecond
		}
	}
	if speedBytes > 0 && !IsTerminal(State(view.State)) {
		speed := speedBytes
		view.SpeedBytesPerSecond = &speed
	}
	if totalBytes > 0 {
		view.TotalBytes = &totalBytes
		view.DownloadedBytes = downloadedBytes
		progress := float64(downloadedBytes) / float64(totalBytes)
		if progress < 0 {
			progress = 0
		}
		if progress > 1 {
			progress = 1
		}
		view.Progress = &progress
	} else {
		view.TotalBytes = nil
		view.DownloadedBytes = 0
		view.Progress = nil
		if view.ArtifactCount > 0 {
			progress := float64(view.CompletedCount) / float64(view.ArtifactCount)
			view.Progress = &progress
		}
	}
}

// aggregatePlanSource 把子任务的实际来源聚合成父任务展示值。
func aggregatePlanSource(children []Task) (string, bool) {
	hasOfficial := false
	hasBMCLAPI := false
	fallback := false
	for _, child := range children {
		switch child.SourceProvider {
		case "official":
			hasOfficial = true
		case "bmclapi":
			hasBMCLAPI = true
		}
		if child.SourceFallback {
			fallback = true
		}
	}
	switch {
	case hasOfficial && hasBMCLAPI:
		return "mixed", fallback
	case hasBMCLAPI:
		return "bmclapi", fallback
	case hasOfficial:
		return "official", fallback
	default:
		return "", fallback
	}
}

// effectivePlanState 根据子任务推导计划父任务的展示状态。
//
// 父任务不参与调度，因此自己的 queued 只表示「计划已入队」。只要任一子任务
// 正在传输，就应展示下载中；同阶段优先级以用户最关心的活动为准：
// downloading > verifying > committing > resolving。
func effectivePlanState(parent Task, children []Task) State {
	if IsTerminal(parent.State) {
		return parent.State
	}
	if len(children) == 0 {
		return parent.State
	}
	hasQueued := false
	hasPaused := false
	completed, failed, cancelled := 0, 0, 0
	active := State("")
	setActive := func(candidate State) {
		rank := func(state State) int {
			switch state {
			case StateDownloading:
				return 4
			case StateVerifying:
				return 3
			case StateCommitting:
				return 2
			case StateResolving:
				return 1
			default:
				return 0
			}
		}
		if rank(candidate) > rank(active) {
			active = candidate
		}
	}
	for _, child := range children {
		switch child.State {
		case StateQueued:
			hasQueued = true
		case StatePaused:
			hasPaused = true
		case StateResolving, StateDownloading, StateVerifying, StateCommitting:
			setActive(child.State)
		case StateCompleted:
			completed++
		case StateFailed:
			failed++
		case StateCancelled:
			cancelled++
		}
	}
	if active != "" {
		return active
	}
	if hasQueued {
		return StateQueued
	}
	if hasPaused {
		return StatePaused
	}
	if completed+failed+cancelled == len(children) {
		if failed > 0 {
			return StateFailed
		}
		if cancelled > 0 {
			return StateCancelled
		}
		return StateCompleted
	}
	return parent.State
}

// ClearCompleted 删除所有已结束任务（completed / failed / cancelled）及其持久化记录。
func (q *Queue) ClearCompleted(ctx context.Context) int {
	q.mu.Lock()
	ids := make([]string, 0)
	for id, task := range q.tasks {
		if IsTerminal(task.State) {
			ids = append(ids, id)
			delete(q.tasks, id)
			delete(q.seq, id)
			delete(q.progress, id)
			delete(q.aggregateProgress, id)
			delete(q.ownedPlans, id)
		}
	}
	store := q.store
	q.mu.Unlock()

	if store != nil {
		for _, id := range ids {
			_ = store.Delete(ctx, id)
		}
	}
	return len(ids)
}

// CancelOperation 取消某个操作组下未结束的计划任务。
//
// 返回实际取消的计划任务数量；没有匹配任务时返回 0。
func (q *Queue) CancelOperation(operationID string) int {
	if strings.TrimSpace(operationID) == "" {
		return 0
	}
	q.mu.Lock()
	planIDs := make([]string, 0)
	childIDs := make([]string, 0)
	for id, task := range q.tasks {
		if task.OperationID != operationID || IsTerminal(task.State) {
			continue
		}
		if task.TaskType == TaskTypePlan {
			planIDs = append(planIDs, id)
		} else {
			childIDs = append(childIDs, id)
		}
	}
	q.mu.Unlock()
	sort.Strings(planIDs)
	sort.Strings(childIDs)

	cancelledPlans := 0
	for _, id := range planIDs {
		if _, err := q.Cancel(id); err == nil {
			cancelledPlans++
		}
	}

	// 收尾清理：计划取消可能因为某个子任务正处于 committing 而被拒绝，
	// 或者历史恢复出的任务没有可聚合的父任务。此时仍须把尚未开始/可取消的
	// 子任务（尤其 queued）直接收敛到 cancelled，避免它们永久留在队列计数里。
	for _, id := range childIDs {
		snapshot, exists := q.snapshotOf(id)
		if !exists || IsTerminal(snapshot.State) || snapshot.State == StateCommitting {
			continue
		}
		if ValidateTransition(snapshot.State, StateCancelled) != nil {
			continue
		}
		if _, err := q.applyTransition(id, StateCancelled); err == nil {
			q.stopWorker(id)
			q.bumpParent(id)
		}
	}
	// 计划本身若仍是非终态（其子任务已在上面逐个取消），也要落到 cancelled。
	for _, id := range planIDs {
		snapshot, exists := q.snapshotOf(id)
		if !exists || IsTerminal(snapshot.State) {
			continue
		}
		if _, err := q.applyTransition(id, StateCancelled); err == nil {
			q.stopWorker(id)
			cancelledPlans++
		}
	}
	return cancelledPlans
}

// List 返回任务列表（内存过滤 + 排序 + 分页）。
func (q *Queue) List(filter DownloadTaskFilter) DownloadTaskList {
	q.mu.Lock()
	allTasks := make([]Task, 0, len(q.tasks))
	childrenByParent := make(map[string][]Task, 8)
	for _, task := range q.tasks {
		allTasks = append(allTasks, *task)
		if task.ParentTaskID != "" {
			childrenByParent[task.ParentTaskID] = append(childrenByParent[task.ParentTaskID], *task)
		}
	}
	q.mu.Unlock()

	stateSet := make(map[string]bool, len(filter.States))
	for _, state := range filter.States {
		stateSet[state] = true
	}
	views := make([]DownloadTaskView, 0, len(allTasks))
	for _, task := range allTasks {
		if filter.ParentsOnly && task.ParentTaskID != "" {
			continue
		}
		if filter.VersionID != "" && task.VersionID != filter.VersionID {
			continue
		}
		view := buildTaskView(task, childrenByParent[task.ID])
		if len(stateSet) > 0 && !stateSet[view.State] {
			continue
		}
		views = append(views, view)
	}

	sort.SliceStable(views, func(i, j int) bool {
		iTerminal := IsTerminal(State(views[i].State))
		jTerminal := IsTerminal(State(views[j].State))
		if iTerminal != jTerminal {
			return !iTerminal
		}
		if views[i].CreatedAtMs != views[j].CreatedAtMs {
			return views[i].CreatedAtMs > views[j].CreatedAtMs
		}
		return views[i].ID < views[j].ID
	})
	total := len(views)
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = maxListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	if offset >= total {
		return DownloadTaskList{Tasks: []DownloadTaskView{}, Total: total}
	}
	end := offset + limit
	if end > total {
		end = total
	}
	return DownloadTaskList{Tasks: views[offset:end], Total: total}
}

// newTaskID 生成任务标识（时间戳 + 随机后缀，避免同一毫秒碰撞）。
func newTaskID(nowMs int64) string {
	return fmt.Sprintf("%d-%s", nowMs, randomHex(4))
}

// randomHex 生成 n 字节的随机十六进制串（2n 个字符）。
//
// 用 crypto/rand 而不是时间戳自增：任务 ID 会出现在日志与事件载荷里，
// 可预测的 ID 会让「猜一个 ID 操作别人的任务」变容易（P3 之后再接实例隔离）。
func randomHex(n int) string {
	buffer := make([]byte, n)
	if _, err := rand.Read(buffer); err != nil {
		// 随机源不可用时退回时间戳，保证 ID 仍然唯一且不阻塞调度。
		return fmt.Sprintf("%016x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buffer)
}
