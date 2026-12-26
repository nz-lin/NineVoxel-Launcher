package platform

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDataRootLockIsExclusiveAndReleased 验证同一数据根只能被一个持有者锁定，
// 释放后可以重新获取；锁文件使用约定的文件名。
func TestDataRootLockIsExclusiveAndReleased(t *testing.T) {
	root := t.TempDir()
	first, err := AcquireDataRootLock(root)
	if err != nil {
		t.Fatalf("首次获取锁失败: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(root, DataRootLockFile)); statErr != nil {
		t.Fatalf("锁文件未创建: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, ".ninevoxel-launcher.lock")); statErr != nil {
		t.Fatalf("锁文件名不符合约定: %v", statErr)
	}
	// 第二个持有者（独立打开句柄，模拟第二个进程）必须失败并得到明确文案。
	if _, secondErr := AcquireDataRootLock(root); !errors.Is(secondErr, ErrDataRootLocked) {
		t.Fatalf("第二个锁持有者应被拒绝，实际 %v", secondErr)
	}
	// 释放后可以再次获取（模拟异常退出后操作系统自动释放）。
	if err := first.Release(); err != nil {
		t.Fatalf("释放锁失败: %v", err)
	}
	if err := first.Release(); err != nil {
		t.Fatalf("重复释放应安全: %v", err)
	}
	third, err := AcquireDataRootLock(root)
	if err != nil {
		t.Fatalf("释放后重新获取失败: %v", err)
	}
	defer third.Release()
	// 不同数据根互不影响。
	other, err := AcquireDataRootLock(t.TempDir())
	if err != nil {
		t.Fatalf("不同数据根不应互相阻塞: %v", err)
	}
	defer other.Release()
}

// TestDataRootLockHelperProcess 不是普通测试：作为真实子进程被下面的跨进程测试启动，
// 获取数据根锁后保持持有，直到父进程关闭 stdin。
func TestDataRootLockHelperProcess(t *testing.T) {
	if os.Getenv("NV_DATAROOT_LOCK_HELPER") != "1" {
		t.Skip("仅作为锁测试子进程运行")
	}
	root := os.Getenv("NV_DATAROOT_LOCK_ROOT")
	lock, err := AcquireDataRootLock(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "helper acquire failed: %v\n", err)
		os.Exit(2)
	}
	fmt.Println("LOCKED")
	// 阻塞等待父进程关闭 stdin，期间持续持有锁句柄。
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	_ = lock.Release()
	os.Exit(0)
}

// TestDataRootLockExcludesRealSubprocess 使用独立 OS 进程验证真实跨进程互斥，
// 而不是只依赖同进程的两个文件句柄。
func TestDataRootLockExcludesRealSubprocess(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestDataRootLockHelperProcess$", "-test.v=false")
	cmd.Env = append(os.Environ(),
		"NV_DATAROOT_LOCK_HELPER=1",
		"NV_DATAROOT_LOCK_ROOT="+root,
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("创建子进程 stdin 失败: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("创建子进程 stdout 失败: %v", err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("启动锁子进程失败: %v", err)
	}
	locked := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if scanner.Text() == "LOCKED" {
				locked <- true
				return
			}
		}
		locked <- false
	}()
	select {
	case ok := <-locked:
		if !ok {
			_ = cmd.Wait()
			t.Fatalf("子进程未报告已持有锁: stderr=%s", stderr.String())
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("等待锁子进程超时: stderr=%s", stderr.String())
	}
	if lock, err := AcquireDataRootLock(root); !errors.Is(err, ErrDataRootLocked) {
		if lock != nil {
			_ = lock.Release()
		}
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("真实子进程持锁时本进程应被拒绝，实际 %v", err)
	}
	// 关闭 stdin 让子进程正常释放并退出；之后本进程应能获得锁。
	_ = stdin.Close()
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case waitErr := <-waitDone:
		if waitErr != nil {
			t.Fatalf("锁子进程退出异常: %v stderr=%s", waitErr, stderr.String())
		}
	case <-time.After(8 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("等待锁子进程退出超时")
	}
	lock, err := AcquireDataRootLock(root)
	if err != nil {
		t.Fatalf("子进程退出后应能获取锁: %v", err)
	}
	defer lock.Release()
}
