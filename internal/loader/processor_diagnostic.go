package loader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/platform"
)

// 本文件承载 Forge/NeoForge processor 失败的真实诊断。
//
// 旧实现把 stdout 与 stderr 合并后只给一句「请检查网络与 Java 版本」，
// 真实原因（例如参数里的 Maven 坐标没有被替换成文件路径）完全被吞掉。
// 这里把每次失败的完整事实保留下来：退出码、两路输出尾部、参数、工作目录、
// Java 版本、预期输出是否存在，并落盘到 <数据根>/logs 下供离线分析。

// ProcessorFailure 是一次 processor 失败（或产出校验失败）的完整诊断。
//
// 字段全部为脱敏后、可安全落盘与展示的内容；不包含代理口令或 Token。
type ProcessorFailure struct {
	// Index 是从 1 开始的 processor 序号。
	Index int `json:"index"`
	// Total 是本次计划中的 processor 总数。
	Total int `json:"total"`
	// Coordinate 是被执行的 Maven 坐标。
	Coordinate string `json:"processor"`
	// JavaExecutable 是实际使用的 Java 可执行文件绝对路径。
	JavaExecutable string `json:"javaExecutable"`
	// JavaMajor 是 Java 大版本；探测失败时为 0。
	JavaMajor int `json:"javaMajorVersion"`
	// WorkingDirectory 是子进程的工作目录。
	WorkingDirectory string `json:"workingDirectory"`
	// Args 是实际传给 JVM 的完整参数（不含 java 可执行文件本身，已脱敏）。
	Args []string `json:"args"`
	// ProcessorArgs 是 install_profile 声明的 processor 业务参数（已脱敏）。
	ProcessorArgs []string `json:"processorArgs"`
	// ClasspathEntries 是 classpath 条目数量（含 processor 自身）。
	ClasspathEntries int `json:"classpathEntries"`
	// ExitCode 是 Java 进程退出码；无法启动时为 -1。
	ExitCode int `json:"exitCode"`
	// StdoutTail / StderrTail 各保留最后 32 KiB。
	StdoutTail string `json:"stdoutTail"`
	StderrTail string `json:"stderrTail"`
	// ElapsedMs 是实际耗时（毫秒）。
	ElapsedMs int64 `json:"elapsedMs"`
	// ExpectedOutputs 是 install_profile.outputs 声明的预期产物路径。
	ExpectedOutputs []string `json:"expectedOutputs"`
	// OutputExists 记录每个预期产物当前是否存在。
	OutputExists map[string]bool `json:"outputExists"`
	// MissingOutputs 是不存在的预期产物（相对路径尽量转成相对数据根）。
	MissingOutputs []string `json:"missingOutputs,omitempty"`
	// Timeout 表示是否因为单个 processor 的超时被终止。
	Timeout bool `json:"timeout"`
	// Canceled 表示是否因为安装被取消而终止。
	Canceled bool `json:"canceled"`
	// Started 表示 Java 子进程是否真的启动成功。
	Started bool `json:"started"`
	// LaunchError 是子进程启动失败时的错误文本（如可执行文件不存在）。
	LaunchError string `json:"launchError,omitempty"`
	// RetriedWithAddExports 表示是否因模块访问错误追加过 --add-exports 重试。
	RetriedWithAddExports bool `json:"retriedWithAddExports"`
	// Reason 是归类后的具体原因（缺文件/缺参数/Java 失败等）。
	Reason string `json:"reason"`
	// DiagnosticFile 是完整诊断落盘的相对路径（相对数据根）；写入失败时为空。
	DiagnosticFile string `json:"diagnosticFile,omitempty"`
	// RelatedFiles 是从将被清理的临时目录抢救出的 hs_err/replay 等关联文件。
	RelatedFiles []string `json:"relatedFiles,omitempty"`
}

// processorAttempt 是单次 Java 进程执行的原始结果。
type processorAttempt struct {
	// CommandArgs 是本次实际传给 JVM 的参数（已脱敏，供诊断）。
	CommandArgs []string
	// ExitCode 为进程退出码；无法启动时为 -1。
	ExitCode int
	Stdout   string
	Stderr   string
	Elapsed  time.Duration
	Started  bool
	// LaunchError 是进程未能启动时的错误说明。
	LaunchError string
}

// processorRunOutcome 汇总一次 processor 执行（含模块访问重试）的结果。
type processorRunOutcome struct {
	Attempt  processorAttempt
	Err      error
	Timeout  bool
	Canceled bool
	Retried  bool
}

// tailBuffer 只保留最后 limit 字节的写入器。
//
// processor 的日志可能很长；失败时最有用的是靠近退出点的内容，
// 因此按「尾部 32 KiB」保留，而不是截断到最前面的 32 KiB。
type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func newTailBuffer(limit int) *tailBuffer {
	if limit <= 0 {
		limit = 32 << 10
	}
	return &tailBuffer{limit: limit}
}

// Write 实现 io.Writer，始终返回写入长度以免影响子进程输出管道。
func (b *tailBuffer) Write(data []byte) (int, error) {
	original := len(data)
	b.mu.Lock()
	defer b.mu.Unlock()
	if original >= b.limit {
		b.buf = append(b.buf[:0], data[original-b.limit:]...)
		return original, nil
	}
	if overflow := len(b.buf) + original - b.limit; overflow > 0 {
		b.buf = append(b.buf[:0], b.buf[overflow:]...)
	}
	b.buf = append(b.buf, data...)
	return original, nil
}

// String 返回当前保留的内容。
func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

// runProcessor 执行一次 processor 进程（含模块访问限制时的单次重试）。
//
// workDir 是子进程工作目录：使用本次安装的隔离临时目录，处理器只能看到
// 自己这一步的参数，不会把临时文件写到启动器进程的当前目录。
func runProcessor(ctx context.Context, javaPath, workDir, mainClass string, classpath, args []string) processorRunOutcome {
	base := processorCommand(javaPath, mainClass, classpath, args)
	attempt := runProcessorOnce(ctx, javaPath, workDir, base)
	outcome := processorRunOutcome{Attempt: attempt}
	if err := ctx.Err(); err != nil {
		outcome.Timeout = errors.Is(err, context.DeadlineExceeded)
		outcome.Canceled = errors.Is(err, context.Canceled)
		outcome.Err = err
		return outcome
	}
	succeeded := func(candidate processorAttempt) bool {
		return candidate.Started && candidate.LaunchError == "" && candidate.ExitCode == 0
	}
	if succeeded(attempt) {
		return outcome
	}
	// 模块系统限制是最常见的失败原因之一：新版 Forge 的 processor 会在
	// Java 9+ 上访问未导出的包。按需追加一次 --add-exports 再试，
	// 而不是无条件加上——无条件加会让旧版本 Java 直接拒绝启动。
	combined := attempt.Stdout + "\n" + attempt.Stderr
	if mentionsModuleAccess(combined) {
		retryAttempt := runProcessorOnce(ctx, javaPath, workDir, retryArgsWithAddExports(base))
		outcome.Retried = true
		outcome.Attempt = retryAttempt
		if err := ctx.Err(); err != nil {
			outcome.Timeout = errors.Is(err, context.DeadlineExceeded)
			outcome.Canceled = errors.Is(err, context.Canceled)
			outcome.Err = err
			return outcome
		}
		if succeeded(retryAttempt) {
			return outcome
		}
	}
	outcome.Err = errors.New("processor exited with failure")
	return outcome
}

// runProcessorOnce 启动一次 Java 进程，并分别保留 stdout / stderr 尾部。
func runProcessorOnce(ctx context.Context, javaPath, workDir string, args []string) processorAttempt {
	startedAt := time.Now()
	attempt := processorAttempt{ExitCode: -1, CommandArgs: redactProcessorArgs(args)}
	command := exec.CommandContext(ctx, javaPath, args...)
	if workDir != "" {
		command.Dir = workDir
	}
	stdout := newTailBuffer(processorMaxLogBytes)
	stderr := newTailBuffer(processorMaxLogBytes)
	command.Stdout = stdout
	command.Stderr = stderr
	command.Stdin = nil
	// 隐藏控制台窗口：processor 是后台任务，闪黑框会让用户以为出错。
	platform.Current.Process.HideWindow(command)

	runErr := command.Run()
	attempt.Elapsed = time.Since(startedAt)
	attempt.Stdout = stdout.String()
	attempt.Stderr = stderr.String()
	if command.ProcessState != nil {
		attempt.Started = true
		attempt.ExitCode = command.ProcessState.ExitCode()
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			attempt.Started = true
			attempt.ExitCode = exitErr.ExitCode()
		} else if ctx.Err() == nil {
			// 进程根本没起来（可执行文件缺失、权限不足等）。
			attempt.LaunchError = runErr.Error()
			attempt.ExitCode = -1
		}
	}
	return attempt
}

// retryArgsWithAddExports 返回追加模块导出参数后的命令行。
func retryArgsWithAddExports(base []string) []string {
	retry := make([]string, 0, len(base)+2)
	retry = append(retry, "--add-exports", "cpw.mods.bootstraplauncher/cpw.mods.bootstraplauncher=ALL-UNNAMED")
	retry = append(retry, base...)
	return retry
}

// javaVersionPattern / buildPattern 与 launch 包的 Java 版本解析规则保持一致。
var (
	processorJavaVersionPattern = regexp.MustCompile(`(?i)(?:java|openjdk)\s+version\s+"([^"]+)"`)
	processorBuildPattern       = regexp.MustCompile(`(?i)(?:Runtime Environment|Server VM|64-Bit Server VM)\s+\(build\s+([^)]+)\)`)
	processorLeadingDigit       = regexp.MustCompile(`^([0-9]+)`)
	processorLegacyPrefix       = regexp.MustCompile(`^1\.([0-9]+)`)
)

// parseProcessorJavaMajor 从 `java -version` 输出中解析主版本号（8/17/21…）。
func parseProcessorJavaMajor(output string) int {
	for _, pattern := range []*regexp.Regexp{processorJavaVersionPattern, processorBuildPattern} {
		for _, line := range strings.Split(output, "\n") {
			match := pattern.FindStringSubmatch(line)
			if len(match) < 2 {
				continue
			}
			value := strings.TrimSpace(match[1])
			if legacy := processorLegacyPrefix.FindStringSubmatch(value); len(legacy) >= 2 {
				if major, err := strconv.Atoi(legacy[1]); err == nil && major >= 2 {
					return major
				}
			}
			if leading := processorLeadingDigit.FindStringSubmatch(value); len(leading) >= 2 {
				if major, err := strconv.Atoi(leading[1]); err == nil {
					return major
				}
			}
		}
	}
	return 0
}

// probeJavaMajor 实际执行一次 `java -version` 取得大版本；失败返回 0。
func probeJavaMajor(ctx context.Context, javaPath string) int {
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	command := exec.CommandContext(probeCtx, javaPath, "-version")
	platform.Current.Process.HideWindow(command)
	output, err := command.CombinedOutput()
	if len(output) == 0 && err != nil {
		return 0
	}
	return parseProcessorJavaMajor(string(output))
}

// redactProcessorArgs 对完整命令行参数做凭证脱敏，路径保持原样便于定位。
func redactProcessorArgs(args []string) []string {
	result := make([]string, len(args))
	for index, arg := range args {
		result[index] = redactProcessorArg(arg)
	}
	return result
}

var (
	processorCredentialKey = regexp.MustCompile(`(?i)(password|passwd|secret|token|apikey|api_key|proxyuser|proxyuser|username)=([^&\s]*)`)
	processorURLCredential = regexp.MustCompile(`://([^/@\s]+)@`)
)

// redactProcessorArg 脱敏单个参数里的密码、Token 与 URL 用户信息。
func redactProcessorArg(arg string) string {
	replaced := processorCredentialKey.ReplaceAllString(arg, "${1}=***")
	replaced = processorURLCredential.ReplaceAllString(replaced, "://***@")
	return replaced
}

// resolveAndWriteProcessorFailure 补齐诊断文件并把诊断挂到返回的 loader 错误上。
func resolveAndWriteProcessorFailure(plan ForgeInstallPlan, diagnostic ProcessorFailure) ProcessorFailure {
	diagnostic.DiagnosticFile = writeProcessorFailureReport(plan, diagnostic)
	return diagnostic
}

// writeProcessorFailureReport 把完整诊断写入 <root>/logs 下的独立文件。
//
// 不能依赖结构化日志承载 32 KiB 的 stderr：日志字段会统一脱敏并截断到
// 几百字符，刻意丢弃尾部正好丢掉真正的原因。这里单独写原始尾部。
func writeProcessorFailureReport(plan ForgeInstallPlan, diagnostic ProcessorFailure) string {
	if strings.TrimSpace(plan.Root) == "" {
		return ""
	}
	logsDir := filepath.Join(plan.Root, "logs")
	if err := os.MkdirAll(logsDir, 0o755); err != nil {
		return ""
	}
	name := fmt.Sprintf("processor-failure-%s-%02d.txt", time.Now().Format("20060102-150405.000"), diagnostic.Index)
	absolute := filepath.Join(logsDir, name)
	// 毫秒级时间戳在快速机器上可能同毫秒重复（同一处理器连续两次失败），
	// 已存在时追加序号后缀，保证旧证据不被覆盖。
	for sequence := 1; ; sequence++ {
		if _, statErr := os.Stat(absolute); os.IsNotExist(statErr) {
			break
		}
		name = fmt.Sprintf("processor-failure-%s-%02d-%d.txt", time.Now().Format("20060102-150405.000"), diagnostic.Index, sequence)
		absolute = filepath.Join(logsDir, name)
	}
	if err := os.WriteFile(absolute, []byte(formatProcessorFailureReport(diagnostic)), 0o644); err != nil {
		return ""
	}
	return "logs/" + name
}

// formatProcessorFailureReport 输出人类可读的诊断文本。
func formatProcessorFailureReport(diagnostic ProcessorFailure) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "NineVoxel Launcher - Forge/NeoForge processor failure\n")
	fmt.Fprintf(&builder, "index: %d/%d\n", diagnostic.Index, diagnostic.Total)
	fmt.Fprintf(&builder, "processor: %s\n", diagnostic.Coordinate)
	fmt.Fprintf(&builder, "javaExecutable: %s\n", diagnostic.JavaExecutable)
	fmt.Fprintf(&builder, "javaMajorVersion: %d\n", diagnostic.JavaMajor)
	fmt.Fprintf(&builder, "workingDirectory: %s\n", diagnostic.WorkingDirectory)
	fmt.Fprintf(&builder, "classpathEntries: %d\n", diagnostic.ClasspathEntries)
	fmt.Fprintf(&builder, "exitCode: %d\n", diagnostic.ExitCode)
	fmt.Fprintf(&builder, "timeout: %t\n", diagnostic.Timeout)
	fmt.Fprintf(&builder, "canceled: %t\n", diagnostic.Canceled)
	fmt.Fprintf(&builder, "started: %t\n", diagnostic.Started)
	if diagnostic.LaunchError != "" {
		fmt.Fprintf(&builder, "launchError: %s\n", diagnostic.LaunchError)
	}
	fmt.Fprintf(&builder, "elapsedMs: %d\n", diagnostic.ElapsedMs)
	fmt.Fprintf(&builder, "retriedWithAddExports: %t\n", diagnostic.RetriedWithAddExports)
	fmt.Fprintf(&builder, "reason: %s\n", diagnostic.Reason)
	if diagnostic.DiagnosticFile != "" {
		fmt.Fprintf(&builder, "diagnosticFile: %s\n", diagnostic.DiagnosticFile)
	}
	for _, related := range diagnostic.RelatedFiles {
		fmt.Fprintf(&builder, "relatedFile: %s\n", related)
	}
	builder.WriteString("\n[processor args]\n")
	for _, arg := range diagnostic.ProcessorArgs {
		builder.WriteString("  " + arg + "\n")
	}
	builder.WriteString("\n[full JVM args]\n")
	for _, arg := range diagnostic.Args {
		builder.WriteString("  " + arg + "\n")
	}
	builder.WriteString("\n[expected outputs]\n")
	for _, output := range diagnostic.ExpectedOutputs {
		fmt.Fprintf(&builder, "  %s exists=%t\n", output, diagnostic.OutputExists[output])
	}
	if len(diagnostic.ExpectedOutputs) == 0 {
		builder.WriteString("  (none declared)\n")
	}
	builder.WriteString("\n[stdout tail (last 32 KiB)]\n")
	builder.WriteString(diagnostic.StdoutTail)
	builder.WriteString("\n\n[stderr tail (last 32 KiB)]\n")
	builder.WriteString(diagnostic.StderrTail)
	builder.WriteString("\n")
	return builder.String()
}

// buildProcessorFailure 根据一次执行结果构造完整诊断。
func buildProcessorFailure(plan ForgeInstallPlan, step ProcessorStep, index, total int, javaPath string, javaMajor int, workDir string, classpath []string, outcome processorRunOutcome) ProcessorFailure {
	attempt := outcome.Attempt
	outputs := make([]string, 0, len(step.Outputs))
	exists := make(map[string]bool, len(step.Outputs))
	missing := make([]string, 0)
	for _, output := range step.Outputs {
		outputs = append(outputs, output.AbsolutePath)
		present := false
		if info, err := os.Stat(output.AbsolutePath); err == nil && info.Mode().IsRegular() {
			present = true
		}
		exists[output.AbsolutePath] = present
		if !present {
			missing = append(missing, processorDisplayPath(plan.Root, output.AbsolutePath))
		}
	}
	diagnostic := ProcessorFailure{
		Index:                 index + 1,
		Total:                 total,
		Coordinate:            step.JarCoordinate,
		JavaExecutable:        javaPath,
		JavaMajor:             javaMajor,
		WorkingDirectory:      workDir,
		Args:                  redactProcessorArgs(attempt.CommandArgs),
		ProcessorArgs:         redactProcessorArgs(step.Args),
		ClasspathEntries:      len(classpath),
		ExitCode:              attempt.ExitCode,
		StdoutTail:            attempt.Stdout,
		StderrTail:            attempt.Stderr,
		ElapsedMs:             attempt.Elapsed.Milliseconds(),
		ExpectedOutputs:       outputs,
		OutputExists:          exists,
		MissingOutputs:        missing,
		Timeout:               outcome.Timeout,
		Canceled:              outcome.Canceled,
		Started:               attempt.Started,
		LaunchError:           attempt.LaunchError,
		RetriedWithAddExports: outcome.Retried,
	}
	diagnostic.Reason = classifyProcessorFailure(diagnostic)
	return diagnostic
}

// classifyProcessorFailure 给出可操作的具体原因，而不是笼统的「执行失败」。
func classifyProcessorFailure(diagnostic ProcessorFailure) string {
	stderr := strings.ToLower(diagnostic.StderrTail)
	stdout := strings.ToLower(diagnostic.StdoutTail)
	output := stderr + "\n" + stdout
	switch {
	case diagnostic.Canceled:
		return "安装已取消，processor 被终止"
	case diagnostic.Timeout:
		return "processor 执行超时（5 分钟），已终止"
	case !diagnostic.Started && diagnostic.LaunchError != "":
		return "Java 无法启动：" + truncateProcessorRunes(cleanProcessorOutput(diagnostic.LaunchError), 160)
	case strings.Contains(output, "outofmemoryerror"):
		return "Java 内存不足（OutOfMemoryError）"
	case strings.Contains(output, "no space left") || strings.Contains(output, "not enough space"):
		return "磁盘空间不足"
	case strings.Contains(output, "filenotfoundexception") || strings.Contains(output, "nosuchfileexception") || strings.Contains(output, "the system cannot find the file specified"):
		return "缺少输入文件（FileNotFoundException/NoSuchFileException）"
	case strings.Contains(output, "classnotfoundexception") || strings.Contains(output, "noclassdeffounderror"):
		return "缺少类或依赖（ClassNotFoundException/NoClassDefFoundError）"
	case strings.Contains(output, "unsupportedclassversionerror"):
		return "Java 版本与 processor 不兼容（UnsupportedClassVersionError）"
	case strings.Contains(output, "illegalaccesserror") || strings.Contains(output, "does not export") || strings.Contains(output, "not export"):
		return "模块访问受限（illegal access / 未导出包）"
	case strings.Contains(output, "illegalargumentexception") || strings.Contains(output, "invalid argument") || strings.Contains(output, "missing required option"):
		return "processor 参数不被接受或缺少必需参数"
	case strings.Contains(output, "zipexception") || strings.Contains(output, "corrupt"):
		return "依赖或输入文件已损坏（ZipException/corrupt）"
	case diagnostic.ExitCode != 0:
		return "Java 进程非零退出"
	default:
		return "processor 退出码为 0，但预期输出校验失败"
	}
}

// processorCoreLine 取 stderr 里最能说明问题的一行；没有则退回 stdout。
func processorCoreLine(diagnostic ProcessorFailure) (string, bool) {
	if line := pickMostRelevantLine(diagnostic.StderrTail); line != "" {
		return line, true
	}
	if line := pickMostRelevantLine(diagnostic.StdoutTail); line != "" {
		return line, false
	}
	if diagnostic.LaunchError != "" {
		return truncateProcessorRunes(cleanProcessorOutput(diagnostic.LaunchError), 220), true
	}
	return "", false
}

// pickMostRelevantLine 优先挑出异常/错误行，其次挑最后一条非空行。
func pickMostRelevantLine(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	keywords := []string{"exception", "error", "caused by", "failed", "cannot find", "not found"}
	for _, line := range lines {
		cleaned := cleanProcessorOutput(line)
		if cleaned == "" {
			continue
		}
		lower := strings.ToLower(cleaned)
		for _, keyword := range keywords {
			if strings.Contains(lower, keyword) {
				return truncateProcessorRunes(cleaned, 220)
			}
		}
	}
	for index := len(lines) - 1; index >= 0; index-- {
		if cleaned := cleanProcessorOutput(lines[index]); cleaned != "" {
			return truncateProcessorRunes(cleaned, 220)
		}
	}
	return ""
}

// cleanProcessorOutput 折叠空白，保证核心行可以进入单行错误文案。
func cleanProcessorOutput(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

// truncateProcessorRunes 按字符截断诊断文本，超出部分加省略号。
func truncateProcessorRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

// processorDisplayPath 把数据根下的绝对路径转为相对路径，其余保持不变。
func processorDisplayPath(root, absolute string) string {
	if relative, err := filepath.Rel(root, absolute); err == nil && !strings.HasPrefix(relative, "..") {
		return filepath.ToSlash(relative)
	}
	return absolute
}

// processorFailureMessage 构造界面可见的失败说明。
//
// 第一行必须同时包含：processor 坐标、序号、退出码、timeout 状态、具体原因与
// stderr 核心内容；缺少的预期输出直接列在末尾，便于用户判断是环境问题还是产物问题。
func processorDiagnosticMessage(diagnostic ProcessorFailure) string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "processor #%d/%d %s 失败：exit code %d，timeout=%t，耗时 %.2fs",
		diagnostic.Index, diagnostic.Total, diagnostic.Coordinate,
		diagnostic.ExitCode, diagnostic.Timeout, float64(diagnostic.ElapsedMs)/1000)
	if diagnostic.JavaMajor > 0 {
		fmt.Fprintf(&builder, "，Java %d", diagnostic.JavaMajor)
	}
	if diagnostic.Reason != "" {
		builder.WriteString("；" + diagnostic.Reason)
	}
	if line, fromStderr := processorCoreLine(diagnostic); line != "" {
		if fromStderr {
			builder.WriteString("；stderr: " + line)
		} else {
			builder.WriteString("；输出: " + line)
		}
	}
	if len(diagnostic.MissingOutputs) > 0 {
		builder.WriteString("；缺少预期输出: " + strings.Join(diagnostic.MissingOutputs, ", "))
	}
	return builder.String()
}
