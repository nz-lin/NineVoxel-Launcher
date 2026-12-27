package instance

import "testing"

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
