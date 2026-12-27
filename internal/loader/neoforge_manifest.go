package loader

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
)

const neoForgeDistsAttribute = "Minecraft-Dists"

// EnsureNeoForgePatchedManifest 给 NeoForge 生成的补丁客户端补上发行版标记。
//
// NeoForge 26.4 beta 的 installertools 4.0.17 在仅传入 client jar 时没有写入
// `Minecraft-Dists` 主属性，而 FML 13.0.5 的 NeoForgeDevDistCleaner 无条件读取它，
// 导致生产启动误报“开发环境 Minecraft jar 缺少 Minecraft-Dists”。这里只在属性
// 确实缺失时原子重写清单，已有属性或非该发行版 jar 保持原样。返回是否做了修改。
func EnsureNeoForgePatchedManifest(root, loaderVersion string) (bool, error) {
	version := strings.TrimSpace(loaderVersion)
	if version == "" {
		return false, errors.New("NeoForge 版本为空")
	}
	relative, pathErr := artifact.LibraryRelPath(
		"net/neoforged/minecraft-client-patched/" + version + "/minecraft-client-patched-" + version + ".jar",
	)
	if pathErr != nil {
		return false, errors.New("NeoForge 补丁客户端路径无效")
	}
	absolute, resolveErr := artifact.ResolveInsideRoot(root, relative)
	if resolveErr != nil {
		return false, errors.New("NeoForge 补丁客户端路径无效")
	}
	// 只有新布局（processor 产出 minecraft-client-patched）才使用该修复。
	// 1.20.1–1.21.8 等旧 NeoForge 安装器产出的是 neoforge-<版本>-client.jar，
	// 不存在此路径是正常的旧布局，不能当成文件损坏让安装失败。
	if _, statErr := os.Stat(absolute); os.IsNotExist(statErr) {
		return false, nil
	} else if statErr != nil {
		return false, errors.New("无法访问 NeoForge 补丁客户端")
	}
	return ensureZipMainManifestAttribute(absolute, neoForgeDistsAttribute, "client")
}

// ensureZipMainManifestAttribute 在 jar 的 META-INF/MANIFEST.MF 主段补一行属性。
func ensureZipMainManifestAttribute(jarPath, name, value string) (bool, error) {
	reader, openErr := zip.OpenReader(jarPath)
	if openErr != nil {
		return false, errors.New("无法打开 NeoForge 补丁客户端")
	}
	manifestName := ""
	for _, entry := range reader.File {
		if strings.EqualFold(entry.Name, "META-INF/MANIFEST.MF") {
			manifestName = entry.Name
			break
		}
	}
	if manifestName == "" {
		reader.Close()
		return false, errors.New("NeoForge 补丁客户端缺少 MANIFEST.MF")
	}
	var originalManifest []byte
	for _, entry := range reader.File {
		if entry.Name != manifestName {
			continue
		}
		stream, readErr := entry.Open()
		if readErr != nil {
			reader.Close()
			return false, errors.New("无法读取 NeoForge 补丁客户端清单")
		}
		originalManifest, readErr = io.ReadAll(io.LimitReader(stream, 16<<20))
		_ = stream.Close()
		if readErr != nil || len(originalManifest) == 0 {
			reader.Close()
			return false, errors.New("无法读取 NeoForge 补丁客户端清单")
		}
		break
	}
	if manifestMainHasAttribute(originalManifest, name) {
		_ = reader.Close()
		return false, nil
	}
	updatedManifest, updateErr := addManifestMainAttribute(originalManifest, name, value)
	if updateErr != nil {
		_ = reader.Close()
		return false, updateErr
	}

	dir := filepath.Dir(jarPath)
	temp, createErr := os.CreateTemp(dir, ".neoforge-manifest-*.jar")
	if createErr != nil {
		_ = reader.Close()
		return false, errors.New("无法创建 NeoForge 补丁客户端临时文件")
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	writer := zip.NewWriter(temp)
	for _, entry := range reader.File {
		header := entry.FileHeader
		target, createEntryErr := writer.CreateHeader(&header)
		if createEntryErr != nil {
			cleanup()
			_ = reader.Close()
			return false, errors.New("无法重写 NeoForge 补丁客户端")
		}
		if entry.Name == manifestName {
			if _, writeErr := target.Write(updatedManifest); writeErr != nil {
				cleanup()
				_ = reader.Close()
				return false, errors.New("无法写入 NeoForge 补丁客户端清单")
			}
			continue
		}
		stream, entryErr := entry.Open()
		if entryErr != nil {
			cleanup()
			_ = reader.Close()
			return false, errors.New("无法复制 NeoForge 补丁客户端内容")
		}
		_, copyErr := io.Copy(target, stream)
		_ = stream.Close()
		if copyErr != nil {
			cleanup()
			_ = reader.Close()
			return false, errors.New("无法复制 NeoForge 补丁客户端内容")
		}
	}
	if closeErr := writer.Close(); closeErr != nil {
		cleanup()
		_ = reader.Close()
		return false, errors.New("无法完成 NeoForge 补丁客户端重写")
	}
	_ = reader.Close()
	if syncErr := temp.Sync(); syncErr != nil {
		cleanup()
		return false, errors.New("无法同步 NeoForge 补丁客户端")
	}
	if closeErr := temp.Close(); closeErr != nil {
		_ = os.Remove(tempPath)
		return false, errors.New("无法关闭 NeoForge 补丁客户端临时文件")
	}
	if renameErr := os.Rename(tempPath, jarPath); renameErr != nil {
		_ = os.Remove(tempPath)
		return false, errors.New("无法提交 NeoForge 补丁客户端清单")
	}
	return true, nil
}

func manifestMainHasAttribute(manifest []byte, name string) bool {
	main := manifestMainSection(manifest)
	if len(main) == 0 {
		return false
	}
	prefix := []byte(strings.ToLower(name) + ":")
	for _, line := range bytes.Split(main, []byte("\n")) {
		normalized := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(string(line), "\r")))
		if strings.HasPrefix(normalized, string(prefix)) {
			return true
		}
	}
	return false
}

func manifestMainSection(manifest []byte) []byte {
	if index := bytes.Index(manifest, []byte("\r\n\r\n")); index >= 0 {
		return manifest[:index]
	}
	if index := bytes.Index(manifest, []byte("\n\n")); index >= 0 {
		return manifest[:index]
	}
	return nil
}

func addManifestMainAttribute(manifest []byte, name, value string) ([]byte, error) {
	separator := []byte("\r\n\r\n")
	newline := "\r\n"
	index := bytes.Index(manifest, separator)
	if index < 0 {
		separator = []byte("\n\n")
		newline = "\n"
		index = bytes.Index(manifest, separator)
	}
	if index < 0 {
		return nil, errors.New("NeoForge 补丁客户端清单格式无效")
	}
	var result bytes.Buffer
	result.Grow(len(manifest) + len(name) + len(value) + 8)
	result.Write(manifest[:index])
	result.WriteString(newline)
	result.WriteString(name)
	result.WriteString(": ")
	result.WriteString(value)
	result.Write(manifest[index:])
	return result.Bytes(), nil
}
