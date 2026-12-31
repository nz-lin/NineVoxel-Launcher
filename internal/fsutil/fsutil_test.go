package fsutil

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteFileAtomicWritesAndReplaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "data.json")
	if err := WriteFileAtomic(path, []byte("old"), 0o644); err != nil {
		t.Fatalf("首次写入失败：%v", err)
	}
	if err := WriteJSONAtomic(path, map[string]string{"hello": "世界"}, 0o644); err != nil {
		t.Fatalf("覆盖写入失败：%v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取失败：%v", err)
	}
	if len(raw) == 0 || raw[len(raw)-1] != '\n' {
		t.Fatalf("JSON 应以换行结尾，实际 %q", raw)
	}
}

func TestWriteFileAtomicFailureKeepsOldContent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "data.txt")
	if err := WriteFileAtomic(path, []byte("old"), 0o644); err != nil {
		t.Fatalf("预置失败：%v", err)
	}
	err := WriteFileAtomicWithRename(path, []byte("new"), 0o644, func(string, string) error {
		return errors.New("disk full")
	})
	if err == nil {
		t.Fatal("rename 失败时应返回错误")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != "old" {
		t.Fatalf("旧内容被破坏：%q", raw)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("临时文件未清理：%v", entries)
	}
}

func TestRenameWithRetryRecoversAfterTransientFailure(t *testing.T) {
	attempts := 0
	waits := 0
	err := RenameWithRetryUsing(func(string, string) error {
		attempts++
		if attempts < 3 {
			return errors.New("busy")
		}
		return nil
	}, func(d time.Duration) { waits++ }, "a", "b")
	if err != nil || attempts != 3 || waits != 2 {
		t.Fatalf("err=%v attempts=%d waits=%d", err, attempts, waits)
	}
}

func TestRenameWithRetryStopsAfterFiveAttempts(t *testing.T) {
	attempts := 0
	err := RenameWithRetryUsing(func(string, string) error {
		attempts++
		return errors.New("busy")
	}, func(time.Duration) {}, "a", "b")
	if err == nil || attempts != 5 {
		t.Fatalf("err=%v attempts=%d", err, attempts)
	}
}
