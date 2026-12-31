package instance

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/launch"
)

func TestResolveJavaLaunchConfigSkipsCoreScan(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, _ := setupLargeCoreInstance(t, s, "轻量 Java 预检", 24)
	var scans atomic.Int32
	originalVerify := verifyCoreWithSnapshot
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		scans.Add(1)
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	config, err := ResolveJavaLaunchConfig(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !config.Installed {
		t.Fatal("Java 预检需要识别已安装实例")
	}
	if got := scans.Load(); got != 0 {
		t.Fatalf("Java 预检扫描核心 %d 次，期望 0", got)
	}
}

func TestCheckLaunchJavaDoesNotReturnTypedNilError(t *testing.T) {
	s := testService(t)
	item, err := s.CreateInstance(testConfig("Java 就绪检查"))
	if err != nil {
		t.Fatal(err)
	}
	launch.SetInstanceJavaResolver(func(id string) (launch.InstanceLaunchConfig, error) {
		if id != item.ID {
			t.Fatalf("解析了意外实例 %q", id)
		}
		return launch.InstanceLaunchConfig{MCVersion: item.MCVersion, CoreDirectory: s.root, Installed: false}, nil
	})
	t.Cleanup(func() { launch.SetInstanceJavaResolver(nil) })

	readiness, checkErr := s.CheckLaunchJava(JavaReadinessRequest{InstanceID: item.ID})
	if checkErr != nil {
		t.Fatalf("可预期的未安装状态不应变成 Go error（typed nil）：%v", checkErr)
	}
	if readiness.Ready || readiness.Message == "" {
		t.Fatalf("应返回正常的未就绪结果：%+v", readiness)
	}
}

func TestServiceShutdownCancelsWaitingBackgroundVerification(t *testing.T) {
	s := testService(t)
	item, _, _ := setupLargeCoreInstance(t, s, "关闭时取消核验", 8)
	started := make(chan struct{})
	originalVerify := verifyCoreWithSnapshot
	verifyCoreWithSnapshot = func(ctx context.Context, _ string, _ core.Manifest, _ core.VerifyLevel) (core.VerifyReport, string, error) {
		close(started)
		<-ctx.Done()
		return core.VerifyReport{}, "", ctx.Err()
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
	done := make(chan error, 1)
	go func() { done <- s.ServiceShutdown() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("关闭服务未能取消并等待实例 %s 的核验", item.ID)
	}
}

func TestLaunchPriorityGateWaitReturnsWhenServiceShutsDown(t *testing.T) {
	s := testService(t)
	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	item, err := s.CreateInstance(testConfig("核验门闩关闭取消"))
	if err != nil {
		t.Fatal(err)
	}
	previousService := defaultInstanceService
	defaultInstanceService = s
	t.Cleanup(func() { defaultInstanceService = previousService })

	gate := s.verificationGate(item.ID)
	gate <- struct{}{}
	type result struct {
		release  func()
		acquired bool
	}
	resultCh := make(chan result, 1)
	go func() {
		reservation, acquired := prioritizeCoreVerification(s.root, item.ID)
		var release func()
		if acquired {
			release = reservation.release
		}
		resultCh <- result{release: release, acquired: acquired}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		waiting := s.verification.launchActive[item.ID] > 0
		s.mu.Unlock()
		if waiting {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("启动核验未进入门闩等待")
		}
		time.Sleep(time.Millisecond)
	}
	shutdownDone := make(chan error, 1)
	go func() { shutdownDone <- s.ServiceShutdown() }()
	select {
	case outcome := <-resultCh:
		if outcome.acquired {
			outcome.release()
			t.Fatal("关闭中的服务不应授予启动核验门闩")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("服务关闭后门闩等待未被取消")
	}
	select {
	case err := <-shutdownDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("服务关闭仍被同实例门闩等待阻塞")
	}
	<-gate
}
