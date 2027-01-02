package main

import (
	"archive/zip"
	"fmt"
	"io"
	"path/filepath"
)

// javaAgentJar 是覆盖层 Java Agent 的构建产物，随仓库提交。
const javaAgentJar = "internal/launch/overlayagent/ninevoxel-overlay-agent.jar"

const (
	// javaASMLicenseEntry 是 Jar 内 ASM 许可文本的固定条目路径。
	javaASMLicenseEntry = "META-INF/LICENSE-ASM.txt"
	// javaFontLicenseEntry 是 Jar 内字体图集源字体（Noto Sans SC）许可文本的固定条目路径。
	javaFontLicenseEntry = "META-INF/LICENSE-NotoSansSC.txt"
)

// collectJavaComponents 从覆盖层 Agent Jar 中提取 ASM 与字体许可文本。
//
// ASM 9.9.1 以重定位字节码形式内嵌于 Jar，Noto Sans SC 2.004 用于构建期
// 渲染字体图集；组件元数据由 Jar 构建脚本固定，许可标识仍依据提取出的正文
// 识别，识别结果必须分别为 BSD-3-Clause 与 OFL-1.1。
func collectJavaComponents(root string) ([]*Component, error) {
	jarPath := filepath.Join(root, filepath.FromSlash(javaAgentJar))
	reader, err := zip.OpenReader(jarPath)
	if err != nil {
		return nil, fmt.Errorf("打开覆盖层 Agent Jar 失败：%w", err)
	}
	defer reader.Close()

	entries := make(map[string][]byte)
	for _, file := range reader.File {
		if file.Name != javaASMLicenseEntry && file.Name != javaFontLicenseEntry {
			continue
		}
		entryReader, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("打开 Jar 条目 %s 失败：%w", file.Name, err)
		}
		data, readErr := io.ReadAll(entryReader)
		entryReader.Close()
		if readErr != nil {
			return nil, fmt.Errorf("读取 Jar 条目 %s 失败：%w", file.Name, readErr)
		}
		entries[file.Name] = data
	}

	asmLicenseData, ok := entries[javaASMLicenseEntry]
	if !ok {
		return nil, fmt.Errorf("Jar %s 中缺少条目 %s", javaAgentJar, javaASMLicenseEntry)
	}
	asmLicense, err := requireSingleLicense("Java ASM", asmLicenseData, "BSD-3-Clause")
	if err != nil {
		return nil, err
	}

	fontLicenseData, ok := entries[javaFontLicenseEntry]
	if !ok {
		return nil, fmt.Errorf("Jar %s 中缺少条目 %s", javaAgentJar, javaFontLicenseEntry)
	}
	fontLicense, err := requireSingleLicense("Java 字体 Noto Sans SC", fontLicenseData, "OFL-1.1")
	if err != nil {
		return nil, err
	}

	asmPath := "licenses/java/asm/LICENSE-ASM.txt"
	fontPath := "licenses/java/noto-sans-sc/OFL.txt"
	components := []*Component{
		{
			ID:           "java/asm",
			Group:        "java",
			Name:         "ASM",
			Version:      "9.9.1",
			License:      asmLicense,
			LicenseFiles: []string{asmPath},
			files: map[string][]byte{
				asmPath: asmLicenseData,
			},
		},
		{
			ID:           "java/noto-sans-sc",
			Group:        "java",
			Name:         "Noto Sans SC",
			Version:      "2.004",
			License:      fontLicense,
			LicenseFiles: []string{fontPath},
			files: map[string][]byte{
				fontPath: fontLicenseData,
			},
		},
	}
	return components, nil
}

// requireSingleLicense 识别许可正文并校验其 SPDX 标识与预期一致。
func requireSingleLicense(label string, licenseData []byte, expected string) (string, error) {
	ids := detectLicenseIDs(string(licenseData))
	if len(ids) == 0 {
		return "", fmt.Errorf("%s 许可正文未能识别出 SPDX 标识", label)
	}
	license := joinLicenseIDs(ids)
	if license != expected {
		return "", fmt.Errorf("%s 许可识别结果为 %q，预期 %s，请检查 Jar 内文本", label, license, expected)
	}
	return license, nil
}
