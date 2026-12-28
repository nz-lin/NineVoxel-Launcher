package instance

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestClearEndedInstallationTasksOnlyDismissesTerminalDisplay(t *testing.T) {
	s := testService(t)
	completed, err := s.CreateInstance(testConfig("已完成安装记录"))
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.CreateInstance(testConfig("失败安装记录"))
	if err != nil {
		t.Fatal(err)
	}
	installing, err := s.CreateInstance(testConfig("进行中安装记录"))
	if err != nil {
		t.Fatal(err)
	}
	setState := func(id string, mutate func(*Instance)) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		item, getErr := s.getLocked(id)
		if getErr != nil {
			t.Fatal(getErr)
		}
		mutate(&item)
		if saveErr := s.saveLocked(item); saveErr != nil {
			t.Fatal(saveErr)
		}
	}
	setState(completed.ID, func(item *Instance) {
		item.InstallationState = "installed"
		item.InstallationProgress = 1
		item.InstallationStage = &InstallationStage{Phase: installCompleted, StartedAtMS: 1}
	})
	setState(failed.ID, func(item *Instance) {
		item.InstallationState = "failed"
		item.InstallationError = "安装失败，可重试"
		item.InstallationStage = &InstallationStage{Phase: installFailed, StartedAtMS: 2}
	})
	setState(installing.ID, func(item *Instance) {
		item.InstallationState = "installing"
		item.InstallationProgress = 0.4
		item.InstallationStage = &InstallationStage{Phase: installDownloadingGame, StartedAtMS: 3}
	})

	cleared, clearErr := s.ClearEndedInstallationTasks()
	if clearErr != nil {
		t.Fatal(clearErr)
	}
	if cleared != 2 {
		t.Fatalf("应只收起两条终态记录，实际 %d", cleared)
	}
	for _, expect := range []struct {
		id           string
		state        string
		stagePresent bool
		errorText    string
	}{
		{completed.ID, "installed", false, ""},
		{failed.ID, "failed", false, "安装失败，可重试"},
		{installing.ID, "installing", true, ""},
	} {
		s.mu.Lock()
		item, getErr := s.getLocked(expect.id)
		s.mu.Unlock()
		if getErr != nil {
			t.Fatal(getErr)
		}
		if item.InstallationState != expect.state || (item.InstallationStage != nil) != expect.stagePresent || item.InstallationError != expect.errorText {
			t.Fatalf("清除后的保留字段不符合预期: %+v", item)
		}
	}
	again, againErr := s.ClearEndedInstallationTasks()
	if againErr != nil || again != 0 {
		t.Fatalf("重复清理应幂等且不影响进行中的任务，cleared=%d err=%v", again, againErr)
	}
}

// TestClearEndedInstallationTasksClearsBlockedLegacyInstance 覆盖用户现场：
// 实例使用的是后来被标记为不可安装的 Forge 1.5.1。读取旧清单不应重新执行
// 安装预检，否则清理循环会因为 getLocked 失败而永远跳过该失败阶段。
func TestClearEndedInstallationTasksClearsBlockedLegacyInstance(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("旧 Forge 失败记录"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	stored, getErr := s.getLocked(item.ID)
	if getErr != nil {
		s.mu.Unlock()
		t.Fatal(getErr)
	}
	stored.MCVersion, stored.Loader, stored.LoaderVersion = "1.5.1", "forge", "7.7.2.682"
	stored.InstallationState = "failed"
	stored.InstallationError = "旧版本安装器不存在"
	stored.InstallationStage = &InstallationStage{Phase: installFailed, StartedAtMS: 1}
	if saveErr := s.saveLocked(stored); saveErr != nil {
		s.mu.Unlock()
		t.Fatal(saveErr)
	}
	s.mu.Unlock()

	cleared, clearErr := s.ClearEndedInstallationTasks()
	if clearErr != nil || cleared != 1 {
		t.Fatalf("旧的不支持版本也必须能清理显示阶段：cleared=%d err=%v", cleared, clearErr)
	}
	s.mu.Lock()
	after, getErr := s.getLocked(item.ID)
	s.mu.Unlock()
	if getErr != nil {
		t.Fatal(getErr)
	}
	if after.InstallationStage != nil || after.InstallationState != "failed" || after.InstallationError == "" {
		t.Fatalf("清理应只移除阶段，保留失败状态和重试信息：%+v", after)
	}
}

// TestClearEndedInstallationTasksDismissesWorkerFinishingAfterClick 验证点击时
// 仍在安装的实例会在之后结束时自动收起终态阶段，并且之后新发起的重试仍可见。
func TestClearEndedInstallationTasksDismissesWorkerFinishingAfterClick(t *testing.T) {
	s := testService(t)
	entered := make(chan struct{})
	release := make(chan struct{})
	s.installer = func(context.Context, Instance) error {
		close(entered)
		<-release
		return errors.New("模拟安装失败")
	}
	item, err := s.CreateInstance(testConfig("清理时仍在安装"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("安装器未启动")
	}
	s.mu.Lock()
	done := s.installDone[item.ID]
	s.mu.Unlock()
	if done == nil {
		t.Fatal("未登记安装 worker")
	}
	cleared, clearErr := s.ClearEndedInstallationTasks()
	if clearErr != nil {
		t.Fatal(clearErr)
	}
	if cleared != 0 {
		t.Fatalf("进行中的任务不计入已清理终态，实际 %d", cleared)
	}
	close(release)
	<-done

	s.mu.Lock()
	after, getErr := s.getLocked(item.ID)
	s.mu.Unlock()
	if getErr != nil {
		t.Fatal(getErr)
	}
	if after.InstallationState != "failed" || after.InstallationStage != nil || !strings.Contains(after.InstallationError, "模拟安装失败") {
		t.Fatalf("清理期间结束的失败任务不应重新残留阶段：%+v", after)
	}

	// 清理后用户主动重试产生的新安装周期必须重新出现在任务中心。
	s.mu.Lock()
	s.installer = func(context.Context, Instance) error { return nil }
	s.mu.Unlock()
	restarted, err := s.InstallInstance(IDRequest{InstanceID: item.ID})
	if err != nil {
		t.Fatal(err)
	}
	if restarted.InstallationHistoryClearedAtMS != 0 || restarted.InstallationStage == nil {
		t.Fatalf("新的安装周期不应被旧清理截止时间吞掉：%+v", restarted)
	}
	var installed Instance
	var readErr error
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		installed, readErr = s.getLocked(item.ID)
		s.mu.Unlock()
		if readErr != nil {
			t.Fatal(readErr)
		}
		if installed.InstallationState == "installed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("重试安装未在期限内完成：%+v", installed)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if installed.InstallationState != "installed" || installed.InstallationStage == nil ||
		installed.InstallationStage.Phase != installCompleted {
		t.Fatalf("重试成功后的新终态应正常展示：%+v", installed)
	}
}

// TestStartupDismissesInterruptedStageAfterClear 验证清理时保存的截止时间在
// 进程重启后仍生效，不会因“上次安装已中断”的恢复逻辑重新留下已清理阶段。
func TestStartupDismissesInterruptedStageAfterClear(t *testing.T) {
	root := t.TempDir()
	s := &InstanceService{root: root}
	item, err := s.CreateInstance(testConfig("重启前清理的安装"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	stored, getErr := s.getLocked(item.ID)
	if getErr != nil {
		s.mu.Unlock()
		t.Fatal(getErr)
	}
	stored.InstallationState = "installing"
	stored.InstallationStage = &InstallationStage{Phase: installDownloadingGame, StartedAtMS: 100}
	stored.InstallationHistoryClearedAtMS = 200
	if saveErr := s.saveLocked(stored); saveErr != nil {
		s.mu.Unlock()
		t.Fatal(saveErr)
	}
	s.mu.Unlock()
	if err := s.ServiceShutdown(); err != nil {
		t.Fatal(err)
	}

	reopened := testServiceAtRoot(t, root)
	list, err := reopened.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 {
		t.Fatalf("重启后实例数 = %d", len(list.Items))
	}
	got := list.Items[0]
	if got.InstallationState != "failed" || got.InstallationStage != nil ||
		!strings.Contains(got.InstallationError, "上次安装已中断") {
		t.Fatalf("重启恢复时应保持已清理状态：%+v", got)
	}
}

// testServiceAtRoot 与 testService 相同，但允许重启后的测试实例复用同一数据根。
func testServiceAtRoot(t *testing.T, root string) *InstanceService {
	t.Helper()
	s := &InstanceService{root: root}
	t.Cleanup(func() {
		_ = s.ServiceShutdown()
	})
	return s
}
