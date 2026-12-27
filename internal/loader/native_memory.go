package loader

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// isNativeMemoryFailure 识别 HotSpot 的本地内存/提交内存不足，而非普通程序异常。
func isNativeMemoryFailure(outcome processorRunOutcome) bool {
	combined := strings.ToLower(outcome.Attempt.Stdout + "\n" + outcome.Attempt.Stderr)
	return strings.Contains(combined, "native memory allocation") &&
		strings.Contains(combined, "insufficient memory")
}

// preserveNativeMemoryReports 把临时目录里的 hs_err/replay 文件复制到持久日志目录。
//
// processor 的临时目录在安装退出时会被删除，原实现因此连 JVM 崩溃报告一起丢失。
// 只抢救 JVM 生成且文件名固定的文本日志，不复制任意临时文件。
func preserveNativeMemoryReports(plan ForgeInstallPlan, index int) []string {
	if strings.TrimSpace(plan.Root) == "" || strings.TrimSpace(plan.TempDir) == "" {
		return nil
	}
	entries, err := os.ReadDir(plan.TempDir)
	if err != nil {
		return nil
	}
	logsDir := filepath.Join(plan.Root, "logs")
	if os.MkdirAll(logsDir, 0o755) != nil {
		return nil
	}
	stamp := time.Now().Format("20060102-150405.000")
	preserved := make([]string, 0, 2)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		lower := strings.ToLower(name)
		if !(strings.HasPrefix(lower, "hs_err_pid") || strings.HasPrefix(lower, "replay_pid")) || !strings.HasSuffix(lower, ".log") {
			continue
		}
		raw, readErr := os.ReadFile(filepath.Join(plan.TempDir, name))
		if readErr != nil || len(raw) == 0 || len(raw) > 16<<20 {
			continue
		}
		targetName := "processor-native-" + stamp + "-" + itoaProcessor(index) + "-" + name
		if os.WriteFile(filepath.Join(logsDir, targetName), raw, 0o644) == nil {
			preserved = append(preserved, "logs/"+targetName)
		}
	}
	return preserved
}

func itoaProcessor(value int) string {
	if value < 0 {
		value = 0
	}
	if value < 10 {
		return string(rune('0' + value))
	}
	digits := make([]byte, 0, 3)
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	return string(digits)
}
