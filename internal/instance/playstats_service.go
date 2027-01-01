package instance

import (
	"example.com/ninevoxel/launcher/internal/launch"
)

// PlayStatsService 是游玩统计子域服务：把一次已结束的游戏会话累加到实例记录。
//
// 子域服务共享进程内唯一的实例后端（数据库、锁与工作线程），对外只暴露本子域的方法，
// 可经 NewPlayStatsService 用显式依赖独立构造并用假依赖单测。
type PlayStatsService struct {
	backend *instanceBackend
}

// NewPlayStatsService 用显式依赖独立构造游玩统计子域服务。
func NewPlayStatsService(deps Deps) *PlayStatsService {
	return &PlayStatsService{backend: newBackend(deps)}
}

// newPlayStatsService 用共享后端构造子域服务（供 InstanceService 壳装配）。
func newPlayStatsService(backend *instanceBackend) *PlayStatsService {
	return &PlayStatsService{backend: backend}
}

// RecordPlaySession 记录一次已结束的游戏会话。
func (s *PlayStatsService) RecordPlaySession(record launch.PlaySessionRecord) error {
	return s.backend.RecordPlaySession(record)
}
