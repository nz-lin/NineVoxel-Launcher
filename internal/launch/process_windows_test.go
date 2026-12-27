//go:build windows

package launch

import (
	"os/exec"
	"syscall"
	"testing"
)

func TestGameProcessWindowsDoesNotCreateAConsoleOrHideTheGame(t *testing.T) {
	cmd := &exec.Cmd{SysProcAttr: &syscall.SysProcAttr{CreationFlags: 0x400}}
	configureGameProcess(cmd)
	const createNoWindow = 0x08000000
	if got := cmd.SysProcAttr.CreationFlags; got != 0x400|createNoWindow {
		t.Fatalf("进程标志 = %#x；应加入 CREATE_NO_WINDOW 并保留已有标志", got)
	}
	if cmd.SysProcAttr.HideWindow {
		t.Fatal("禁止隐藏 Minecraft 图形窗口")
	}
}
