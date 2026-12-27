package instance

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/core"
)

func TestLaunchVerificationCancelsBackgroundAndRunsOnce(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, library := setupLargeCoreInstance(t, s, "启动优先核验", 8)
	previousService := defaultInstanceService
	defaultInstanceService = s
	t.Cleanup(func() { defaultInstanceService = previousService })

	started := make(chan struct{})
	var calls atomic.Int32
	originalVerify := verifyCoreWithSnapshot
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-ctx.Done()
			return core.VerifyReport{}, "", ctx.Err()
		}
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("后台核验未启动")
	}

	config, err := ResolveLaunchConfigForStart(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !config.Installed {
		t.Fatal("完整实例应通过正式启动核验")
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("核验调用次数 = %d，期望一次取消的后台核验加一次正式核验", got)
	}
	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("正式核验缓存后不应立刻重复扫描，调用次数 %d", got)
	}
	if err := os.Remove(library); err != nil {
		t.Fatal(err)
	}
	config, err = ResolveLaunchConfigForStart(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if config.Installed || calls.Load() != 3 {
		t.Fatalf("正式启动应再次扫描一次并拒绝缺文件的核心，installed=%v calls=%d", config.Installed, calls.Load())
	}
	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if list.Items[0].InstallationState != "incomplete" || list.Items[0].VerificationInProgress {
		t.Fatalf("列表应采用正式核验的损坏结果，不发起重复扫描：%+v", list.Items[0])
	}
}
