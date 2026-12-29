package runtime

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/download"
)

// cancelBlockingBody 模拟一个已开始读取、但在取消/超时前不会结束的响应体。
type cancelBlockingBody struct {
	ctx     context.Context
	started chan struct{}
	once    sync.Once
	prefix  []byte
}

// Read 实现 io.Reader。
func (b *cancelBlockingBody) Read(p []byte) (int, error) {
	b.once.Do(func() {
		if b.started != nil {
			close(b.started)
		}
	})
	if len(b.prefix) > 0 {
		n := copy(p, b.prefix)
		b.prefix = b.prefix[n:]
		return n, nil
	}
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

// Close 实现 io.Closer。
func (b *cancelBlockingBody) Close() error { return nil }

// cancelTestStagingWriter 是只存在于内存里的 StagingWriter。
type cancelTestStagingWriter struct {
	buf    bytes.Buffer
	closed bool
}

func (w *cancelTestStagingWriter) Write(p []byte) (int, error) { return w.buf.Write(p) }
func (w *cancelTestStagingWriter) Flush() error                { return nil }
func (w *cancelTestStagingWriter) Close() error {
	w.closed = true
	return nil
}

// runtimeCancelInstallResult 汇总后台安装的返回值。
type runtimeCancelInstallResult struct {
	accepted download.TaskAccepted
	appErr   *AppError
}

// drainRecordedRuntimeEvents 取出缓冲区里已到达的全部事件。
func drainRecordedRuntimeEvents(events <-chan recordedRuntimeEvent) []recordedRuntimeEvent {
	var drained []recordedRuntimeEvent
	for {
		select {
		case event := <-events:
			drained = append(drained, event)
		default:
			return drained
		}
	}
}

// TestCancelRuntimeInstallDuringDownload 验证下载中取消：终态、清理、登记注销、不落库、
// 不影响已有 runtime，且取消后可重新安装。
func TestCancelRuntimeInstallDuringDownload(t *testing.T) {
	requireZuluTestPlatform(t)
	executableRel := runtimeTestExecutableRel()
	archive := runtimeTestZip(t, map[string]string{
		"zulu-21/" + executableRel: "java",
		"zulu-21/lib/modules":      "modules",
	})
	host := newZuluTestHost(t, archive)
	var blockArchive atomic.Bool
	blockArchive.Store(true)
	bodyStarted := make(chan struct{})
	host.archiveHook = func(req *http.Request) (*http.Response, error) {
		if blockArchive.Load() {
			body := &cancelBlockingBody{ctx: req.Context(), started: bodyStarted, prefix: []byte("partial")}
			return &http.Response{
				StatusCode: http.StatusOK, Status: "200 OK", Body: body,
				ContentLength: int64(len(archive)), Header: make(http.Header), Request: req,
			}, nil
		}
		return runtimeTestResponse(req, http.StatusOK, archive), nil
	}
	fixture := newRuntimeTestFixture(t, host.roundTrip)

	events := make(chan recordedRuntimeEvent, 256)
	runtimeProgressSink = func(taskID, state string, progress float64, errorCode string) {
		events <- recordedRuntimeEvent{TaskID: taskID, State: state, Progress: progress, ErrorCode: errorCode}
	}

	_, arch, ok := zuluPlatformInfo(goruntime.GOOS, goruntime.GOARCH, 21)
	if !ok {
		t.Fatal("当前平台应当支持 Zulu")
	}
	otherID := "zulu-" + currentPlatformName() + "-" + arch + "-17.0.9"
	otherDir := filepath.Join(fixture.runtimeDir(), otherID)
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatalf("创建已有 runtime 目录失败: %v", err)
	}
	markerPath := filepath.Join(otherDir, "keep.txt")
	if err := os.WriteFile(markerPath, []byte("existing runtime"), 0o644); err != nil {
		t.Fatalf("写入已有 runtime 标记文件失败: %v", err)
	}
	if appErr := saveRuntime(context.Background(), runtimeRow{
		ID: otherID, Kind: SourceDownloaded, MajorVersion: 17, FullVersion: "17.0.9",
		Platform: currentPlatformName(), Arch: arch, Bitness: bitnessValue(currentBitness()),
		Vendor: VendorZulu, SHA256: strings.Repeat("d", 64), SourceName: sourceNameZulu,
		LocalRelPath: "runtimes/" + otherID, VerifiedAtMs: 1, CreatedAtMs: 1,
		LatestCheckedAtMs: 1, LatestFullVersion: "17.0.9",
	}); appErr != nil {
		t.Fatalf("写入已有 runtime 行失败: %v", appErr)
	}

	request := InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true}
	resultCh := make(chan runtimeCancelInstallResult, 1)
	go func() {
		accepted, appErr := InstallRuntimeFromSource(request)
		resultCh <- runtimeCancelInstallResult{accepted: accepted, appErr: appErr}
	}()

	var recorded []recordedRuntimeEvent
	taskID := ""
	waitDeadline := time.After(10 * time.Second)
	for taskID == "" {
		select {
		case event := <-events:
			recorded = append(recorded, event)
			if event.State == runtimeEventStateDownloading {
				taskID = event.TaskID
			}
		case <-waitDeadline:
			t.Fatal("等待 downloading 事件超时")
		}
	}
	select {
	case <-bodyStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("等待网络读取开始超时")
	}
	wantID, idErr := sourceRuntimeID(zuluComponentKey, &JavaRelease{Major: 21, FullVersion: "21.0.13.0.3", Arch: arch})
	if idErr != nil {
		t.Fatal(idErr)
	}
	if taskID != runtimeEventTaskPrefix+wantID {
		t.Errorf("taskId = %q 不符合 runtimeId 约定", taskID)
	}

	service := &RuntimeService{}
	if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID}); err != nil {
		t.Fatalf("取消请求本身不应报错: %v", err)
	}
	var result runtimeCancelInstallResult
	select {
	case result = <-resultCh:
	case <-time.After(10 * time.Second):
		t.Fatal("取消后安装未及时返回")
	}
	if result.appErr == nil {
		t.Fatal("取消后安装应返回取消错误")
	}
	requireCode(t, result.appErr, ErrorCodeRuntimeInstallCancelled)
	if result.appErr.Message != messageRuntimeInstallCancelled || result.appErr.Retryable {
		t.Errorf("取消错误内容异常: %+v", result.appErr)
	}
	if result.appErr.Category != CategoryInput {
		t.Errorf("取消错误类别 = %v，期望 CategoryInput", result.appErr.Category)
	}

	recorded = append(recorded, drainRecordedRuntimeEvents(events)...)
	if len(recorded) == 0 {
		t.Fatal("取消后应至少发出 downloading 与 cancelled 两条事件")
	}
	for _, event := range recorded {
		if event.State == runtimeEventStateFailed || event.State == runtimeEventStateCompleted {
			t.Errorf("取消路径不应发送 %q 事件: %+v", event.State, event)
		}
		if event.TaskID != taskID {
			t.Errorf("事件 taskId = %q，期望 %q", event.TaskID, taskID)
		}
	}
	last := recorded[len(recorded)-1]
	if last.State != runtimeEventStateCancelled || last.Progress != 0 || last.ErrorCode != ErrorCodeRuntimeInstallCancelled {
		t.Errorf("末次事件异常: %+v", last)
	}
	if runtimeInstallCancels.contains(taskID) || runtimeInstallCancels.total() != 0 {
		t.Errorf("取消后活动登记项应清空，total=%d", runtimeInstallCancels.total())
	}
	if _, err := os.Stat(filepath.Join(fixture.runtimeDir(), wantID)); !os.IsNotExist(err) {
		t.Errorf("取消后不应留下最终 runtime 目录，Stat err = %v", err)
	}
	entries, readErr := os.ReadDir(fixture.runtimeDir())
	if readErr != nil {
		t.Fatalf("读取 runtimes 目录失败: %v", readErr)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), runtimeStagingPrefix) {
			t.Errorf("取消后 staging 未清理: %s", entry.Name())
		}
	}
	rows, rowsErr := installedRuntimeRows(context.Background())
	if rowsErr != nil || len(rows) != 1 || rows[0].ID != otherID {
		t.Fatalf("取消后应只保留已有 runtime 行，rows=%+v err=%v", rows, rowsErr)
	}
	if marker, err := os.ReadFile(markerPath); err != nil || string(marker) != "existing runtime" {
		t.Errorf("已有 runtime 文件受影响: content=%q err=%v", string(marker), err)
	}
	if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID}); err != nil {
		t.Errorf("重复取消应幂等返回 nil，实际 %v", err)
	}
	if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: "runtime-install-unknown"}); err != nil {
		t.Errorf("取消未知 taskId 应幂等返回 nil，实际 %v", err)
	}
	var emptyErr *AppError
	if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: "   "}); !errors.As(err, &emptyErr) {
		t.Fatalf("空白 taskId 应返回 *AppError，实际 %v", err)
	} else {
		requireCode(t, emptyErr, ErrorCodeRuntimeInstall)
		if emptyErr.Retryable || emptyErr.Category != CategoryInput {
			t.Errorf("空 taskId 错误应为不可重试的输入错误: %+v", emptyErr)
		}
	}

	// 取消后重新安装同一版本应正常开始并成功。
	blockArchive.Store(false)
	accepted, appErr := InstallRuntimeFromSource(request)
	if appErr != nil {
		t.Fatalf("取消后重新安装同一版本失败: %v", appErr)
	}
	if accepted.State != runtimeEventStateCompleted || accepted.Duplicate {
		t.Errorf("重新安装结果异常: %+v", accepted)
	}
	if _, err := os.Stat(filepath.Join(fixture.runtimeDir(), wantID, filepath.FromSlash(executableRel))); err != nil {
		t.Errorf("重新安装后找不到可执行文件: %v", err)
	}
	rows, rowsErr = installedRuntimeRows(context.Background())
	if rowsErr != nil || len(rows) != 2 {
		t.Errorf("重新安装后应有 2 行，实际 rows=%d err=%v", len(rows), rowsErr)
	}
	if marker, err := os.ReadFile(markerPath); err != nil || string(marker) != "existing runtime" {
		t.Errorf("重新安装后已有 runtime 文件受影响: content=%q err=%v", string(marker), err)
	}
	if runtimeInstallCancels.total() != 0 {
		t.Errorf("重新安装完成后活动登记项总数 = %d，期望 0", runtimeInstallCancels.total())
	}
	recorded = drainRecordedRuntimeEvents(events)
	if len(recorded) == 0 || recorded[len(recorded)-1].State != runtimeEventStateCompleted {
		t.Errorf("重新安装末次事件应为 completed，实际 %+v", recorded)
	}
	if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID}); err != nil {
		t.Errorf("完成后的取消应幂等返回 nil，实际 %v", err)
	}
}

// TestCancelRuntimeInstallRejectsEmptyTaskIDAndIgnoresUnknown 验证取消接口的输入校验与幂等约定。
func TestCancelRuntimeInstallRejectsEmptyTaskIDAndIgnoresUnknown(t *testing.T) {
	service := &RuntimeService{}
	for _, taskID := range []string{"runtime-install-does-not-exist", "task-already-finished"} {
		if err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID}); err != nil {
			t.Errorf("未知/已完成 taskId %q 应幂等返回 nil，实际 %v", taskID, err)
		}
	}
	for _, taskID := range []string{"", " ", "\t\n"} {
		err := service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID})
		var appErr *AppError
		if !errors.As(err, &appErr) {
			t.Fatalf("空 taskId %q 应返回 *AppError，实际 %v", taskID, err)
		}
		requireCode(t, appErr, ErrorCodeRuntimeInstall)
		if appErr.Message != messageRuntimeInstallTaskRequired || appErr.Retryable || appErr.Category != CategoryInput {
			t.Errorf("空 taskId 错误内容异常: %+v", appErr)
		}
	}
	if runtimeInstallCancels.cancel("runtime-install-does-not-exist") {
		t.Error("取消不存在的 taskId 不应报告找到活动项")
	}
}

// TestRuntimeInstallCancelRegistryDuplicateTaskID 验证重复 taskID 并发登记时取消全部、注销互不影响。
func TestRuntimeInstallCancelRegistryDuplicateTaskID(t *testing.T) {
	registry := &runtimeInstallCancelRegistry{active: make(map[string]map[*runtimeInstallCancelHandle]context.CancelFunc)}
	var canceledA, canceledB atomic.Int32
	handleA := registry.register("runtime-install-same", func() { canceledA.Add(1) })
	handleB := registry.register("runtime-install-same", func() { canceledB.Add(1) })
	if registry.total() != 2 || !registry.contains("runtime-install-same") {
		t.Fatalf("重复 taskID 应登记两个独立项，total=%d", registry.total())
	}
	if !registry.cancel("runtime-install-same") {
		t.Fatal("取消应找到活动项")
	}
	if canceledA.Load() != 1 || canceledB.Load() != 1 {
		t.Fatalf("重复 taskID 取消应作用于全部登记项，a=%d b=%d", canceledA.Load(), canceledB.Load())
	}
	handleA.release()
	handleA.release()
	if !registry.contains("runtime-install-same") || registry.total() != 1 {
		t.Fatalf("注销 A 后应仍保留 B，total=%d", registry.total())
	}
	if !registry.cancel("runtime-install-same") {
		t.Fatal("注销 A 后取消应仍找到 B")
	}
	if canceledA.Load() != 1 || canceledB.Load() != 2 {
		t.Errorf("注销 A 后取消计数异常，a=%d b=%d", canceledA.Load(), canceledB.Load())
	}
	handleB.release()
	if registry.contains("runtime-install-same") || registry.total() != 0 {
		t.Errorf("全部注销后登记表应为空，total=%d", registry.total())
	}
	if registry.cancel("runtime-install-same") {
		t.Error("登记表为空时取消应返回 false")
	}
	var nilHandle *runtimeInstallCancelHandle
	nilHandle.release()
}

// TestRuntimeInstallCancelRegistryConcurrent 在 -race 下验证并发登记/取消/注销无竞态。
func TestRuntimeInstallCancelRegistryConcurrent(t *testing.T) {
	registry := &runtimeInstallCancelRegistry{active: make(map[string]map[*runtimeInstallCancelHandle]context.CancelFunc)}
	var wait sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for iteration := 0; iteration < 50; iteration++ {
				handle := registry.register("runtime-install-concurrent", func() {})
				registry.cancel("runtime-install-concurrent")
				handle.release()
				handle.release()
			}
		}()
	}
	wait.Wait()
	if registry.total() != 0 || registry.contains("runtime-install-concurrent") {
		t.Fatalf("并发操作结束后登记表应为空，total=%d", registry.total())
	}
}

// TestFetchSourceArchiveIntoDistinguishesCancelFromTimeout 验证外层取消 → cancelled，
// 外层超时与 idle timer → 仍为可重试的来源超时错误。
func TestFetchSourceArchiveIntoDistinguishesCancelFromTimeout(t *testing.T) {
	const expectedSize int64 = 1 << 20
	rawURL := "https://cdn.azul.com/zulu/bin/a.zip"
	blockingClient := func(started chan struct{}) *http.Client {
		return runtimeTestClient(func(req *http.Request) (*http.Response, error) {
			body := &cancelBlockingBody{ctx: req.Context(), started: started, prefix: []byte("partial")}
			return &http.Response{
				StatusCode: http.StatusOK, Status: "200 OK", Body: body,
				ContentLength: expectedSize, Header: make(http.Header), Request: req,
			}, nil
		})
	}
	t.Run("用户取消", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		started := make(chan struct{})
		writer := &cancelTestStagingWriter{}
		type fetchResult struct {
			host string
			err  *AppError
		}
		resultCh := make(chan fetchResult, 1)
		go func() {
			host, appErr := fetchSourceArchiveInto(ctx, blockingClient(started), rawURL, writer, expectedSize, nil)
			resultCh <- fetchResult{host: host, err: appErr}
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("等待读取开始超时")
		}
		cancel()
		var result fetchResult
		select {
		case result = <-resultCh:
		case <-time.After(5 * time.Second):
			t.Fatal("取消后 fetchSourceArchiveInto 未返回")
		}
		requireCode(t, result.err, ErrorCodeRuntimeInstallCancelled)
		if result.err.Message != messageRuntimeInstallCancelled || result.err.Retryable {
			t.Errorf("取消错误内容异常: %+v", result.err)
		}
		if !writer.closed {
			t.Error("取消路径应关闭写入句柄")
		}
	})
	t.Run("外层超时", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		writer := &cancelTestStagingWriter{}
		_, appErr := fetchSourceArchiveInto(ctx, blockingClient(make(chan struct{})), rawURL, writer, expectedSize, nil)
		requireCode(t, appErr, ErrorCodeRuntimeSource)
		if appErr.Message != messageRuntimeSourceTimeout || !appErr.Retryable {
			t.Errorf("外层超时错误内容异常: %+v", appErr)
		}
		if !writer.closed {
			t.Error("超时路径应关闭写入句柄")
		}
	})
	t.Run("idle timeout", func(t *testing.T) {
		oldIdle := sourceArchiveIdleTimeout
		sourceArchiveIdleTimeout = 50 * time.Millisecond
		t.Cleanup(func() { sourceArchiveIdleTimeout = oldIdle })
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		writer := &cancelTestStagingWriter{}
		startedAt := time.Now()
		_, appErr := fetchSourceArchiveInto(ctx, blockingClient(make(chan struct{})), rawURL, writer, expectedSize, nil)
		if elapsed := time.Since(startedAt); elapsed >= 3*time.Second {
			t.Errorf("idle timeout 应快速触发，实际耗时 %v", elapsed)
		}
		requireCode(t, appErr, ErrorCodeRuntimeSource)
		if appErr.Message != messageRuntimeSourceTimeout || !appErr.Retryable {
			t.Errorf("idle timeout 应保持来源超时/可重试语义，实际 %+v", appErr)
		}
		if !writer.closed {
			t.Error("idle timeout 路径应关闭写入句柄")
		}
	})
}

// TestInstallRuntimeFromSourceTimeoutEmitsFailedNotCancelled 验证安装级超时仍走 failed 终态。
func TestInstallRuntimeFromSourceTimeoutEmitsFailedNotCancelled(t *testing.T) {
	requireZuluTestPlatform(t)
	archive := runtimeTestZip(t, map[string]string{"zulu-21/" + runtimeTestExecutableRel(): "java"})
	host := newZuluTestHost(t, archive)
	started := make(chan struct{})
	host.archiveHook = func(req *http.Request) (*http.Response, error) {
		body := &cancelBlockingBody{ctx: req.Context(), started: started, prefix: []byte("partial")}
		return &http.Response{
			StatusCode: http.StatusOK, Status: "200 OK", Body: body,
			ContentLength: int64(len(archive)), Header: make(http.Header), Request: req,
		}, nil
	}
	fixture := newRuntimeTestFixture(t, host.roundTrip)
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, appErr := installRuntimeFromSource(ctx, InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	requireCode(t, appErr, ErrorCodeRuntimeSource)
	if appErr.Message != messageRuntimeSourceTimeout || !appErr.Retryable {
		t.Errorf("安装超时应保持来源超时/可重试语义，实际 %+v", appErr)
	}
	if len(fixture.events) == 0 {
		t.Fatal("超时安装应发出进度事件")
	}
	for _, event := range fixture.events {
		if event.State == runtimeEventStateCancelled {
			t.Errorf("超时不应发送 cancelled 事件: %+v", event)
		}
	}
	last := fixture.events[len(fixture.events)-1]
	if last.State != runtimeEventStateFailed || last.ErrorCode != ErrorCodeRuntimeSource {
		t.Errorf("末次事件 = %+v，期望 failed / %s", last, ErrorCodeRuntimeSource)
	}
	_, arch, _ := zuluPlatformInfo(goruntime.GOOS, goruntime.GOARCH, 21)
	wantID, _ := sourceRuntimeID(zuluComponentKey, &JavaRelease{Major: 21, FullVersion: "21.0.13.0.3", Arch: arch})
	taskID := runtimeEventTaskPrefix + wantID
	if runtimeInstallCancels.contains(taskID) || runtimeInstallCancels.total() != 0 {
		t.Errorf("超时返回后活动登记表应已清空，total=%d", runtimeInstallCancels.total())
	}
	rows, rowsErr := installedRuntimeRows(context.Background())
	if rowsErr != nil || len(rows) != 0 {
		t.Fatalf("超时后不应写入数据库，rows=%d err=%v", len(rows), rowsErr)
	}
	if entries, err := os.ReadDir(fixture.runtimeDir()); err == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), runtimeStagingPrefix) {
				t.Errorf("超时后 staging 未清理: %s", entry.Name())
			}
		}
	}
}

// TestRuntimeInstallCancelIsIgnoredDuringCommitting 验证提交阶段取消句柄已注销，
// 取消幂等返回 nil 且安装继续完成。
func TestRuntimeInstallCancelIsIgnoredDuringCommitting(t *testing.T) {
	requireZuluTestPlatform(t)
	archive := runtimeTestZip(t, map[string]string{"zulu-21/" + runtimeTestExecutableRel(): "java"})
	host := newZuluTestHost(t, archive)
	fixture := newRuntimeTestFixture(t, host.roundTrip)
	service := &RuntimeService{}
	cancelResults := make(chan error, 1)
	sawCommitting := false
	runtimeProgressSink = func(taskID, state string, progress float64, errorCode string) {
		if state == runtimeEventStateCommitting {
			sawCommitting = true
			if runtimeInstallCancels.contains(taskID) {
				cancelResults <- fmt.Errorf("committing 阶段仍登记着取消句柄")
			} else {
				cancelResults <- service.CancelRuntimeInstall(RuntimeInstallCancelRequest{TaskID: taskID})
			}
		}
		fixture.events = append(fixture.events, recordedRuntimeEvent{
			TaskID: taskID, State: state, Progress: progress, ErrorCode: errorCode,
		})
	}
	accepted, appErr := InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	if appErr != nil {
		t.Fatalf("committing 阶段的取消不应中止安装，实际失败: %v", appErr)
	}
	if accepted.State != runtimeEventStateCompleted {
		t.Errorf("安装状态 = %q，期望 completed", accepted.State)
	}
	if !sawCommitting {
		t.Fatal("未收到 committing 事件")
	}
	select {
	case cancelErr := <-cancelResults:
		if cancelErr != nil {
			t.Fatalf("committing 阶段取消应幂等返回 nil，实际 %v", cancelErr)
		}
	default:
		t.Fatal("committing 事件回调未执行取消")
	}
	if len(fixture.events) == 0 || fixture.events[len(fixture.events)-1].State != runtimeEventStateCompleted {
		t.Errorf("末次事件应为 completed，实际 %+v", fixture.events)
	}
	rows, rowsErr := installedRuntimeRows(context.Background())
	if rowsErr != nil || len(rows) != 1 {
		t.Errorf("安装应正常落库 1 行，实际 rows=%d err=%v", len(rows), rowsErr)
	}
}
