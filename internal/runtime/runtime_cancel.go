package runtime

import (
	"context"
	"strings"
	"sync"
)

// runtimeInstallCancelHandle 是一次活动安装登记项的句柄。
//
// 句柄只能注销自己的登记项：同一个 taskID 上并发发起的多次安装共用该 taskID
// （taskID 由 runtimeId 派生），不能因为其中一次结束就把另一次的取消句柄也删掉。
type runtimeInstallCancelHandle struct {
	registry *runtimeInstallCancelRegistry
	taskID   string
	once     sync.Once
}

// runtimeInstallCancelRegistry 是进程内的活动安装登记表。
//
// 只保存取消函数，不跨进程、不持久化：安装结束后句柄随 defer 注销。
type runtimeInstallCancelRegistry struct {
	mu     sync.Mutex
	active map[string]map[*runtimeInstallCancelHandle]context.CancelFunc
}

// runtimeInstallCancels 是包级活动安装表，由互斥锁保护。
var runtimeInstallCancels = &runtimeInstallCancelRegistry{
	active: make(map[string]map[*runtimeInstallCancelHandle]context.CancelFunc),
}

// register 为 taskID 登记一个取消函数，并返回可注销自己的句柄。
//
// 同一个 taskID 允许多个活动项并存：取消时全部生效，注销时互不影响。
func (r *runtimeInstallCancelRegistry) register(taskID string, cancel context.CancelFunc) *runtimeInstallCancelHandle {
	handle := &runtimeInstallCancelHandle{registry: r, taskID: taskID}
	if cancel == nil {
		cancel = func() {}
	}
	r.mu.Lock()
	if r.active == nil {
		r.active = make(map[string]map[*runtimeInstallCancelHandle]context.CancelFunc)
	}
	entries := r.active[taskID]
	if entries == nil {
		entries = make(map[*runtimeInstallCancelHandle]context.CancelFunc)
		r.active[taskID] = entries
	}
	entries[handle] = cancel
	r.mu.Unlock()
	return handle
}

// release 注销句柄对应的登记项；重复调用安全。
func (h *runtimeInstallCancelHandle) release() {
	if h == nil || h.registry == nil {
		return
	}
	h.once.Do(func() {
		r := h.registry
		r.mu.Lock()
		entries := r.active[h.taskID]
		delete(entries, h)
		if len(entries) == 0 {
			delete(r.active, h.taskID)
		}
		r.mu.Unlock()
	})
}

// cancel 同步调用该 taskID 下所有活动安装的取消函数。
//
// 取消函数在锁外调用，避免未来取消函数回查登记表时造成死锁。
// 返回是否存在活动项；不存在时调用方按幂等成功处理。
func (r *runtimeInstallCancelRegistry) cancel(taskID string) bool {
	r.mu.Lock()
	entries := r.active[taskID]
	if len(entries) == 0 {
		r.mu.Unlock()
		return false
	}
	cancels := make([]context.CancelFunc, 0, len(entries))
	for _, cancel := range entries {
		cancels = append(cancels, cancel)
	}
	r.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
	return true
}

// contains 判断 taskID 当前是否还有活动登记项（测试与诊断用）。
func (r *runtimeInstallCancelRegistry) contains(taskID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.active[taskID]) > 0
}

// total 返回活动登记项总数（测试用）。
func (r *runtimeInstallCancelRegistry) total() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, entries := range r.active {
		count += len(entries)
	}
	return count
}

// runtimeInstallCancelledError 构造「用户取消安装」的稳定错误。
//
// 取消是用户主动操作，不属于网络失败或超时：不可重试，文案与失败路径区分。
func runtimeInstallCancelledError() *AppError {
	return newInputError(ErrorCodeRuntimeInstallCancelled, messageRuntimeInstallCancelled)
}

// isRuntimeInstallCancelled 判断一次安装错误是否应归类为用户取消。
//
// 优先看安装 context：取消可能与网络错误竞态同时发生，只要 context 已被用户
// 取消，就统一上报 cancelled，避免把取消误报成超时/网络失败。超时是
// context.DeadlineExceeded，不会命中这里。
func isRuntimeInstallCancelled(ctx context.Context, appErr *AppError) bool {
	if isContextCancelled(ctx) {
		return true
	}
	return appErr != nil && appErr.Code == ErrorCodeRuntimeInstallCancelled
}

// isContextCancelled 判断 context 是否由 Cancel 主动取消（而非超时）。
func isContextCancelled(ctx context.Context) bool {
	return ctx != nil && ctx.Err() == context.Canceled
}

// detachRuntimeInstallCancel 返回一个不再响应取消信号、但保留原 deadline 的 context。
//
// 进入校验/解压/提交阶段后必须忽略取消：中途中止解压或 rename 会留下不可预期的
// 状态。这里只去掉 Cancel 信号，原安装的 30 分钟总超时仍然有效。
func detachRuntimeInstallCancel(ctx context.Context) (context.Context, context.CancelFunc) {
	detached := context.WithoutCancel(ctx)
	if deadline, ok := ctx.Deadline(); ok {
		return context.WithDeadline(detached, deadline)
	}
	return context.WithCancel(detached)
}

// cancelRuntimeInstall 处理来自服务层的取消请求。
//
// taskID 为空属于输入错误；未知/已完成/已进入提交阶段的 taskID 幂等返回 nil。
func cancelRuntimeInstall(taskID string) *AppError {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return newInputError(ErrorCodeRuntimeInstall, messageRuntimeInstallTaskRequired)
	}
	// 未找到活动项时直接返回 nil：前端只在 downloading 显示取消按钮，
	// 点击与安装完成/进入提交阶段的竞态不应被当成错误。
	runtimeInstallCancels.cancel(taskID)
	return nil
}
