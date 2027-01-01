package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
)

// noticesFileName 是仓库根目录下由生成器维护的声明文档名。
const noticesFileName = "THIRD_PARTY_NOTICES.md"

// verifyArtifacts 比对磁盘上的 licenses/ 与 THIRD_PARTY_NOTICES.md 是否与
// 重新生成的产物完全一致，返回人类可读的差异列表；空切片表示通过。
//
// 校验覆盖三类漂移：缺失文件、内容不一致、licenses/ 下存在生成器不再产出的
// 多余文件（例如已删除模块的残留许可）。本函数只读磁盘，不写任何文件。
//
// 内容比较前统一把 CRLF/CR 归一化为 LF：仓库未对 licenses/ 与 Markdown 配置
// eol=lf，Windows 上 core.autocrlf=true 的检出会把入库的 LF 转成 CRLF，
// 逐字节比较会在干净检出上误报；行尾差异不代表许可文本发生变化。
func verifyArtifacts(root string, artifacts *Artifacts) ([]string, error) {
	expected := make(map[string][]byte, len(artifacts.Files)+1)
	for relPath, data := range artifacts.Files {
		expected[relPath] = data
	}
	expected[noticesFileName] = artifacts.Notices

	actual := make(map[string][]byte)
	licensesDir := filepath.Join(root, "licenses")
	if err := filepath.WalkDir(licensesDir, func(absPath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			// licenses/ 目录不存在时 WalkDir 会在根目录返回错误，交给外层处理。
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		relPath, err := filepath.Rel(root, absPath)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		actual[filepath.ToSlash(relPath)] = data
		return nil
	}); err != nil {
		if os.IsNotExist(err) {
			// licenses/ 整体缺失：全部 licenses 产物都会在下面报缺失。
			actual = map[string][]byte{}
		} else {
			return nil, fmt.Errorf("遍历 licenses/ 失败：%w", err)
		}
	}

	// 根目录声明文档单独读取（不在 licenses/ 遍历范围内）。
	if data, err := os.ReadFile(filepath.Join(root, noticesFileName)); err == nil {
		actual[noticesFileName] = data
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("读取 %s 失败：%w", noticesFileName, err)
	}

	diffs := make([]string, 0)
	for relPath, expectedData := range expected {
		actualData, ok := actual[relPath]
		if !ok {
			diffs = append(diffs, "缺少产物："+relPath)
			continue
		}
		// 复用文档渲染侧的行尾归一化，兼容 core.autocrlf=true 的 Windows 检出。
		if normalizeLineEndings(string(actualData)) != normalizeLineEndings(string(expectedData)) {
			diffs = append(diffs, "内容不一致："+relPath+"（请重新运行 go run ./cmd/licensegen）")
		}
	}
	for relPath := range actual {
		if _, ok := expected[relPath]; !ok {
			diffs = append(diffs, "存在多余文件（生成器不再产出）："+relPath)
		}
	}

	sort.Strings(diffs)
	return diffs, nil
}
