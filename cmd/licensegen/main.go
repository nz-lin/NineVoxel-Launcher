// Package main 的入口：解析参数、定位仓库根目录并编排生成/校验流程。
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// errNoLicenseDetected 表示组件所有候选许可文件都未能识别出 SPDX 标识。
var errNoLicenseDetected = errors.New("未能从许可文件正文识别出 SPDX 许可标识")

// run 执行一次生成或校验。
//
// check 为 true 时只做内存生成并与磁盘产物比对，不创建、不修改任何文件；
// 为 false 时重建 licenses/ 目录并覆写 THIRD_PARTY_NOTICES.md。
func run(root string, check bool, output io.Writer) error {
	artifacts, err := generate(root)
	if err != nil {
		return err
	}

	if check {
		diffs, err := verifyArtifacts(root, artifacts)
		if err != nil {
			return err
		}
		if len(diffs) > 0 {
			for _, diff := range diffs {
				fmt.Fprintln(os.Stderr, "  - "+diff)
			}
			return fmt.Errorf("许可产物与重新生成结果不一致，共 %d 处差异；请运行 `go run ./cmd/licensegen` 后提交", len(diffs))
		}
		fmt.Fprintln(output, "licensegen: licenses/ 与 THIRD_PARTY_NOTICES.md 均为最新")
		return nil
	}

	if err := writeArtifacts(root, artifacts); err != nil {
		return err
	}
	licenseFileCount := 0
	for relPath := range artifacts.Files {
		if strings.HasPrefix(relPath, "licenses/") && relPath != "licenses/manifest.json" {
			licenseFileCount++
		}
	}
	fmt.Fprintf(output, "licensegen: 已生成 %d 个组件、%d 个许可文本文件与 licenses/manifest.json\n",
		len(artifacts.Components), licenseFileCount)
	fmt.Fprintln(output, "licensegen: 已重写 THIRD_PARTY_NOTICES.md")
	return nil
}

// generate 依次收集 Go、前端与 Java 侧组件，渲染 manifest 与声明文档。
func generate(root string) (*Artifacts, error) {
	goComponents, err := collectGoComponents(root)
	if err != nil {
		return nil, fmt.Errorf("收集 Go 模块许可失败：%w", err)
	}

	// @wailsio/runtime 包内没有 LICENSE，需要回退使用 Wails v3 Go 模块的 LICENSE。
	wailsLicense, err := findGoLicenseData(goComponents, "github.com/wailsapp/wails/v3", "LICENSE")
	if err != nil {
		return nil, err
	}

	frontendComponents, err := collectFrontendComponents(root, wailsLicense)
	if err != nil {
		return nil, fmt.Errorf("收集前端运行时许可失败：%w", err)
	}

	javaComponents, err := collectJavaComponents(root)
	if err != nil {
		return nil, fmt.Errorf("收集 Java Agent 许可失败：%w", err)
	}

	components := make([]*Component, 0, len(goComponents)+len(frontendComponents)+len(javaComponents))
	components = append(components, goComponents...)
	components = append(components, frontendComponents...)
	components = append(components, javaComponents...)
	if err := validateComponents(components); err != nil {
		return nil, err
	}
	sortComponents(components)

	files := make(map[string][]byte)
	for _, component := range components {
		for relPath, data := range component.files {
			files[relPath] = data
		}
	}

	manifestBytes, err := renderManifest(components)
	if err != nil {
		return nil, err
	}
	files["licenses/manifest.json"] = manifestBytes

	noticesBytes, err := renderNotices(components, files)
	if err != nil {
		return nil, err
	}

	return &Artifacts{
		Components: components,
		Files:      files,
		Notices:    noticesBytes,
	}, nil
}

// findGoLicenseData 从已收集的 Go 组件中取出指定模块根目录下的许可文件字节。
func findGoLicenseData(components []*Component, modulePath, baseName string) ([]byte, error) {
	prefix := "licenses/go/" + modulePath + "/"
	for _, component := range components {
		if component.Group != "go" || component.Name != modulePath {
			continue
		}
		relPath := prefix + baseName
		if data, ok := component.files[relPath]; ok {
			return data, nil
		}
	}
	return nil, fmt.Errorf("未找到 Go 模块 %s 的 %s 许可文件", modulePath, baseName)
}

// writeArtifacts 以“先清空 licenses/ 再整体写入”的方式落盘，
// 保证已删除模块的过期许可文件不会残留。
func writeArtifacts(root string, artifacts *Artifacts) error {
	licensesDir := filepath.Join(root, "licenses")
	if err := os.RemoveAll(licensesDir); err != nil {
		return fmt.Errorf("清理 licenses/ 目录失败：%w", err)
	}

	// 按路径排序写入，使文件系统操作顺序稳定，便于排查问题。
	relPaths := make([]string, 0, len(artifacts.Files))
	for relPath := range artifacts.Files {
		relPaths = append(relPaths, relPath)
	}
	sort.Strings(relPaths)
	for _, relPath := range relPaths {
		absPath := filepath.Join(root, filepath.FromSlash(relPath))
		if err := os.MkdirAll(filepath.Dir(absPath), 0o755); err != nil {
			return fmt.Errorf("创建目录失败 %s：%w", relPath, err)
		}
		if err := os.WriteFile(absPath, artifacts.Files[relPath], 0o644); err != nil {
			return fmt.Errorf("写入文件失败 %s：%w", relPath, err)
		}
	}

	noticesPath := filepath.Join(root, "THIRD_PARTY_NOTICES.md")
	if err := os.WriteFile(noticesPath, artifacts.Notices, 0o644); err != nil {
		return fmt.Errorf("写入 THIRD_PARTY_NOTICES.md 失败：%w", err)
	}
	return nil
}

// findRepoRoot 定位仓库根目录（包含模块 go.mod 且模块名为 NineVoxel 启动器）。
//
// 优先使用当前工作目录向上查找，以兼容 `go run ./cmd/licensegen` 从仓库根执行；
// 找不到时回退到源码文件位置（runtime.Caller 指向 cmd/licensegen/main.go）。
func findRepoRoot() (string, error) {
	if wd, err := os.Getwd(); err == nil {
		if root, ok := locateRepoRoot(wd); ok {
			return root, nil
		}
	}
	if _, file, _, ok := runtime.Caller(0); ok {
		candidate := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if root, ok := locateRepoRoot(candidate); ok {
			return root, nil
		}
	}
	return "", errors.New("未能定位包含 go.mod 的 NineVoxel Launcher 仓库根目录")
}

// locateRepoRoot 从 start 开始逐级向上寻找仓库根。
func locateRepoRoot(start string) (string, bool) {
	dir := start
	for {
		goModPath := filepath.Join(dir, "go.mod")
		if data, err := os.ReadFile(goModPath); err == nil &&
			strings.Contains(string(data), "module example.com/ninevoxel/launcher") {
			return dir, true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

func main() {
	checkOnly := flag.Bool("check", false, "只校验 licenses/ 与 THIRD_PARTY_NOTICES.md 是否与重新生成结果一致，不写文件")
	flag.Parse()

	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "licensegen:", err)
		os.Exit(1)
	}
	if err := run(root, *checkOnly, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "licensegen:", err)
		os.Exit(1)
	}
}
