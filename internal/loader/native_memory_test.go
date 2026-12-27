package loader

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNativeMemoryFailureClassificationAndReportPreservation(t *testing.T) {
	outcome := processorRunOutcome{Attempt: processorAttempt{Stderr: "Native memory allocation (malloc) failed to allocate 123 bytes. Error detail: Chunk::new\n# There is insufficient memory for the Java Runtime Environment to continue."}}
	if !isNativeMemoryFailure(outcome) {
		t.Fatal("应识别 JVM 本地内存不足")
	}
	if isNativeMemoryFailure(processorRunOutcome{Attempt: processorAttempt{Stderr: "java.lang.IllegalArgumentException"}}) {
		t.Fatal("普通程序异常不应被归为资源不足")
	}
	root := t.TempDir()
	work := filepath.Join(root, "temp", "processor")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "hs_err_pid124732.log"), []byte("native crash report"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "replay_pid124732.log"), []byte("compiler replay"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "unrelated.txt"), []byte("must not copy"), 0o600); err != nil {
		t.Fatal(err)
	}
	preserved := preserveNativeMemoryReports(ForgeInstallPlan{Root: root, TempDir: work}, 3)
	if len(preserved) != 2 {
		t.Fatalf("应保存 hs_err 与 replay 两个文件: %v", preserved)
	}
	for _, relative := range preserved {
		if !strings.HasPrefix(relative, "logs/processor-native-") {
			t.Fatalf("持久路径异常: %s", relative)
		}
		body, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(relative)))
		if err != nil || len(body) == 0 {
			t.Fatalf("诊断附件未保存: %s err=%v", relative, err)
		}
	}
}
