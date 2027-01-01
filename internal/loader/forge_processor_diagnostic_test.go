package loader

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 本文件覆盖真实 Forge 47.4.32 安装配置的参数构造，以及 processor 失败诊断。
//
// 真实安装器的 install_profile.json/version.json 来自官方
// forge-1.20.1-47.4.32-installer.jar，放在 testdata 下；测试不访问网络，
// processor 依赖解析由 stubProcessorJar 替换。

func buildRealForgeInstaller(t *testing.T) string {
	t.Helper()
	profile, err := os.ReadFile(filepath.Join("testdata", "forge-47.4.32-install_profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	version, err := os.ReadFile(filepath.Join("testdata", "forge-47.4.32-version.json"))
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "forge-1.20.1-47.4.32-installer.jar")
	file, err := os.Create(target)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	write := func(name string, body []byte) {
		entry, createErr := archive.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write(body); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	write("install_profile.json", profile)
	write("version.json", version)
	// data.BINPATCH 引用 /data/client.lzma；PlanForgeInstall 会把 data 预先解压到
	// 临时目录，因此夹具只需提供同名占位内容（不校验内容）。
	write("data/client.lzma", []byte("fixture"))
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return target
}

// TestPlanForgeInstallRealForge47432 验证真实 47.4.32 安装配置能生成与官方
// 安装器一致的 processor 参数：方括号 Maven 坐标、{ROOT}、{MINECRAFT_JAR}、
// 内置变量、输出路径与工作目录全部落到预期位置。
func TestPlanForgeInstallRealForge47432(t *testing.T) {
	stubProcessorJar(t)
	root, vanillaJar := prepareRoot(t, "1.20.1")
	parentDir := filepath.Join(root, "versions", "1.20.1")
	if err := os.MkdirAll(parentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	parent := `{"id":"1.20.1","libraries":[{"name":"net.sf.jopt-simple:jopt-simple:5.0.4","downloads":{"artifact":{"path":"net/sf/jopt-simple/jopt-simple/5.0.4/jopt-simple-5.0.4.jar","url":"https://libraries.minecraft.net/net/sf/jopt-simple/jopt-simple/5.0.4/jopt-simple-5.0.4.jar","sha1":"4fdac2fbe92dfad86aa6e9301736f6b4342a3f5c","size":78146}}}]}`
	if err := os.WriteFile(filepath.Join(parentDir, "1.20.1.json"), []byte(parent), 0o644); err != nil {
		t.Fatal(err)
	}
	installer := buildRealForgeInstaller(t)

	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, vanillaJar, testSelector)
	if planErr != nil {
		t.Fatalf("规划真实 Forge 47.4.32 失败：%s", planErr.Message)
	}
	defer CleanupTempDir(plan)

	if plan.Root != root {
		t.Fatalf("Root = %q，期望 %q", plan.Root, root)
	}
	if plan.MinecraftJarSource != vanillaJar {
		t.Fatalf("MinecraftJarSource = %q，期望 %q", plan.MinecraftJarSource, vanillaJar)
	}
	if len(plan.Processors) != 6 {
		t.Fatalf("client processor 数量 = %d，期望 6", len(plan.Processors))
	}
	if len(plan.ProcessorJars) != 28 {
		t.Fatalf("processor 依赖数量 = %d，期望 28", len(plan.ProcessorJars))
	}
	if len(plan.Libraries) != 63 {
		t.Fatalf("loader 依赖数量 = %d，期望 63", len(plan.Libraries))
	}
	var runtimeJopt, processorJopt, alphaInstallOnly bool
	for _, library := range plan.Libraries {
		switch library.TargetRelPath {
		case "libraries/net/sf/jopt-simple/jopt-simple/5.0.4/jopt-simple-5.0.4.jar":
			runtimeJopt = true
		case "libraries/net/sf/jopt-simple/jopt-simple/6.0-alpha-3/jopt-simple-6.0-alpha-3.jar":
			processorJopt = true
			for _, excluded := range plan.InstallOnlyLibraries {
				if excluded == library.TargetRelPath {
					alphaInstallOnly = true
					break
				}
			}
		}
	}
	if !runtimeJopt || !processorJopt || !alphaInstallOnly {
		t.Fatalf("Forge 47.4.32 的父运行库或 processor 库未完整规划：runtime=%t processor=%t installOnly=%t", runtimeJopt, processorJopt, alphaInstallOnly)
	}
	for _, excluded := range plan.InstallOnlyLibraries {
		if strings.Contains(excluded, "jopt-simple/5.0.4") {
			t.Fatalf("父版本运行库被标为安装期专用：%s", excluded)
		}
	}

	// 第一个客户端 processor：installertools MCP_DATA 的 --input 原本是
	// `[de.oceanlabs.mcp:mcp_config:1.20.1-20230612.114412@zip]`。
	// 旧实现没有替换方括号坐标，Java 进程会因找不到输入文件非零退出。
	first := plan.Processors[0]
	if first.JarCoordinate != "net.minecraftforge:installertools:1.4.1" {
		t.Fatalf("第一个 processor = %q", first.JarCoordinate)
	}
	argValue := func(args []string, flag string) string {
		for index, arg := range args {
			if arg == flag && index+1 < len(args) {
				return args[index+1]
			}
		}
		return ""
	}
	expectedMCPConfig := filepath.Join(root, "libraries", "de", "oceanlabs", "mcp", "mcp_config",
		"1.20.1-20230612.114412", "mcp_config-1.20.1-20230612.114412.zip")
	if got := argValue(first.Args, "--input"); got != expectedMCPConfig {
		t.Fatalf("MCP_DATA --input = %q，期望 %q", got, expectedMCPConfig)
	}
	expectedMappings := filepath.Join(root, "libraries", "de", "oceanlabs", "mcp", "mcp_config",
		"1.20.1-20230612.114412", "mcp_config-1.20.1-20230612.114412-mappings.txt")
	if got := argValue(first.Args, "--output"); got != expectedMappings {
		t.Fatalf("MCP_DATA --output = %q，期望 %q", got, expectedMappings)
	}
	if got := argValue(first.Args, "--task"); got != "MCP_DATA" {
		t.Fatalf("--task = %q", got)
	}

	// 所有 processor 参数里不得残留 {VAR} 或 [maven] 未替换形式。
	for index, step := range plan.Processors {
		for _, arg := range step.Args {
			if strings.HasPrefix(arg, "{") || strings.HasPrefix(arg, "[") {
				t.Fatalf("processor #%d 参数未替换：%q", index+1, arg)
			}
		}
	}

	// jarsplitter：输入必须是隔离的原版副本；输出路径在共享 libraries 下。
	var splitter ProcessorStep
	for _, step := range plan.Processors {
		if strings.Contains(step.JarCoordinate, "jarsplitter") {
			splitter = step
			break
		}
	}
	if splitter.JarCoordinate == "" {
		t.Fatal("未找到 jarsplitter processor")
	}
	expectedMinecraftJar := filepath.Join(plan.TempDir, minecraftJarFileName)
	if got := argValue(splitter.Args, "--input"); got != expectedMinecraftJar {
		t.Fatalf("jarsplitter --input = %q，期望隔离副本 %q", got, expectedMinecraftJar)
	}
	expectedSlim := filepath.Join(root, "libraries", "net", "minecraft", "client",
		"1.20.1-20230612.114412", "client-1.20.1-20230612.114412-slim.jar")
	expectedExtra := filepath.Join(root, "libraries", "net", "minecraft", "client",
		"1.20.1-20230612.114412", "client-1.20.1-20230612.114412-extra.jar")
	if got := argValue(splitter.Args, "--slim"); got != expectedSlim {
		t.Fatalf("jarsplitter --slim = %q，期望 %q", got, expectedSlim)
	}
	if got := argValue(splitter.Args, "--extra"); got != expectedExtra {
		t.Fatalf("jarsplitter --extra = %q，期望 %q", got, expectedExtra)
	}
	if len(splitter.Outputs) != 2 {
		t.Fatalf("jarsplitter outputs = %d，期望 2", len(splitter.Outputs))
	}
	for _, output := range splitter.Outputs {
		if output.AbsolutePath != expectedSlim && output.AbsolutePath != expectedExtra {
			t.Fatalf("jarsplitter 产出路径异常：%q", output.AbsolutePath)
		}
	}

	// binarypatcher：{BINPATCH} 来自安装器解压；{PATCHED} 来自 data 的 Maven 坐标。
	var patcher ProcessorStep
	for _, step := range plan.Processors {
		if strings.Contains(step.JarCoordinate, "binarypatcher") {
			patcher = step
		}
	}
	expectedBinpatch := filepath.Join(plan.TempDir, "data", "client.lzma")
	if got := argValue(patcher.Args, "--apply"); got != expectedBinpatch {
		t.Fatalf("binarypatcher --apply = %q，期望 %q", got, expectedBinpatch)
	}
	expectedPatched := filepath.Join(root, "libraries", "net", "minecraftforge", "forge",
		"1.20.1-47.4.32", "forge-1.20.1-47.4.32-client.jar")
	if got := argValue(patcher.Args, "--output"); got != expectedPatched {
		t.Fatalf("binarypatcher --output = %q，期望 %q", got, expectedPatched)
	}

	// 内置 {SIDE} 在整个计划中应为 client。
	foundSide := false
	for _, step := range plan.Processors {
		for index, arg := range step.Args {
			if arg == "--side" && index+1 < len(step.Args) {
				if step.Args[index+1] != "client" {
					t.Fatalf("{SIDE} = %q，期望 client", step.Args[index+1])
				}
				foundSide = true
			}
			if strings.Contains(arg, "1.20.1") && arg == "{MINECRAFT_VERSION}" {
				t.Fatalf("{MINECRAFT_VERSION} 未替换")
			}
		}
	}
	if !foundSide {
		t.Fatal("真实 Forge profile 应包含 --side {SIDE} 的 processor")
	}
}

// TestProcessorJavaMajorParsing 覆盖 Java 8/17/21 的版本输出解析。
func TestProcessorJavaMajorParsing(t *testing.T) {
	cases := []struct {
		output string
		want   int
	}{
		{`java version "1.8.0_401"` + "\nJava(TM) SE Runtime Environment (build 1.8.0_401-b10)", 8},
		{`openjdk version "17.0.9" 2023-10-17` + "\nOpenJDK Runtime Environment (build 17.0.9+9)", 17},
		{`openjdk version "21" 2023-09-19` + "\nOpenJDK 64-Bit Server VM (build 21+35-LTS-2513, mixed mode)", 21},
		{`Picked up JAVA_TOOL_OPTIONS: -Dfile.encoding=UTF-8`, 0},
	}
	for _, item := range cases {
		if got := parseProcessorJavaMajor(item.output); got != item.want {
			t.Fatalf("parseProcessorJavaMajor(%q) = %d，期望 %d", item.output, got, item.want)
		}
	}
}

// TestProcessorArgsRedaction 验证代理口令、Token 与 URL 用户信息被脱敏，
// 同时保留绝对路径以便定位真实原因。
func TestProcessorArgsRedaction(t *testing.T) {
	args := []string{
		"-Djava.net.useSystemProxies=true",
		"-Dhttp.proxyHost=127.0.0.1",
		"-Dhttp.proxyPassword=super-secret",
		"--token=abc123",
		"--url=http://user:pass@example.com/repo",
		`C:\Games\NineVoxel\libraries\input.zip`,
	}
	redacted := redactProcessorArgs(args)
	joined := strings.Join(redacted, "\n")
	for _, secret := range []string{"super-secret", "abc123", "user:pass@"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("脱敏后仍包含凭证 %q：%s", secret, joined)
		}
	}
	if !strings.Contains(joined, `C:\Games\NineVoxel\libraries\input.zip`) {
		t.Fatalf("脱敏不应隐藏定位所需的路径：%s", joined)
	}
	if !strings.Contains(joined, "-Dhttp.proxyHost=127.0.0.1") {
		t.Fatalf("代理主机不是凭证，应保留：%s", joined)
	}
}

// TestTailBufferKeepsLastBytes 验证 stdout/stderr 只保留最后 32 KiB。
func TestTailBufferKeepsLastBytes(t *testing.T) {
	buffer := newTailBuffer(8)
	for _, chunk := range []string{"abc", "defg", "hijklmnop"} {
		if _, err := buffer.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if got := buffer.String(); got != "ijklmnop" {
		t.Fatalf("tail = %q，期望最后 8 字节", got)
	}
}

// TestRunProcessorOnceCapturesStreamsAndExitCode 启动一个真实系统子进程，
// 验证 stdout/stderr 分开收集、退出码与耗时是真实观测值。
func TestRunProcessorOnceCapturesStreamsAndExitCode(t *testing.T) {
	var javaPath string
	var args []string
	if runtime.GOOS == "windows" {
		javaPath = "cmd.exe"
		args = []string{"/d", "/c", "echo stdout-line& echo stderr-line 1>&2 & exit /b 7"}
	} else {
		javaPath = "/bin/sh"
		args = []string{"-c", "echo stdout-line; echo stderr-line >&2; exit 7"}
	}
	attempt := runProcessorOnce(context.Background(), javaPath, t.TempDir(), args)
	if !attempt.Started {
		t.Fatalf("子进程未启动：%+v", attempt)
	}
	if attempt.ExitCode != 7 {
		t.Fatalf("exit code = %d，期望 7；stdout=%q stderr=%q", attempt.ExitCode, attempt.Stdout, attempt.Stderr)
	}
	if !strings.Contains(attempt.Stdout, "stdout-line") {
		t.Fatalf("stdout = %q", attempt.Stdout)
	}
	if !strings.Contains(attempt.Stderr, "stderr-line") {
		t.Fatalf("stderr = %q", attempt.Stderr)
	}
	if attempt.Stdout == attempt.Stderr {
		t.Fatal("stdout 与 stderr 不应混在同一个缓冲区")
	}
	if attempt.Elapsed <= 0 {
		t.Fatalf("elapsed = %v，期望为正", attempt.Elapsed)
	}
}

// TestProcessorFailureMessageExposesRealCause 验证用户可见错误包含坐标、退出码、
// timeout 状态、stderr 核心内容，并能区分缺文件/缺参数/Java 启动失败。
func TestProcessorFailureMessageExposesRealCause(t *testing.T) {
	base := ProcessorFailure{
		Index:            1,
		Total:            6,
		Coordinate:       "net.minecraftforge:installertools:1.4.1",
		JavaExecutable:   `C:\Java\jdk-17\bin\java.exe`,
		JavaMajor:        17,
		WorkingDirectory: `C:\data\temp\forge-extract`,
		ClasspathEntries: 8,
		ExitCode:         1,
		ElapsedMs:        1420,
		StdoutTail:       "Extracting...",
		StderrTail:       "java.io.FileNotFoundException: C:\\data\\libraries\\missing.zip (The system cannot find the file specified)\n\tat InstallerTools.main(InstallerTools.java:42)\n",
		ExpectedOutputs:  []string{`C:\data\libraries\mappings.txt`},
		OutputExists:     map[string]bool{`C:\data\libraries\mappings.txt`: false},
		MissingOutputs:   []string{"libraries/mappings.txt"},
	}
	diagnostic := base
	diagnostic.Reason = classifyProcessorFailure(diagnostic)
	if !strings.Contains(diagnostic.Reason, "缺少输入文件") {
		t.Fatalf("原因归类 = %q，期望缺少输入文件", diagnostic.Reason)
	}
	message := processorDiagnosticMessage(diagnostic)
	for _, want := range []string{
		"net.minecraftforge:installertools:1.4.1",
		"exit code 1",
		"timeout=false",
		"FileNotFoundException",
		"缺少输入文件",
		"缺少预期输出",
		"Java 17",
	} {
		if !strings.Contains(message, want) {
			t.Fatalf("失败文案缺少 %q：%s", want, message)
		}
	}

	timeout := base
	timeout.ExitCode = -1
	timeout.Timeout = true
	timeout.StderrTail = ""
	timeout.StdoutTail = ""
	timeout.MissingOutputs = nil
	timeout.Reason = classifyProcessorFailure(timeout)
	if !strings.Contains(timeout.Reason, "超时") {
		t.Fatalf("超时原因 = %q", timeout.Reason)
	}
	timeoutMessage := processorDiagnosticMessage(timeout)
	if !strings.Contains(timeoutMessage, "timeout=true") {
		t.Fatalf("超时文案缺少 timeout=true：%s", timeoutMessage)
	}

	launch := base
	launch.Started = false
	launch.LaunchError = "fork/exec: The system cannot find the file specified"
	launch.ExitCode = -1
	launch.StderrTail = ""
	launch.StdoutTail = ""
	launch.MissingOutputs = nil
	launch.Reason = classifyProcessorFailure(launch)
	if !strings.Contains(launch.Reason, "Java 无法启动") {
		t.Fatalf("Java 启动失败原因 = %q", launch.Reason)
	}
	if message := processorDiagnosticMessage(launch); !strings.Contains(message, "Java 无法启动") {
		t.Fatalf("Java 启动失败文案 = %s", message)
	}

	argument := base
	argument.StderrTail = "java.lang.IllegalArgumentException: Missing required option: --input\n"
	argument.MissingOutputs = nil
	argument.Reason = classifyProcessorFailure(argument)
	if !strings.Contains(argument.Reason, "参数") {
		t.Fatalf("参数错误原因 = %q", argument.Reason)
	}
}

// TestProcessorFailureReportPersistsFullDiagnostics 验证诊断文件包含全部事实，
// 包括两路输出尾部、完整参数、工作目录、Java 版本与输出文件状态。
func TestProcessorFailureReportPersistsFullDiagnostics(t *testing.T) {
	root := t.TempDir()
	plan := ForgeInstallPlan{Root: root}
	diagnostic := ProcessorFailure{
		Index:            2,
		Total:            6,
		Coordinate:       "net.minecraftforge:installertools:1.4.1",
		JavaExecutable:   `C:\Java\jdk-17\bin\java.exe`,
		JavaMajor:        17,
		WorkingDirectory: `C:\data\temp`,
		Args:             []string{"-Dhttp.proxyPassword=***", "-cp", "a.jar;b.jar", "Main", "--input", "x"},
		ProcessorArgs:    []string{"--input", "x"},
		ClasspathEntries: 2,
		ExitCode:         7,
		StdoutTail:       "stdout tail marker",
		StderrTail:       "stderr tail marker",
		ElapsedMs:        1420,
		ExpectedOutputs:  []string{`C:\data\out.jar`},
		OutputExists:     map[string]bool{`C:\data\out.jar`: false},
		MissingOutputs:   []string{"out.jar"},
		Timeout:          false,
		Started:          true,
		Reason:           "Java 进程非零退出",
	}
	diagnostic = resolveAndWriteProcessorFailure(plan, diagnostic)
	if diagnostic.DiagnosticFile == "" {
		t.Fatal("未写入诊断文件")
	}
	body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(diagnostic.DiagnosticFile)))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	for _, want := range []string{
		"index: 2/6",
		"processor: net.minecraftforge:installertools:1.4.1",
		"javaExecutable: C:\\Java\\jdk-17\\bin\\java.exe",
		"javaMajorVersion: 17",
		"workingDirectory: C:\\data\\temp",
		"classpathEntries: 2",
		"exitCode: 7",
		"timeout: false",
		"elapsedMs: 1420",
		"stdout tail marker",
		"stderr tail marker",
		"exists=false",
		"-Dhttp.proxyPassword=***",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("诊断文件缺少 %q：\n%s", want, text)
		}
	}
	if strings.Contains(text, "super-secret") {
		t.Fatal("诊断文件不应包含原始凭证")
	}
	// 同一计划再次失败应写入新的文件，不覆盖旧证据。
	second := resolveAndWriteProcessorFailure(plan, diagnostic)
	if second.DiagnosticFile == diagnostic.DiagnosticFile {
		t.Fatalf("两次失败诊断写入了同一个文件：%s", second.DiagnosticFile)
	}
}

// TestResolveMavenReferenceRejectsInvalidCoordinate 防止畸形参数被当作路径接受。
func TestResolveMavenReferenceRejectsInvalidCoordinate(t *testing.T) {
	resolver := &forgeValueResolver{root: t.TempDir()}
	if _, err := resolver.substitute("[../evil:artifact:1.0]"); err == nil {
		t.Fatal("路径穿越的 Maven 坐标应被拒绝")
	}
	value, err := resolver.substitute("[com.example:demo:1.2.3:all@zip]")
	if err != nil {
		t.Fatalf("合法坐标解析失败：%s", err.Message)
	}
	want := filepath.Join(resolver.root, "libraries", "com", "example", "demo", "1.2.3", "demo-1.2.3-all.zip")
	if value != want {
		t.Fatalf("解析结果 = %q，期望 %q", value, want)
	}
	_ = time.Now()
}
