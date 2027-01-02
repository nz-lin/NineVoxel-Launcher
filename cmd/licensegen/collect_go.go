package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// goModEditJSON 对应 `go mod edit -json` 输出中本生成器关心的字段。
type goModEditJSON struct {
	Require []struct {
		Path    string `json:"Path"`
		Version string `json:"Version"`
	} `json:"Require"`
}

// goModule 是一个 go.mod Require 模块及其本地缓存目录。
type goModule struct {
	Path    string
	Version string
	Dir     string
}

// collectGoComponents 收集 go.mod 全部 Require 模块的许可文件与组件元数据。
func collectGoComponents(root string) ([]*Component, error) {
	modules, err := listRequiredModules(root)
	if err != nil {
		return nil, err
	}

	linkedDirs, err := linkedPackageDirs(root)
	if err != nil {
		return nil, err
	}

	components := make([]*Component, 0, len(modules))
	for _, module := range modules {
		component, err := collectGoModule(root, module, linkedDirs[module.Path])
		if err != nil {
			return nil, err
		}
		components = append(components, component)
	}
	return components, nil
}

// listRequiredModules 执行 `go mod edit -json` 读取全部 Require（直接+间接），
// 并通过 `go list -m` 解析每个模块的本地目录；目录缺失时先 `go mod download`。
func listRequiredModules(root string) ([]goModule, error) {
	raw, err := runGo(root, "mod", "edit", "-json")
	if err != nil {
		return nil, err
	}
	var modFile goModEditJSON
	if err := json.Unmarshal([]byte(raw), &modFile); err != nil {
		return nil, fmt.Errorf("解析 `go mod edit -json` 输出失败：%w", err)
	}
	if len(modFile.Require) == 0 {
		return nil, fmt.Errorf("go.mod 中没有 Require 模块")
	}

	modules := make([]goModule, 0, len(modFile.Require))
	for _, require := range modFile.Require {
		module := goModule{Path: require.Path, Version: require.Version}
		dir, err := resolveModuleDir(root, module.Path)
		if err != nil {
			return nil, err
		}
		module.Dir = dir
		modules = append(modules, module)
	}

	// 按模块路径排序，使后续处理与输出不依赖 go.mod 中的书写顺序。
	sort.Slice(modules, func(i, j int) bool { return modules[i].Path < modules[j].Path })
	return modules, nil
}

// resolveModuleDir 返回模块在本地模块缓存中的目录；缺失时下载后重试一次。
func resolveModuleDir(root, modulePath string) (string, error) {
	dir, err := queryModuleDir(root, modulePath)
	if err == nil && dir != "" {
		return dir, nil
	}

	if _, downloadErr := runGo(root, "mod", "download", modulePath); downloadErr != nil {
		return "", fmt.Errorf("解析模块 %s 目录失败且 `go mod download` 未成功：%w（首次查询错误：%v）",
			modulePath, downloadErr, err)
	}
	dir, err = queryModuleDir(root, modulePath)
	if err != nil || dir == "" {
		return "", fmt.Errorf("下载模块 %s 后仍无法解析其目录：%w", modulePath, err)
	}
	return dir, nil
}

// queryModuleDir 通过 `go list -m -f {{.Dir}}` 查询模块目录。
func queryModuleDir(root, modulePath string) (string, error) {
	output, err := runGo(root, "list", "-m", "-f", "{{.Dir}}", modulePath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

// linkedPackageDirs 对 GOOS=windows/darwin/linux 分别执行 `go list -deps`，
// 返回每个第三方模块下“实际被链接包”所在目录的并集（绝对路径）。
//
// 只统计根主包 `.` 的依赖，即最终桌面可执行文件实际链接的包；cmd/ 下的开发
// 工具与 templates/testdata 等未被导入的目录不会出现。-e 用于容忍 licenses/
// 尚未生成时根包 embed 模式的临时报错，依赖列表仍会完整输出。
func linkedPackageDirs(root string) (map[string]map[string]struct{}, error) {
	result := make(map[string]map[string]struct{})
	for _, goos := range []string{"windows", "darwin", "linux"} {
		output, err := runGoAllowError(root, []string{"GOOS=" + goos},
			"list", "-e", "-deps",
			"-f", "{{if .Module}}{{.Module.Path}}|{{.Dir}}{{end}}", ".")
		if err != nil {
			return nil, fmt.Errorf("GOOS=%s 下执行 go list -deps 失败：%w", goos, err)
		}
		for _, line := range strings.Split(output, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			modulePath, dir, found := strings.Cut(line, "|")
			if !found || modulePath == "" || dir == "" {
				continue
			}
			if result[modulePath] == nil {
				result[modulePath] = make(map[string]struct{})
			}
			result[modulePath][dir] = struct{}{}
		}
	}
	return result, nil
}

// collectGoModule 收集单个 Go 模块的顶层许可文件与链接包祖先目录中的嵌套许可文件。
func collectGoModule(root string, module goModule, linkedDirs map[string]struct{}) (*Component, error) {
	component := &Component{
		ID:      "go/" + module.Path,
		Group:   "go",
		Name:    module.Path,
		Version: module.Version,
		files:   make(map[string][]byte),
	}
	rootFiles := make(map[string][]byte)

	// 1) 模块顶层全部许可类文件（无条件复制，即使该模块在当前平台未被链接，
	//    例如仅用于其他平台或尚未接入的依赖，也按 go.mod 声明完整收集）。
	entries, err := os.ReadDir(module.Dir)
	if err != nil {
		return nil, fmt.Errorf("读取模块目录 %s 失败：%w", module.Path, err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !isLicenseFileName(entry.Name(), goLicensePrefixes) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(module.Dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("读取许可文件 %s 失败：%w", entry.Name(), err)
		}
		relPath := "licenses/go/" + module.Path + "/" + entry.Name()
		component.files[relPath] = data
		rootFiles[entry.Name()] = data
	}
	if len(rootFiles) == 0 {
		return nil, fmt.Errorf("Go 模块 %s 顶层未找到任何许可文件", module.Path)
	}

	// 2) 实际链接包目录及其到模块根之间祖先目录里的嵌套许可文件。
	for linkedDir := range linkedDirs {
		if err := collectAncestorLicenseFiles(module, linkedDir, component); err != nil {
			return nil, err
		}
	}

	licenseIDs, err := primaryLicenseIDs(rootFiles)
	if err != nil {
		return nil, fmt.Errorf("Go 模块 %s：%w", module.Path, err)
	}
	component.License = joinLicenseIDs(licenseIDs)
	component.LicenseFiles = sortedKeys(component.files)
	return component, nil
}

// collectAncestorLicenseFiles 从 linkedDir 开始向上遍历到模块根（含两端），
// 复制每个目录中的许可类文件，保留其相对模块根的目录结构。
func collectAncestorLicenseFiles(module goModule, linkedDir string, component *Component) error {
	relLinked, err := filepath.Rel(module.Dir, linkedDir)
	if err != nil || relLinked == ".." || strings.HasPrefix(relLinked, ".."+string(filepath.Separator)) {
		// 链接包目录不在模块目录内（理论上不应发生），直接跳过以避免越界复制。
		return nil
	}

	current := linkedDir
	for {
		entries, err := os.ReadDir(current)
		if err == nil {
			relDir, relErr := filepath.Rel(module.Dir, current)
			if relErr == nil {
				for _, entry := range entries {
					if entry.IsDir() || !isLicenseFileName(entry.Name(), goLicensePrefixes) {
						continue
					}
					relPath := filepath.ToSlash(filepath.Join(relDir, entry.Name()))
					target := "licenses/go/" + module.Path + "/" + relPath
					if _, exists := component.files[target]; exists {
						continue
					}
					data, readErr := os.ReadFile(filepath.Join(current, entry.Name()))
					if readErr != nil {
						return fmt.Errorf("读取嵌套许可文件 %s 失败：%w", relPath, readErr)
					}
					component.files[target] = data
				}
			}
		}

		if current == module.Dir {
			break
		}
		parent := filepath.Dir(current)
		if parent == current {
			break
		}
		current = parent
	}
	return nil
}

// sortedKeys 返回 map 键的字典序切片。
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
