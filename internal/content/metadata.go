package content

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxModMetadataBytes  = 512 << 10
	maxPackMetadataBytes = 256 << 10
	maxDescriptionRunes  = 360
)

// parseModMetadata 读取模组 JAR 内的 Fabric/Quilt JSON 或 Forge/NeoForge TOML。
//
// 解析失败不视为致命错误：手动放入的 JAR 仍应显示在列表中并允许启停/删除，
// 此时用文件名作为展示名。
func parseModMetadata(path string) modMetadata {
	fallbackName := strings.TrimSuffix(filepath.Base(path), ".disabled")
	fallback := modMetadata{Name: strings.TrimSuffix(fallbackName, ".jar")}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return fallback
	}
	defer reader.Close()

	var fabricRaw, quiltRaw, tomlRaw, manifestRaw []byte
	for _, entry := range reader.File {
		name := strings.ToLower(entry.Name)
		switch name {
		case "fabric.mod.json":
			if fabricRaw == nil {
				fabricRaw, _ = readZipEntry(entry, maxModMetadataBytes)
			}
		case "quilt.mod.json":
			if quiltRaw == nil {
				quiltRaw, _ = readZipEntry(entry, maxModMetadataBytes)
			}
		case "meta-inf/mods.toml", "meta-inf/neoforge.mods.toml":
			if tomlRaw == nil {
				tomlRaw, _ = readZipEntry(entry, maxModMetadataBytes)
			}
		case "meta-inf/manifest.mf":
			if manifestRaw == nil {
				manifestRaw, _ = readZipEntry(entry, maxModMetadataBytes)
			}
		}
	}

	meta := modMetadata{}
	if len(fabricRaw) > 0 {
		meta = parseFabricMetadata(fabricRaw)
	}
	if meta.ID == "" && len(quiltRaw) > 0 {
		meta = mergeModMetadata(meta, parseQuiltMetadata(quiltRaw))
	}
	if meta.ID == "" && len(tomlRaw) > 0 {
		meta = mergeModMetadata(meta, parseForgeToml(tomlRaw))
	}
	if meta.Name == "" && len(manifestRaw) > 0 {
		meta = mergeModMetadata(meta, parseManifestMetadata(manifestRaw))
	}
	if meta.Name == "" {
		meta.Name = fallback.Name
	}
	meta.Name = cleanModText(meta.Name)
	meta.Version = cleanModText(meta.Version)
	meta.Authors = cleanModText(meta.Authors)
	meta.Description = cleanDescription(meta.Description)
	return meta
}

func mergeModMetadata(base, extra modMetadata) modMetadata {
	if base.ID == "" {
		base.ID = extra.ID
	}
	if base.Name == "" {
		base.Name = extra.Name
	}
	if base.Version == "" {
		base.Version = extra.Version
	}
	if base.Authors == "" {
		base.Authors = extra.Authors
	}
	if base.Description == "" {
		base.Description = extra.Description
	}
	return base
}

func readZipEntry(entry *zip.File, maxBytes int64) ([]byte, error) {
	if entry.UncompressedSize64 > uint64(maxBytes) {
		return nil, os.ErrInvalid
	}
	stream, err := entry.Open()
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	return io.ReadAll(io.LimitReader(stream, maxBytes+1))
}

func parseFabricMetadata(raw []byte) modMetadata {
	var doc struct {
		ID          string            `json:"id"`
		Name        string            `json:"name"`
		Version     string            `json:"version"`
		Description string            `json:"description"`
		Authors     []json.RawMessage `json:"authors"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return modMetadata{}
	}
	authors := make([]string, 0, len(doc.Authors))
	for _, rawAuthor := range doc.Authors {
		var text string
		if err := json.Unmarshal(rawAuthor, &text); err == nil {
			if strings.TrimSpace(text) != "" {
				authors = append(authors, strings.TrimSpace(text))
			}
			continue
		}
		var object struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(rawAuthor, &object); err == nil && strings.TrimSpace(object.Name) != "" {
			authors = append(authors, strings.TrimSpace(object.Name))
		}
	}
	return modMetadata{
		ID:          strings.TrimSpace(doc.ID),
		Name:        strings.TrimSpace(doc.Name),
		Version:     strings.TrimSpace(doc.Version),
		Authors:     strings.Join(authors, ", "),
		Description: doc.Description,
	}
}

func parseQuiltMetadata(raw []byte) modMetadata {
	var doc struct {
		QuiltLoader struct {
			ID       string `json:"id"`
			Version  string `json:"version"`
			Metadata struct {
				Name         string                     `json:"name"`
				Description  string                     `json:"description"`
				Contributors map[string]json.RawMessage `json:"contributors"`
			} `json:"metadata"`
		} `json:"quilt_loader"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return modMetadata{}
	}
	loader := doc.QuiltLoader
	// Quilt 的 contributors 是 map，仅取键名加入作者列表。
	authors := make([]string, 0, len(loader.Metadata.Contributors))
	for name := range loader.Metadata.Contributors {
		if strings.TrimSpace(name) != "" {
			authors = append(authors, strings.TrimSpace(name))
		}
	}
	return modMetadata{
		ID:          strings.TrimSpace(loader.ID),
		Name:        strings.TrimSpace(loader.Metadata.Name),
		Version:     strings.TrimSpace(loader.Version),
		Authors:     strings.Join(authors, ", "),
		Description: loader.Metadata.Description,
	}
}

// parseForgeToml 解析 Forge/NeoForge 的 [[mods]] 段。
//
// 这里刻意只解析展示需要的五个键，不引入完整 TOML 依赖，也不把解析失败
// 升级成安装失败：JAR 的 mods.toml 还可能包含依赖与加载器版本约束。
func parseForgeToml(raw []byte) modMetadata {
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	inMods := false
	meta := modMetadata{}
	for index := 0; index < len(lines); index++ {
		trimmed := strings.TrimSpace(lines[index])
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(trimmed, "[[") {
			inMods = lower == "[[mods]]"
			continue
		}
		if !inMods || trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, value, found := strings.Cut(trimmed, "=")
		if !found {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		value = strings.TrimSpace(value)
		if strings.HasPrefix(value, `"""`) || strings.HasPrefix(value, `'''`) {
			delimiter := value[:3]
			body := strings.TrimPrefix(value, delimiter)
			if closing := strings.Index(body, delimiter); closing >= 0 {
				value = body[:closing]
			} else {
				var builder strings.Builder
				builder.WriteString(body)
				for index+1 < len(lines) {
					index++
					next := lines[index]
					if closingIndex := strings.Index(next, delimiter); closingIndex >= 0 {
						builder.WriteString("\n")
						builder.WriteString(next[:closingIndex])
						break
					}
					builder.WriteString("\n")
					builder.WriteString(next)
				}
				value = builder.String()
			}
		} else {
			value = stripTomlComment(value)
			value = parseTomlScalar(value)
		}
		value = cleanModText(value)
		if value == "" {
			continue
		}
		switch key {
		case "modid":
			if meta.ID == "" {
				meta.ID = value
			}
		case "displayname":
			if meta.Name == "" {
				meta.Name = value
			}
		case "version":
			if meta.Version == "" {
				meta.Version = value
			}
		case "authors":
			if meta.Authors == "" {
				meta.Authors = value
			}
		case "description":
			if meta.Description == "" {
				meta.Description = trimDescription(value)
			}
		}
	}
	return meta
}

func stripTomlComment(value string) string {
	var quote rune
	escaped := false
	for index, char := range value {
		if escaped {
			escaped = false
			continue
		}
		if char == '\\' && quote == '"' {
			escaped = true
			continue
		}
		if quote != 0 {
			if char == quote {
				quote = 0
			}
			continue
		}
		if char == '"' || char == '\'' {
			quote = char
			continue
		}
		if char == '#' {
			return strings.TrimSpace(value[:index])
		}
	}
	return strings.TrimSpace(value)
}

func parseTomlScalar(value string) string {
	value = strings.TrimSpace(value)
	if len(value) >= 2 && value[0] == '\'' {
		if end := strings.LastIndex(value[1:], "'"); end >= 0 {
			return value[1 : end+1]
		}
		return strings.Trim(value, "'")
	}
	if len(value) >= 2 && value[0] == '"' {
		if end := strings.LastIndex(value[1:], `"`); end >= 0 {
			inner := value[1 : end+1]
			if decoded, err := strconv.Unquote(`"` + inner + `"`); err == nil {
				return decoded
			}
			return inner
		}
		return strings.Trim(value, `"`)
	}
	return value
}

func parseManifestMetadata(raw []byte) modMetadata {
	meta := modMetadata{}
	for _, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		key, value, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "implementation-title", "specification-title", "bundle-name":
			if meta.Name == "" {
				meta.Name = strings.TrimSpace(value)
			}
		case "implementation-version", "specification-version", "bundle-version":
			if meta.Version == "" {
				meta.Version = strings.TrimSpace(value)
			}
		}
	}
	return meta
}

// parsePackMetadata 从资源包 zip 或目录的 pack.mcmeta 读取名称与描述。
func parsePackMetadata(path string) packMetadata {
	info, err := os.Stat(path)
	if err != nil {
		return packMetadata{}
	}
	if info.IsDir() {
		raw, readErr := os.ReadFile(filepath.Join(path, "pack.mcmeta"))
		if readErr != nil || len(raw) > maxPackMetadataBytes {
			return packMetadata{}
		}
		return parsePackMcmeta(raw)
	}
	reader, zipErr := zip.OpenReader(path)
	if zipErr != nil {
		return packMetadata{}
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if strings.EqualFold(entry.Name, "pack.mcmeta") {
			raw, readErr := readZipEntry(entry, maxPackMetadataBytes)
			if readErr != nil {
				return packMetadata{}
			}
			return parsePackMcmeta(raw)
		}
	}
	return packMetadata{}
}

func parsePackMcmeta(raw []byte) packMetadata {
	var doc struct {
		Pack struct {
			Description json.RawMessage `json:"description"`
		} `json:"pack"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Pack.Description) == 0 {
		return packMetadata{}
	}
	var value any
	if err := json.Unmarshal(doc.Pack.Description, &value); err != nil {
		return packMetadata{}
	}
	return packMetadata{Description: cleanDescription(componentText(value, 0))}
}

// componentText 尽量把 Minecraft 的文本组件（字符串、数组或带 text/translate 的对象）
// 拼成可读文本；无法识别的结构返回空串而不是报错。
func componentText(value any, depth int) string {
	if depth > 8 {
		return ""
	}
	switch typed := value.(type) {
	case string:
		return typed
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text := strings.TrimSpace(componentText(item, depth+1)); text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, " ")
	case map[string]any:
		parts := make([]string, 0, 3)
		if text, ok := typed["text"].(string); ok && strings.TrimSpace(text) != "" {
			parts = append(parts, text)
		}
		if translate, ok := typed["translate"].(string); ok && strings.TrimSpace(translate) != "" && len(parts) == 0 {
			parts = append(parts, translate)
		}
		if with, ok := typed["with"].([]any); ok {
			for _, item := range with {
				if text := strings.TrimSpace(componentText(item, depth+1)); text != "" {
					parts = append(parts, text)
				}
			}
		}
		if extra, ok := typed["extra"].([]any); ok {
			for _, item := range extra {
				if text := strings.TrimSpace(componentText(item, depth+1)); text != "" {
					parts = append(parts, text)
				}
			}
		}
		return strings.Join(parts, " ")
	default:
		return ""
	}
}

// inspectShaderPack 判断目录/压缩包是否包含 shaders/ 入口。
func inspectShaderPack(path string) (valid bool, description string) {
	info, err := os.Stat(path)
	if err != nil {
		return false, ""
	}
	if info.IsDir() {
		entry, statErr := os.Stat(filepath.Join(path, "shaders"))
		if statErr == nil && entry.IsDir() {
			return true, "本地 Iris / OptiFine 光影包"
		}
		return false, "未发现 shaders/ 目录，可能不是有效的光影包"
	}
	reader, zipErr := zip.OpenReader(path)
	if zipErr != nil {
		return false, "无法读取压缩包，可能不是有效的 .zip 光影包"
	}
	defer reader.Close()
	for _, entry := range reader.File {
		lower := strings.ToLower(strings.TrimPrefix(entry.Name, "/"))
		if strings.HasPrefix(lower, "shaders/") {
			return true, "本地 Iris / OptiFine 光影包"
		}
	}
	return false, "压缩包内未发现 shaders/ 入口，可能不是有效的光影包"
}

func cleanModText(value string) string {
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	return strings.TrimSpace(value)
}

func cleanDescription(value string) string {
	return trimDescription(cleanModText(value))
}

func trimDescription(value string) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= maxDescriptionRunes {
		return string(runes)
	}
	return string(runes[:maxDescriptionRunes]) + "…"
}
