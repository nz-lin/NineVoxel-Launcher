package launch

import "testing"

// TestPlaySessionRecordRequiresRealProcessStartAndCapturesOutcome 验证游玩记录
// 只会在进程真实启动并退出后生成；启动失败（无开始时间）不计入统计，并能区分
// 正常退出/用户停止/强制终止/崩溃。
func TestPlaySessionRecordRequiresRealProcessStartAndCapturesOutcome(t *testing.T) {
	// 启动失败：没有 startedAtMs，不得生成记录。
	if _, ok := buildPlaySessionRecord(&launchRecord{instanceID: "inst", endedAtMs: 5000, outcome: "startup_failed"}); ok {
		t.Fatal("启动失败不得生成游玩记录")
	}
	// 运行 5 秒后崩溃。
	crash := &launchRecord{
		instanceID: "inst", launchID: "launch-1", versionID: "1.21.1",
		startedAtMs: 1000, endedAtMs: 6000, outcome: OutcomeCrashed,
		exitCode: 1, hasExitCode: true,
	}
	record, ok := buildPlaySessionRecord(crash)
	if !ok || record.PlayTimeSeconds != 5 || record.Outcome != OutcomeCrashed || record.ExitCode != 1 {
		t.Fatalf("崩溃记录不符: %+v ok=%v", record, ok)
	}
	// 用户请求停止且进程被强制终止。
	killed := &launchRecord{
		instanceID: "inst", startedAtMs: 1000, endedAtMs: 4000,
		outcome: OutcomeStoppedByUser, stopReason: StopReasonUserRequested, stopResult: StopResultKilled,
	}
	record, ok = buildPlaySessionRecord(killed)
	if !ok || record.PlayTimeSeconds != 3 || record.Outcome != OutcomeStoppedByUser || record.StopResult != StopResultKilled {
		t.Fatalf("强制终止记录不符: %+v ok=%v", record, ok)
	}
	// 回调发生在释放 record 锁之后（emit 只是调用注入函数）。
	var captured PlaySessionRecord
	original := testSvc.playSessionRecorder
	testSvc.playSessionRecorder = func(value PlaySessionRecord) { captured = value }
	t.Cleanup(func() { testSvc.playSessionRecorder = original })
	testSvc.emitPlaySessionRecord(record)
	if captured.StartedAtMs != 1000 || captured.PlayTimeSeconds != 3 {
		t.Fatalf("上报给实例服务的会话记录不符: %+v", captured)
	}
}
