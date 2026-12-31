package content

import (
	"context"
	"sync"
)

// taskRegistry 聚合内容安装任务的可观察状态与生命周期计数。
//
// 匿名嵌入 Service 后，既有对 tasksMu/tasks/... 的访问通过字段提升保持
// 不变；新增任务相关逻辑应优先作为本类型的方法补充。
type taskRegistry struct {
	// tasksMu 保护任务表与事件序号。
	tasksMu sync.Mutex
	// tasks 为任务 ID → 任务快照；taskOrder 维持展示顺序。
	tasks       map[string]*ContentTask
	taskOrder   []string
	taskCancels map[string]context.CancelFunc
	taskDone    map[string]chan struct{}
	taskSeq     uint64
	// taskEventSeq 是任务状态事件的全局单调序号（受 tasksMu 保护）。
	taskEventSeq int64
	// taskWG 跟踪后台内容任务，退出时等待它们响应取消并完成清理。
	taskWG sync.WaitGroup
	// closing 为 true 后不再接受新任务。
	closing bool
}
