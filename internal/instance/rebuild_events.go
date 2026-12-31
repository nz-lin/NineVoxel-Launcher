// 本文件实现核心重建的进度上报。
//
// 为什么需要它：RebuildCoreForUser 是一次同步绑定调用，重建真实数据要数分钟。
// 没有中间事件，前端只能显示一个不动的「重建中」，用户既不知道还要多久，
// 也无法区分「在干活」与「卡死了」。
package instance

import (
	"example.com/ninevoxel/launcher/internal/events"
)

// emitRebuildProgress 上报一次重建进度。
//
// 发射失败被刻意忽略：调用方处在重建的关键路径上，进度事件丢失只影响观感，
// 让它去中断重建是本末倒置。发射器由组合根注入并经 BindApp 绑定，未绑定时
// Emit 只返回错误、不会 panic。
func (s *InstanceService) emitRebuildProgress(phase string, progress float64) {
	if s == nil || s.rebuildEmitter == nil {
		return
	}
	_, _ = events.Emit(s.rebuildEmitter, events.EventCoreRebuildProgress, events.CoreRebuildProgressPayload{
		Phase:    phase,
		Progress: progress,
	})
}
