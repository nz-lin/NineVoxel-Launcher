package instance

import (
	"strings"

	"example.com/ninevoxel/launcher/internal/launch"
)

// 真实游玩统计持久化：由 launch supervisor 在 Cmd.Wait() 返回并收尾成功后
// 通过注入回调调用。数据写入实例自己的 instance.json 与 SQLite 索引，重启后
// 仍可读取；启动失败（进程未创建）不会调用本函数，因此不会污染统计。

// RecordPlaySession 记录一次已结束的游戏会话。
func (s *instanceBackend) RecordPlaySession(record launch.PlaySessionRecord) error {
	instanceID := strings.TrimSpace(record.InstanceID)
	if instanceID == "" || record.StartedAtMs <= 0 || record.EndedAtMs < record.StartedAtMs {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return err
	}
	item, err := s.getLocked(instanceID)
	if err != nil {
		// 实例已在游戏运行期间被移除/归档：忽略统计写入，不阻塞退出路径。
		return err
	}
	// lastPlayedMs 记录最近一次启动时间（用于卡片与排序）；结束时间只参与时长计算。
	item.LastPlayedMS = record.StartedAtMs
	if record.PlayTimeSeconds > 0 {
		item.PlayTimeSeconds += record.PlayTimeSeconds
	}
	outcome := strings.TrimSpace(record.Outcome)
	if outcome == launch.OutcomeStoppedByUser && record.StopResult == launch.StopResultKilled {
		outcome = "force_killed"
	}
	if outcome != "" {
		item.LastOutcome = outcome
	}
	return s.saveLocked(item)
}
