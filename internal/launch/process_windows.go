//go:build windows

package launch

import (
	"os/exec"
	"syscall"
)

// configureGameProcess 只关闭 Java 的控制台分配，游戏创建的图形窗口正常显示。
func configureGameProcess(command *exec.Cmd) {
	if command.SysProcAttr == nil {
		command.SysProcAttr = &syscall.SysProcAttr{}
	}
	command.SysProcAttr.CreationFlags |= 0x08000000 // CREATE_NO_WINDOW
}
