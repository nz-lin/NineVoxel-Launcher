package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// runCommand 在 root 工作目录执行外部命令，返回标准输出。
//
// 命令失败时把 stderr 一并包装进错误信息，便于在无网络/模块缺失环境定位。
func runCommand(root string, extraEnv []string, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), extraEnv...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("%s %s 失败：%w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// runGo 执行 go 子命令。
func runGo(root string, args ...string) (string, error) {
	return runCommand(root, nil, "go", args...)
}

// runGoAllowError 执行 go 子命令但允许非零退出。
//
// 用于 `go list -e`：根包因 licenses/ 尚未生成而存在 embed 错误时，-e 仍会
// 输出依赖包列表；只要拿到了标准输出就视为可用，stderr 仅在无输出时作为错误。
func runGoAllowError(root string, extraEnv []string, args ...string) (string, error) {
	stdout, err := runCommand(root, extraEnv, "go", args...)
	if err != nil && strings.TrimSpace(stdout) != "" {
		return stdout, nil
	}
	return stdout, err
}
