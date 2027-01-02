package main

import (
	"archive/zip"
	"fmt"
	"io"
	"path/filepath"
)

// javaAgentJar 是覆盖层 Java Agent 的构建产物，随仓库提交。
const javaAgentJar = "internal/launch/overlayagent/ninevoxel-overlay-agent.jar"

// javaLicenseEntry 是 Jar 内 ASM 许可文本的固定条目路径。
const javaLicenseEntry = "META-INF/LICENSE-ASM.txt"

// collectJavaComponents 从覆盖层 Agent Jar 中提取 ASM 许可文本。
//
// ASM 9.9.1 以重定位字节码形式内嵌于 Jar，组件元数据由 Jar 构建脚本固定，
// 许可标识仍依据提取出的正文识别，识别结果必须为 BSD-3-Clause。
func collectJavaComponents(root string) ([]*Component, error) {
	jarPath := filepath.Join(root, filepath.FromSlash(javaAgentJar))
	reader, err := zip.OpenReader(jarPath)
	if err != nil {
		return nil, fmt.Errorf("打开覆盖层 Agent Jar 失败：%w", err)
	}
	defer reader.Close()

	var licenseData []byte
	for _, file := range reader.File {
		if file.Name != javaLicenseEntry {
			continue
		}
		entryReader, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("打开 Jar 条目 %s 失败：%w", javaLicenseEntry, err)
		}
		licenseData, err = io.ReadAll(entryReader)
		entryReader.Close()
		if err != nil {
			return nil, fmt.Errorf("读取 Jar 条目 %s 失败：%w", javaLicenseEntry, err)
		}
		break
	}
	if licenseData == nil {
		return nil, fmt.Errorf("Jar %s 中缺少条目 %s", javaAgentJar, javaLicenseEntry)
	}

	ids := detectLicenseIDs(string(licenseData))
	if len(ids) == 0 {
		return nil, fmt.Errorf("Java ASM 许可正文未能识别出 SPDX 标识")
	}
	license := joinLicenseIDs(ids)
	if license != "BSD-3-Clause" {
		return nil, fmt.Errorf("Java ASM 许可识别结果为 %q，预期 BSD-3-Clause，请检查 Jar 内文本", license)
	}

	relPath := "licenses/java/asm/LICENSE-ASM.txt"
	component := &Component{
		ID:           "java/asm",
		Group:        "java",
		Name:         "ASM",
		Version:      "9.9.1",
		License:      license,
		LicenseFiles: []string{relPath},
		files: map[string][]byte{
			relPath: licenseData,
		},
	}
	return []*Component{component}, nil
}
