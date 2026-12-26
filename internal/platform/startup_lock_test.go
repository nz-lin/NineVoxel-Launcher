package platform

import (
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// TestAcquireStartupDataRootLockLocksResolvedFinalRoot 验证顺序为
// 迁移闸门 → 迁移 → 解析最终路径 → 获取最终 DataRoot 锁，不在旧目录留下锁文件。
func TestAcquireStartupDataRootLockLocksResolvedFinalRoot(t *testing.T) {
	base := t.TempDir()
	oldRoot := filepath.Join(base, "old", "data")
	newRoot := filepath.Join(base, "new", "data")
	gate := filepath.Join(base, "locks", "migration-gate.lock")
	current := oldRoot
	lock, err := acquireStartupDataRootLock(func() error {
		if err := os.MkdirAll(newRoot, 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(newRoot, "migrated.db"), []byte("data"), 0o644); err != nil {
			return err
		}
		current = newRoot
		return nil
	}, func() (string, error) { return current, nil }, gate)
	if err != nil {
		t.Fatalf("启动锁获取失败: %v", err)
	}
	defer lock.Release()
	if got, want := lock.Path(), filepath.Join(newRoot, DataRootLockFile); got != want {
		t.Fatalf("最终锁路径 = %q，期望 %q", got, want)
	}
	if _, statErr := os.Stat(oldRoot); !os.IsNotExist(statErr) {
		t.Fatalf("迁移前旧路径不应被创建或加锁: %v", statErr)
	}
	if other, err := AcquireDataRootLock(newRoot); !errors.Is(err, ErrDataRootLocked) {
		if other != nil {
			_ = other.Release()
		}
		t.Fatalf("最终数据根应被启动锁持有，实际 %v", err)
	}
	_ = lock.Release()
	reacquired, err := AcquireDataRootLock(newRoot)
	if err != nil {
		t.Fatalf("释放启动锁后应能获取最终数据根锁: %v", err)
	}
	_ = reacquired.Release()
}

// TestAcquireStartupDataRootLockRejectsSecondBeforeMigrationWhenRootInUse
// 模拟第二个进程在第一进程运行期间启动：数据根已非空且其锁被持有，第二进程
// 必须在执行迁移前被拒绝，不并发迁移也不复制旧日志。
func TestAcquireStartupDataRootLockRejectsSecondBeforeMigrationWhenRootInUse(t *testing.T) {
	base := t.TempDir()
	dataRoot := filepath.Join(base, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataRoot, "existing.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	gate := filepath.Join(base, "locks", "gate.lock")
	first, err := acquireStartupDataRootLock(func() error { return nil }, func() (string, error) { return dataRoot, nil }, gate)
	if err != nil {
		t.Fatalf("第一进程取锁失败: %v", err)
	}
	defer first.Release()
	var secondMigrations atomic.Int32
	second, err := acquireStartupDataRootLock(func() error {
		secondMigrations.Add(1)
		return nil
	}, func() (string, error) { return dataRoot, nil }, gate)
	if second != nil {
		_ = second.Release()
	}
	if !errors.Is(err, ErrDataRootLocked) {
		t.Fatalf("第二进程应得到 ErrDataRootLocked，实际 %v", err)
	}
	if secondMigrations.Load() != 0 {
		t.Fatalf("数据根已被占用时第二进程不得执行迁移，实际执行 %d 次", secondMigrations.Load())
	}
}

// TestAcquireStartupDataRootLockGateBlocksConcurrentMigration 验证第一进程正在
// 迁移（尚未取得最终数据根锁、最终目录还不存在）时，第二进程连迁移闸门都拿不到。
func TestAcquireStartupDataRootLockGateBlocksConcurrentMigration(t *testing.T) {
	base := t.TempDir()
	dataRoot := filepath.Join(base, "new", "data")
	gate := filepath.Join(base, "locks", "gate.lock")
	entered := make(chan struct{})
	release := make(chan struct{})
	type result struct {
		lock *DataRootLock
		err  error
	}
	firstResult := make(chan result, 1)
	go func() {
		lock, err := acquireStartupDataRootLock(func() error {
			close(entered)
			<-release
			if mkErr := os.MkdirAll(dataRoot, 0o755); mkErr != nil {
				return mkErr
			}
			return os.WriteFile(filepath.Join(dataRoot, "migrated.db"), []byte("x"), 0o644)
		}, func() (string, error) { return dataRoot, nil }, gate)
		firstResult <- result{lock: lock, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("第一进程未进入迁移")
	}
	var secondMigrations atomic.Int32
	second, err := acquireStartupDataRootLock(func() error {
		secondMigrations.Add(1)
		return nil
	}, func() (string, error) { return dataRoot, nil }, gate)
	if second != nil {
		_ = second.Release()
	}
	if !errors.Is(err, ErrDataRootLocked) {
		close(release)
		<-firstResult
		t.Fatalf("迁移进行中第二进程应被闸门拒绝，实际 %v", err)
	}
	if secondMigrations.Load() != 0 {
		close(release)
		<-firstResult
		t.Fatalf("第二进程不应并发执行迁移，实际 %d 次", secondMigrations.Load())
	}
	close(release)
	res := <-firstResult
	if res.err != nil || res.lock == nil {
		t.Fatalf("第一进程迁移并取锁失败: %v", res.err)
	}
	defer res.lock.Release()
	if got, want := res.lock.Path(), filepath.Join(dataRoot, DataRootLockFile); got != want {
		t.Fatalf("第一进程最终锁路径 = %q，期望 %q", got, want)
	}
}
