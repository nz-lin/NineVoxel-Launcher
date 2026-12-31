package runtime

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/logging"
)

// InstallRuntimeFromSource 从 Azul Zulu 安装一个 Java Runtime。
//
// 流程：许可 → 取元数据 → 按目标平台选择产物 → 下载归档 → SHA-256 校验 →
// 解压 → 剥顶层目录 → 校验可执行文件 → 原子改名 → 落库。任一步失败都会
// 删除 staging 目录，绝不留下半装的运行时。
func (s *Service) InstallRuntimeFromSource(req InstallRuntimeSourceRequest) (download.TaskAccepted, *AppError) {
	ctx, cancel := context.WithTimeout(context.Background(), runtimeSourceInstallTimeout)
	defer cancel()
	return s.installRuntimeFromSource(ctx, req)
}

// installRuntimeFromSource 是 InstallRuntimeFromSource 的可注入实现。
func (s *Service) installRuntimeFromSource(ctx context.Context, req InstallRuntimeSourceRequest) (download.TaskAccepted, *AppError) {
	if !req.AcceptLicense {
		return download.TaskAccepted{}, newInputError(ErrorCodeRuntimeInstall, messageRuntimeLicenseRequired)
	}
	zulu := runtimeSourceOrFallback("zulu")
	release, fetchErr := zulu.ResolveRelease(ctx, RuntimeSourceEnv{
		Client: zuluHTTPClientFactory(), GOOS: goruntime.GOOS, GOARCH: goruntime.GOARCH,
	}, req.MajorVersion)
	if fetchErr != nil {
		return download.TaskAccepted{}, fetchErr
	}
	root, rootErr := runtimeDataRoot()
	if rootErr != nil {
		return download.TaskAccepted{}, rootErr
	}

	runtimeID, idErr := sourceRuntimeID(zuluComponentKey, release)
	if idErr != nil {
		return download.TaskAccepted{}, idErr
	}
	taskID := runtimeEventTaskPrefix + runtimeID
	finalDir := filepath.Join(root, artifact.DirRuntimes, runtimeID)
	if appErr := ensureSourceRuntimeIntact(finalDir, release); appErr == nil {
		// 目录已存在且可执行文件就位：不重复下载，直接把记录补上并返回 Duplicate。
		if saveErr := s.saveSourceRuntimeRow(ctx, release, runtimeID); saveErr != nil {
			return download.TaskAccepted{}, saveErr
		}
		s.emitProgress(taskID, runtimeEventStateCompleted, 1, "")
		return download.TaskAccepted{
			TaskID:      taskID,
			State:       runtimeEventStateCompleted,
			Duplicate:   true,
			CreatedAtMs: runtimeSelectionNowMs(),
		}, nil
	}

	// 到此才确定 taskID 并开始真正安装：注册一个可由 CancelRuntimeInstall 触发的
	// 取消函数。重复 taskID 的登记项各自独立，注销互不影响。
	installCtx, cancelInstall := context.WithCancel(ctx)
	defer cancelInstall()
	cancelHandle := s.cancels.register(taskID, cancelInstall)
	defer cancelHandle.release()
	ctx = installCtx

	stagingRoot := filepath.Join(root, artifact.DirRuntimes, runtimeStagingPrefix+runtimeID)
	archivePath := filepath.Join(stagingRoot, release.FileName)
	extractDir := filepath.Join(stagingRoot, "extract")

	if _, spaceErr := download.CheckDiskSpace(root, release.SizeBytes); spaceErr != nil {
		return download.TaskAccepted{}, downloadErrToAppError(spaceErr)
	}
	progress := newInstallProgress(taskID, release.SizeBytes, 1, s.emitProgress)
	progress.report(runtimeEventStateDownloading, "")

	if appErr := os.RemoveAll(stagingRoot); appErr != nil {
		return download.TaskAccepted{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeStagingFailed, false)
	}
	if mkdirErr := os.MkdirAll(extractDir, 0o755); mkdirErr != nil {
		return download.TaskAccepted{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeStagingFailed, false)
	}

	candidates := zulu.DownloadURLs(release)
	if downloadErr := downloadSourceArchive(
		ctx,
		zuluHTTPClientFactory,
		sourceNameZulu,
		validateZuluDownloadURL,
		candidates,
		archivePath,
		release.SizeBytes,
		release.SHA256,
		progress,
	); downloadErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		if isRuntimeInstallCancelled(ctx, downloadErr) {
			// 取消是独立终态：不要误报超时/网络失败，也不要发送 failed。
			downloadErr = runtimeInstallCancelledError()
			s.emitProgress(taskID, runtimeEventStateCancelled, 0, downloadErr.Code)
		} else {
			s.emitProgress(taskID, runtimeEventStateFailed, 0, downloadErr.Code)
		}
		return download.TaskAccepted{}, downloadErr
	}
	// 归档已通过下载后的校验。从这里进入校验/解压/提交安全边界：
	// 先注销取消句柄，再用不携带取消信号（仍保留原 deadline）的 context，
	// 避免取消按钮在 rename/解压中途生效。
	cancelHandle.release()
	commitCtx, cancelCommit := detachRuntimeInstallCancel(ctx)
	defer cancelCommit()
	ctx = commitCtx
	// 文件传输结束；后面的校验、解压和写入不是下载，也还不是完成。
	progress.report(runtimeEventStateCommitting, "")

	// SHA-256 必须匹配：Zulu 元数据提供 SHA-256，绝不能塞进 sha1 字段。
	// 校验不通过属于「源端给了错文件」，重试也只会再拿到同一份坏文件，故不可重试。
	if _, verifyErr := download.VerifyFile(archivePath, download.VerifyExpectation{
		ExpectedSize:   release.SizeBytes,
		ExpectedSHA256: release.SHA256,
	}); verifyErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		runtimeLog().Warn("Zulu 归档校验失败，已清理 staging", logging.Fields{
			Event:      "runtime.source.verify_failed",
			ErrorCode:  ErrorCodeRuntimeInstall,
			Attributes: map[string]string{"runtimeId": runtimeID},
		})
		s.emitProgress(taskID, runtimeEventStateFailed, 0, ErrorCodeRuntimeInstall)
		return download.TaskAccepted{}, newInputError(ErrorCodeRuntimeInstall, messageRuntimeArchiveChecksumMismatch)
	}

	if _, unpackErr := UnpackArchive(archivePath, extractDir, UnpackOptions{
		Executable: func(relPath string) bool {
			return strings.HasSuffix(relPath, "/bin/java") || relPath == "bin/java"
		},
	}); unpackErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		s.emitProgress(taskID, runtimeEventStateFailed, 0, unpackErr.Code)
		return download.TaskAccepted{}, unpackErr
	}

	innerRoot, flattenErr := flattenSingleTopDirectory(extractDir)
	if flattenErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		s.emitProgress(taskID, runtimeEventStateFailed, 0, flattenErr.Code)
		return download.TaskAccepted{}, flattenErr
	}
	innerRoot = runtimeHomeDirectory(innerRoot)
	executablePath := filepath.Join(innerRoot, filepath.FromSlash(release.ExecutableRel))
	if !isRegularFile(executablePath) {
		cleanupRuntimeStaging(stagingRoot)
		s.emitProgress(taskID, runtimeEventStateFailed, 0, ErrorCodeRuntimeUnpack)
		return download.TaskAccepted{}, newInputError(ErrorCodeRuntimeUnpack, messageRuntimeArchiveExecutableMissing)
	}

	if removeErr := os.RemoveAll(finalDir); removeErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		return download.TaskAccepted{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeCommitFailed, false)
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(finalDir), 0o755); mkdirErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		return download.TaskAccepted{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeCommitFailed, false)
	}
	if renameErr := os.Rename(innerRoot, finalDir); renameErr != nil {
		cleanupRuntimeStaging(stagingRoot)
		return download.TaskAccepted{}, newSystemError(ErrorCodeRuntimeInstall, messageRuntimeCommitFailed, false)
	}
	// 归档与解压残留都在 staging 里，安装完成后统一清掉。
	cleanupRuntimeStaging(stagingRoot)

	if saveErr := s.saveSourceRuntimeRow(ctx, release, runtimeID); saveErr != nil {
		s.emitProgress(taskID, runtimeEventStateFailed, 0, saveErr.Code)
		return download.TaskAccepted{}, saveErr
	}
	s.emitProgress(taskID, runtimeEventStateCompleted, 1, "")
	runtimeLog().Info("已安装 Zulu Java Runtime", logging.Fields{
		Event:      "runtime.source.installed",
		Attributes: map[string]string{"runtimeId": runtimeID, "source": sourceNameZulu},
	})
	return download.TaskAccepted{
		TaskID:      taskID,
		State:       runtimeEventStateCompleted,
		Duplicate:   false,
		CreatedAtMs: runtimeSelectionNowMs(),
	}, nil
}

// sourceRuntimeID 生成第三方来源的 runtimeId。
//
// 形式沿用 P3-09：`<来源>-<platform>-<arch>-<version>`，例如
// `zulu-windows-x64-21.0.13`。架构取实际下载产物对应的架构，
// Windows ARM64 上的 x64 回退产物不会被记录成 aarch64。
func sourceRuntimeID(componentKey string, release *JavaRelease) (string, *AppError) {
	if release == nil {
		return "", newInputError(ErrorCodeRuntimeInstall, messageRuntimeIDInvalid)
	}
	token := sourceVersionToken(release.FullVersion)
	if token == "" {
		return "", newInputError(ErrorCodeRuntimeInstall, messageRuntimeIDInvalid)
	}
	return buildRuntimeIDWithArch(componentKey, currentPlatformName(), release.Arch, token)
}

// ensureSourceRuntimeIntact 判断已安装目录是否可用于跳过重复安装。
//
// 只校验「可执行文件存在且非空」：这是最低限度的可用性判定，真正的完整性校验
// 需要清单（Zulu 不提供逐文件清单），因此这里不假装做了全量校验。
func ensureSourceRuntimeIntact(finalDir string, release *JavaRelease) *AppError {
	if release == nil {
		return newInputError(ErrorCodeRuntimeInstall, messageRuntimeIDInvalid)
	}
	executablePath := filepath.Join(finalDir, filepath.FromSlash(release.ExecutableRel))
	if isRegularFile(executablePath) {
		return nil
	}
	return newInputError(ErrorCodeRuntimeNotFound, messageRuntimeNotFound)
}

// isRegularFile 判断路径是否存在且为非空普通文件。
func isRegularFile(path string) bool {
	info, statErr := os.Stat(path)
	if statErr != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Size() > 0
}

// saveSourceRuntimeRow 把第三方 Runtime 写入 `java_runtimes`。
func (s *Service) saveSourceRuntimeRow(ctx context.Context, release *JavaRelease, runtimeID string) *AppError {
	nowMs := runtimeSelectionNowMs()
	row := runtimeRow{
		ID:                runtimeID,
		Kind:              SourceDownloaded,
		Component:         "",
		MajorVersion:      release.Major,
		FullVersion:       release.FullVersion,
		Platform:          currentPlatformName(),
		Arch:              release.Arch,
		Bitness:           bitnessValue(currentBitness()),
		Vendor:            VendorZulu,
		SourceURI:         stripQuery(release.OfficialURL),
		SHA256:            release.SHA256,
		SourceName:        sourceNameZulu,
		LocalRelPath:      artifact.DirRuntimes + "/" + runtimeID,
		VerifiedAtMs:      nowMs,
		CreatedAtMs:       nowMs,
		LatestCheckedAtMs: nowMs,
		LatestFullVersion: release.FullVersion,
	}
	return s.saveRuntime(ctx, row)
}

// runtimeHomeDirectory 把 macOS 归档的 `Contents/Home` 提升为运行时根目录。
//
// Zulu 的 macOS tar.gz 是 `<jdk>/Contents/Home/bin/java` 结构；统一提升后，
// 所有平台的安装目录都保持 `<runtime>/bin/java`，启动侧不需要再按平台记住
// 两套布局。
func runtimeHomeDirectory(root string) string {
	if goruntime.GOOS != "darwin" {
		return root
	}
	home := filepath.Join(root, "Contents", "Home")
	if info, statErr := os.Stat(home); statErr == nil && info.IsDir() {
		return home
	}
	return root
}

// cleanupRuntimeStaging 删除 staging 目录（失败只忽略，不覆盖原始错误）。
func cleanupRuntimeStaging(stagingRoot string) {
	_ = os.RemoveAll(stagingRoot)
}

// downloadSourceArchive 按候选顺序下载归档到 archivePath，并在每个候选下载完成后
// 立即校验期望大小与 SHA-256。
//
// 写盘走 P3-05 的 `download.StagingSink` 接缝（与官方 Runtime 安装共用同一套
// 「staging 内写入」语义），因此这里的 HTTP 代码只负责把字节搬进 writer。
// 校验失败、HTTP 错误、大小不符或 404 都会清理半成品、回退进度并尝试下一个候选；
// 只有全部候选失败才返回错误。
func downloadSourceArchive(
	ctx context.Context,
	clientFactory func() *http.Client,
	sourceName string,
	validateURL func(string) *AppError,
	candidates []string,
	archivePath string,
	expectedSize int64,
	expectedSHA256 string,
	progress *installProgress,
) *AppError {
	if len(candidates) == 0 {
		return newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	client := clientFactory()
	stagingRoot := filepath.Dir(archivePath)
	sink := &runtimeStagingSink{stagingRoot: stagingRoot}
	task := download.Task{TargetRelPath: filepath.Base(archivePath)}

	var lastErr *AppError
	for _, candidate := range candidates {
		// 外层取消后不再尝试剩余候选；超时则保持原有超时错误语义。
		if isContextCancelled(ctx) {
			return runtimeInstallCancelledError()
		}
		candidateHost := download.HostOf(candidate)
		if appErr := validateURL(candidate); appErr != nil {
			lastErr = appErr
			continue
		}
		progressBefore := int64(0)
		if progress != nil {
			progressBefore = progress.doneBytes
		}
		writer, openErr := sink.Open(ctx, task, 0, true)
		if openErr != nil {
			return newSystemError(ErrorCodeRuntimeInstall, messageRuntimeStagingFailed, false)
		}
		actualHost, appErr := fetchSourceArchiveInto(ctx, client, candidate, writer, expectedSize, progress)
		if appErr == nil {
			// 每个候选下载完成后立即校验，仅比较 Content-Length 不足以保证安全。
			_, verifyErr := download.VerifyFile(archivePath, download.VerifyExpectation{
				ExpectedSize:   expectedSize,
				ExpectedSHA256: expectedSHA256,
			})
			if verifyErr == nil {
				runtimeLog().Info("Java 归档下载来源成功", logging.Fields{
					Event: "runtime.source.archive_attempt",
					Attributes: map[string]string{
						"source": sourceName,
						"host":   actualHost,
					},
				})
				return nil
			}
			if verifyErr.Code == download.ErrorCodeSize {
				appErr = newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceSizeMismatch, true)
			} else {
				// 与最终失败路径保持同一错误语义：校验不通过属于源端坏文件，不重试整次安装。
				appErr = newInputError(ErrorCodeRuntimeInstall, messageRuntimeArchiveChecksumMismatch)
			}
		}
		lastErr = appErr
		if progress != nil {
			// 失败候选的临时字节已被删除，不应继续计入下一候选的安装进度。
			progress.doneBytes = progressBefore
			progress.reportUnthrottled(runtimeEventStateDownloading, "")
		}
		runtimeLog().Warn("Java 归档下载来源失败，准备尝试下一来源", logging.Fields{
			Event:     "runtime.source.archive_attempt",
			ErrorCode: appErr.Code,
			Attributes: map[string]string{
				"source": sourceName,
				"host":   candidateHost,
			},
		})
		// 半写文件必须清掉：下一次候选会用 O_TRUNC 重写，但留着脏文件会让
		// 失败路径下的 staging 更难诊断。
		_ = os.Remove(archivePath)
		if isContextCancelled(ctx) {
			return runtimeInstallCancelledError()
		}
		if ctx.Err() != nil {
			return lastErr
		}
	}
	if lastErr == nil {
		lastErr = newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	return lastErr
}

// progressReader 在每次 Read 后把字节数累加给 installProgress。
//
// 为什么包在读取侧而不是写入侧：io.CopyBuffer 会优先使用 writer 的 ReadFrom
// 方法，包装 writer 可能在优化路径下被绕过；包装 reader 则一定会被调用。
type progressReader struct {
	reader   io.Reader
	progress *installProgress
	onRead   func()
}

// Read 实现 io.Reader，并把本次读到的字节数计入进度。
func (r *progressReader) Read(buffer []byte) (int, error) {
	read, err := r.reader.Read(buffer)
	if read > 0 {
		r.onRead()
		if r.progress != nil {
			r.progress.addBytes(int64(read))
		}
	}
	return read, err
}

// sourceArchiveIdleTimeout 是归档响应体允许的最长无数据间隔。
var sourceArchiveIdleTimeout = 20 * time.Second

// fetchSourceArchiveInto 把单个候选地址的归档写入 writer。
// 连接及响应头由 transport 限时；响应体只要持续收到数据即允许继续下载。
func fetchSourceArchiveInto(
	ctx context.Context,
	client *http.Client,
	rawURL string,
	writer download.StagingWriter,
	expectedSize int64,
	progress *installProgress,
) (string, *AppError) {
	closeWriter := func() {
		_ = writer.Close()
	}
	attemptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	request, buildErr := http.NewRequestWithContext(attemptCtx, http.MethodGet, rawURL, nil)
	if buildErr != nil {
		closeWriter()
		return "", newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceRequestFailed)
	}
	request.Header.Set("User-Agent", runtimeHTTPUserAgent)
	response, doErr := client.Do(request)
	if doErr != nil {
		closeWriter()
		// 用户取消与外层超时必须区分：只有 Cancel 才映射为 cancelled。
		if isContextCancelled(ctx) {
			return "", runtimeInstallCancelledError()
		}
		if ctx.Err() != nil {
			return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceTimeout, true)
		}
		var redirectErr *sourceRedirectError
		if errors.As(doErr, &redirectErr) {
			return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceRedirectRejected, false)
		}
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	defer func() {
		_ = response.Body.Close()
	}()

	if response.StatusCode == http.StatusNotFound {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceNotFound, true)
	}
	if response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	if response.StatusCode != http.StatusOK {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceStatusFailed, false)
	}
	if response.ContentLength > 0 && response.ContentLength != expectedSize {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceSizeMismatch, true)
	}

	body := io.LimitReader(response.Body, expectedSize+1)
	// 读取侧计数：见 progressReader 的说明。
	idleTimeout := sourceArchiveIdleTimeout
	idleTimer := time.AfterFunc(idleTimeout, cancel)
	defer idleTimer.Stop()
	source := &progressReader{reader: body, progress: progress, onRead: func() { idleTimer.Reset(idleTimeout) }}
	written, copyErr := io.CopyBuffer(writer, source, make([]byte, runtimeSourceCopyBufferSize))
	if copyErr != nil {
		closeWriter()
		// 外层用户取消 → cancelled；idle timer 只取消 attemptCtx，仍是候选超时/可重试。
		if isContextCancelled(ctx) {
			return "", runtimeInstallCancelledError()
		}
		if attemptCtx.Err() != nil {
			return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceTimeout, true)
		}
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceUnreachable, true)
	}
	if written > expectedSize {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceTooLarge, false)
	}
	if written != expectedSize {
		closeWriter()
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourceSizeMismatch, true)
	}
	if flushErr := writer.Flush(); flushErr != nil {
		closeWriter()
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeStagingFailed, false)
	}
	if closeErr := writer.Close(); closeErr != nil {
		closeWriter()
		return "", newSystemError(ErrorCodeRuntimeInstall, messageRuntimeStagingFailed, false)
	}
	host := download.HostOf(rawURL)
	if response.Request != nil && response.Request.URL != nil {
		host = response.Request.URL.Hostname()
	}
	return host, nil
}
