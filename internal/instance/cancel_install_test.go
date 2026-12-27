package instance

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestCancelInstallReleasesWorkerAndAllowsRetry 验证取消安装会取消上下文、
// 释放 worker，并留下可重试的 failed 状态；重试成功后可达到 installed/1。
func TestCancelInstallReleasesWorkerAndAllowsRetry(t *testing.T) {
	s := testService(t)
	entered := make(chan struct{})
	exited := make(chan struct{})
	s.installer = func(ctx context.Context, _ Instance) error {
		close(entered)
		<-ctx.Done()
		close(exited)
		return ctx.Err()
	}
	item, err := s.CreateInstance(testConfig("cancel-install"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("installer did not start")
	}
	cancelling, err := s.CancelInstall(IDRequest{InstanceID: item.ID})
	if err != nil {
		t.Fatalf("CancelInstall: %v", err)
	}
	if cancelling.InstallationStage == nil || cancelling.InstallationStage.Phase != installCancelling {
		t.Fatalf("取消请求未报告清理阶段：%+v", cancelling.InstallationStage)
	}
	select {
	case <-exited:
	case <-time.After(2 * time.Second):
		t.Fatal("install worker did not observe cancellation")
	}
	s.workers.Wait()
	cancelled, err := s.getLocked(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.InstallationState != "failed" || !strings.Contains(cancelled.InstallationError, "取消") {
		t.Fatalf("cancelled state not persisted: %+v", cancelled)
	}
	if cancelled.InstallationStage == nil || cancelled.InstallationStage.Phase != installCancelled {
		t.Fatalf("取消终态被混同为失败：%+v", cancelled.InstallationStage)
	}
	if _, err := s.CancelInstall(IDRequest{InstanceID: item.ID}); err == nil {
		t.Fatal("cancelling a non-installing instance must fail")
	}

	s.installer = func(context.Context, Instance) error {
		writeCoreVersionWithManifest(t, s.root, "1.21.4")
		return s.setResolvedVersionID(item.ID, "1.21.4")
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	s.workers.Wait()
	done, err := s.getLocked(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.InstallationState != "installed" || done.InstallationProgress != 1 || done.InstallationError != "" {
		t.Fatalf("retry after cancel did not finish: %+v", done)
	}
	if done.InstallationStage == nil || done.InstallationStage.Phase != installCompleted || done.InstallationStage.Current != 0 {
		t.Fatalf("重试成功后未保存独立终态：%+v", done.InstallationStage)
	}
}

// TestCancelInstallRetryCreatesFreshContext 验证取消后的重试获得全新的
// 未取消 context，而不是复用取消过的那个；旧 worker 的清理也不能误删新登记。
func TestCancelInstallRetryCreatesFreshContext(t *testing.T) {
	s := testService(t)
	firstCtxCh := make(chan context.Context, 1)
	firstEntered := make(chan struct{})
	firstExited := make(chan struct{})
	s.installer = func(ctx context.Context, _ Instance) error {
		firstCtxCh <- ctx
		close(firstEntered)
		<-ctx.Done()
		close(firstExited)
		return ctx.Err()
	}
	item, err := s.CreateInstance(testConfig("cancel-fresh-context"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	<-firstEntered
	firstCtx := <-firstCtxCh
	if _, err := s.CancelInstall(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-firstExited:
	case <-time.After(2 * time.Second):
		t.Fatal("first install worker did not exit after cancel")
	}
	s.workers.Wait()
	if firstCtx.Err() == nil {
		t.Fatal("first install context should be canceled")
	}

	secondCtxCh := make(chan context.Context, 1)
	secondEntered := make(chan struct{})
	release := make(chan struct{})
	s.installer = func(ctx context.Context, _ Instance) error {
		secondCtxCh <- ctx
		close(secondEntered)
		<-release
		writeCoreVersionWithManifest(t, s.root, "1.21.4")
		return s.setResolvedVersionID(item.ID, "1.21.4")
	}
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatalf("retry install after cancel: %v", err)
	}
	select {
	case <-secondEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("retry installer did not start")
	}
	secondCtx := <-secondCtxCh
	if secondCtx == firstCtx {
		t.Fatal("retry reused the canceled install context")
	}
	if secondCtx.Err() != nil {
		t.Fatalf("retry context should be fresh and active, got %v", secondCtx.Err())
	}
	close(release)
	s.workers.Wait()

	done, err := s.getLocked(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.InstallationState != "installed" || done.InstallationProgress != 1 || done.InstallationError != "" {
		t.Fatalf("retry after cancel did not finish: %+v", done)
	}
	s.mu.Lock()
	_, hasCancel := s.installCancels[item.ID]
	_, hasDone := s.installDone[item.ID]
	s.mu.Unlock()
	if hasCancel || hasDone {
		t.Fatalf("worker registration was not cleaned up: cancel=%t done=%t (%s)", hasCancel, hasDone, fmt.Sprint(item.ID))
	}
}
