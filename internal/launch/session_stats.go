package launch

// 真实游玩记录：以 Cmd.Wait() 返回作为结束依据，在 finalize 中上报一次。
//
// launch 包不直接依赖 instance 包（避免循环依赖）：装配层/实例包通过
// SetPlaySessionRecorder 注入持久化函数。回调只在进程确实启动并退出后调用，
// 启动失败不会产生游玩时长，也不会覆盖 lastPlayedMs。

// PlaySessionRecord 是一次已结束的游戏会话统计。
type PlaySessionRecord struct {
	InstanceID      string
	LaunchID        string
	VersionID       string
	StartedAtMs     int64
	EndedAtMs       int64
	PlayTimeSeconds int64
	Outcome         string
	StopReason      string
	StopResult      string
	ExitCode        int
	HasExitCode     bool
}

var playSessionRecorder func(PlaySessionRecord)

// SetPlaySessionRecorder 注入游玩记录持久化函数；nil 表示停用。
func SetPlaySessionRecorder(recorder func(PlaySessionRecord)) {
	playSessionRecorder = recorder
}

// buildPlaySessionRecord 在持有 record.mu 时构造会话记录。
//
// 没有启动时间（进程未真正创建）或结束时间异常时返回 false：启动失败不计入
// 游玩时长，也不更新最后启动时间。
func buildPlaySessionRecord(record *launchRecord) (PlaySessionRecord, bool) {
	if record == nil || record.instanceID == "" || record.startedAtMs <= 0 || record.endedAtMs < record.startedAtMs {
		return PlaySessionRecord{}, false
	}
	seconds := (record.endedAtMs - record.startedAtMs) / 1000
	if seconds < 0 {
		seconds = 0
	}
	return PlaySessionRecord{
		InstanceID:      record.instanceID,
		LaunchID:        record.launchID,
		VersionID:       record.versionID,
		StartedAtMs:     record.startedAtMs,
		EndedAtMs:       record.endedAtMs,
		PlayTimeSeconds: seconds,
		Outcome:         record.outcome,
		StopReason:      record.stopReason,
		StopResult:      record.stopResult,
		ExitCode:        record.exitCode,
		HasExitCode:     record.hasExitCode,
	}, true
}

// emitPlaySessionRecord 在释放启动记录锁之后调用注入的持久化函数，避免持锁执行
// 数据库/磁盘写入或回调重入。
func emitPlaySessionRecord(record PlaySessionRecord) {
	if recorder := playSessionRecorder; recorder != nil {
		recorder(record)
	}
}
