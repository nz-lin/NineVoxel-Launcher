//go:build !windows

package launch

import "os/exec"

func configureGameProcess(command *exec.Cmd) {}
