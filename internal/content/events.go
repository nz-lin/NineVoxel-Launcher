package content

import (
	"sync"

	"example.com/ninevoxel/launcher/internal/events"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// EventContentTaskChanged 表示内容安装任务的阶段、进度或状态发生变化。
const EventContentTaskChanged = "content.task.changed.v1"

// ContentTaskChangedPayload 是 `content.task.changed.v1` 的载荷。
//
// 载荷只包含渲染任务面板所需的最小字段；前端收到事件后按 taskId 调用
// GetContentTask 取完整快照，避免把完整结果对象塞进高频进度事件。
type ContentTaskChangedPayload struct {
	TaskID      string `json:"taskId"`
	InstanceID  string `json:"instanceId"`
	ProjectID   string `json:"projectId"`
	Kind        string `json:"kind"`
	VersionID   string `json:"versionId,omitempty"`
	Phase       string `json:"phase"`
	Status      string `json:"status"`
	Current     int    `json:"current"`
	Total       int    `json:"total"`
	Error       string `json:"error,omitempty"`
	UpdatedAtMs int64  `json:"updatedAtMs"`
	// Sequence 为任务状态变化的单调序号（递增）；旧事件可据此丢弃。
	Sequence int64 `json:"sequence"`
}

var (
	contentEmitterOnce sync.Once
	contentEmitter     *events.Emitter
	// contentTaskEventSink 是测试注入的事件观察点；生产保持 nil。
	contentTaskEventSink func(ContentTaskChangedPayload)
)

// contentTaskEmitter 返回惰性绑定当前 Wails 应用的事件发射器。
func contentTaskEmitter() *events.Emitter {
	contentEmitterOnce.Do(func() {
		contentEmitter = events.NewEmitter()
		if app := application.Get(); app != nil {
			contentEmitter.BindApp(app)
		}
	})
	return contentEmitter
}

// emitContentTaskChanged 发射任务状态变化事件；发射失败只影响即时刷新，
// 前端仍有首次读取与补偿轮询兜底，不中断任务本身。
func emitContentTaskChanged(task ContentTask) {
	payload := ContentTaskChangedPayload{
		TaskID:      task.TaskID,
		InstanceID:  task.InstanceID,
		ProjectID:   task.ProjectID,
		Kind:        task.Kind,
		VersionID:   task.VersionID,
		Phase:       task.Phase,
		Status:      task.Status,
		Current:     task.Current,
		Total:       task.Total,
		Error:       task.Error,
		UpdatedAtMs: task.UpdatedAtMs,
		Sequence:    task.Sequence,
	}
	if contentTaskEventSink != nil {
		contentTaskEventSink(payload)
		return
	}
	emitter := contentTaskEmitter()
	if emitter == nil {
		return
	}
	_, _ = events.Emit(emitter, EventContentTaskChanged, payload)
}
