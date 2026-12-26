package content

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GetInstanceContent 返回实例当前的模组、光影包、资源包及各自启用状态。
func (s *Service) GetInstanceContent(req InstanceRequest) (InstanceContent, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanContent(paths)
}

func (s *Service) scanContent(paths instancePaths) (InstanceContent, error) {
	index, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return InstanceContent{}, err
	}
	mods, err := scanMods(paths, index)
	if err != nil {
		return InstanceContent{}, err
	}
	resourcePacks, err := scanResourcePacks(paths, index)
	if err != nil {
		return InstanceContent{}, err
	}
	shaders, err := scanShaders(paths, index)
	if err != nil {
		return InstanceContent{}, err
	}
	index, indexProblems, _ := s.reconcileScannedContent(paths, index, mods, shaders, resourcePacks)
	result := InstanceContent{
		Instance:      paths.Ref,
		Mods:          mods,
		Shaders:       shaders,
		ResourcePacks: resourcePacks,
		TrashCount:    countTrash(paths),
		TrashBytes:    s.trashBytes(paths),
		IndexProblems: indexProblems,
	}
	if result.Mods == nil {
		result.Mods = []ContentItem{}
	}
	if result.Shaders == nil {
		result.Shaders = []ContentItem{}
	}
	if result.ResourcePacks == nil {
		result.ResourcePacks = []ContentItem{}
	}
	return result, nil
}

func applyIndexedRecord(item *ContentItem, record indexedFile, found bool) {
	if !found || record.ProjectID == "" {
		return
	}
	item.Source = SourceModrinth
	item.ProjectID = record.ProjectID
	item.VersionID = record.VersionID
	if item.Version == "" {
		item.Version = record.VersionNumber
	}
}

func scanMods(paths instancePaths, index contentIndex) ([]ContentItem, error) {
	dir := filepath.Join(paths.GameDir, "mods")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []ContentItem{}, nil
		}
		return nil, errors.New("无法读取模组目录")
	}
	items := make([]ContentItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		actualName := entry.Name()
		var baseName string
		enabled := false
		switch {
		case strings.HasSuffix(actualName, ".jar.disabled"):
			baseName = strings.TrimSuffix(actualName, ".disabled")
		case strings.HasSuffix(actualName, ".jar"):
			baseName = actualName
			enabled = true
		default:
			continue
		}
		path := filepath.Join(dir, actualName)
		meta := parseModMetadata(path)
		item := ContentItem{
			ID:          baseName,
			Kind:        KindMod,
			Name:        meta.Name,
			FileName:    baseName,
			Enabled:     enabled,
			SizeBytes:   fileSize(path),
			Source:      SourceLocal,
			Version:     meta.Version,
			Author:      meta.Authors,
			Description: meta.Description,
		}
		if strings.TrimSpace(item.Name) == "" {
			item.Name = strings.TrimSuffix(baseName, ".jar")
		}
		record, indexed := index.Files[indexKey(KindMod, baseName)]
		applyIndexedRecord(&item, record, indexed)
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)
		if left == right {
			return items[i].FileName < items[j].FileName
		}
		return left < right
	})
	return items, nil
}

func locateMod(modsDir, baseName string) (path string, enabled bool, found bool) {
	if !validLogicalName(baseName) || !strings.HasSuffix(strings.ToLower(baseName), ".jar") {
		return "", false, false
	}
	enabledPath := filepath.Join(modsDir, baseName)
	if info, err := os.Lstat(enabledPath); err == nil && info.Mode().IsRegular() {
		return enabledPath, true, true
	}
	disabledPath := enabledPath + ".disabled"
	if info, err := os.Lstat(disabledPath); err == nil && info.Mode().IsRegular() {
		return disabledPath, false, true
	}
	return "", false, false
}

func scanResourcePacks(paths instancePaths, index contentIndex) ([]ContentItem, error) {
	dir := filepath.Join(paths.GameDir, "resourcepacks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []ContentItem{}, nil
		}
		return nil, errors.New("无法读取资源包目录")
	}
	entriesOrder, optionsErr := readOptionsResourcePackEntries(paths.GameDir)
	if optionsErr != nil {
		// 列表仍要展示磁盘内容；错误的 options.txt 只影响启用状态呈现。
		entriesOrder = nil
	}
	rank := map[string]int{}
	for order, entry := range entriesOrder {
		if strings.HasPrefix(entry, "file/") {
			name := strings.TrimPrefix(entry, "file/")
			if name != "" {
				rank[name] = order
			}
		}
	}
	type scannedPack struct {
		item  ContentItem
		order int
	}
	scanned := make([]scannedPack, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(dir, name)
		info, infoErr := os.Lstat(path)
		if infoErr != nil {
			continue
		}
		if !info.IsDir() && !strings.HasSuffix(strings.ToLower(name), ".zip") {
			continue
		}
		meta := parsePackMetadata(path)
		displayName := meta.Name
		if strings.TrimSpace(displayName) == "" {
			displayName = strings.TrimSuffix(name, filepath.Ext(name))
		}
		order, enabled := rank[name]
		item := ContentItem{
			ID:          name,
			Kind:        KindResourcePack,
			Name:        displayName,
			FileName:    name,
			Enabled:     enabled,
			SizeBytes:   fileSize(path),
			Source:      SourceLocal,
			Description: meta.Description,
		}
		record, indexed := index.Files[indexKey(KindResourcePack, name)]
		applyIndexedRecord(&item, record, indexed)
		if !enabled {
			order = -1
		}
		scanned = append(scanned, scannedPack{item: item, order: order})
	}
	sort.SliceStable(scanned, func(i, j int) bool {
		left, right := scanned[i], scanned[j]
		if left.item.Enabled != right.item.Enabled {
			return left.item.Enabled
		}
		if left.item.Enabled && left.order != right.order {
			// options.txt 末尾优先级最高；界面顶部显示最高优先级，因此降序。
			return left.order > right.order
		}
		leftName, rightName := strings.ToLower(left.item.Name), strings.ToLower(right.item.Name)
		if leftName == rightName {
			return left.item.FileName < right.item.FileName
		}
		return leftName < rightName
	})
	items := make([]ContentItem, 0, len(scanned))
	for position, entry := range scanned {
		entry.item.Priority = position + 1
		items = append(items, entry.item)
	}
	return items, nil
}

func locateResourcePack(packsDir, baseName string) (string, bool) {
	if !validLogicalName(baseName) {
		return "", false
	}
	path := filepath.Join(packsDir, baseName)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	if !info.IsDir() && !strings.HasSuffix(strings.ToLower(baseName), ".zip") {
		return "", false
	}
	return path, true
}

type irisState struct {
	Enabled bool
	Pack    string
}

func scanShaders(paths instancePaths, index contentIndex) ([]ContentItem, error) {
	dir := filepath.Join(paths.GameDir, "shaderpacks")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []ContentItem{}, nil
		}
		return nil, errors.New("无法读取光影包目录")
	}
	state, _ := readIrisState(filepath.Join(paths.GameDir, "config", "iris.properties"))
	items := make([]ContentItem, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || entry.Type()&os.ModeSymlink != 0 {
			continue
		}
		path := filepath.Join(dir, name)
		info, infoErr := os.Lstat(path)
		if infoErr != nil {
			continue
		}
		if !info.IsDir() && !strings.HasSuffix(strings.ToLower(name), ".zip") {
			continue
		}
		valid, description := inspectShaderPack(path)
		item := ContentItem{
			ID:          name,
			Kind:        KindShader,
			Name:        strings.TrimSuffix(name, filepath.Ext(name)),
			FileName:    name,
			Enabled:     valid && state.Enabled && state.Pack == name,
			SizeBytes:   fileSize(path),
			Source:      SourceLocal,
			Description: description,
			Valid:       valid,
		}
		record, indexed := index.Files[indexKey(KindShader, name)]
		applyIndexedRecord(&item, record, indexed)
		items = append(items, item)
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Enabled != items[j].Enabled {
			return items[i].Enabled
		}
		if items[i].Valid != items[j].Valid {
			return items[i].Valid
		}
		left, right := strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)
		if left == right {
			return items[i].FileName < items[j].FileName
		}
		return left < right
	})
	return items, nil
}

func locateShader(shaderDir, baseName string) (string, bool) {
	if !validLogicalName(baseName) {
		return "", false
	}
	path := filepath.Join(shaderDir, baseName)
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return "", false
	}
	if !info.IsDir() && !strings.HasSuffix(strings.ToLower(baseName), ".zip") {
		return "", false
	}
	return path, true
}

// SetContentEnabled 启用或停用一项本地内容，并返回更新后的完整列表。
func (s *Service) SetContentEnabled(req SetContentEnabledRequest) (InstanceContent, error) {
	unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
	if lockErr != nil {
		return InstanceContent{}, lockErr
	}
	defer unlock()
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	if !validLogicalName(req.FileName) {
		return InstanceContent{}, errors.New("内容文件名无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	switch req.Kind {
	case KindMod:
		modsDir := filepath.Join(paths.GameDir, "mods")
		actual, enabled, found := locateMod(modsDir, req.FileName)
		if !found {
			return InstanceContent{}, errors.New("模组文件不存在")
		}
		if enabled != req.Enabled {
			target := filepath.Join(modsDir, req.FileName)
			if !req.Enabled {
				target += ".disabled"
			}
			if _, statErr := os.Lstat(target); statErr == nil {
				return InstanceContent{}, errors.New("目标文件名已存在，无法切换模组状态")
			}
			if renameErr := os.Rename(actual, target); renameErr != nil {
				return InstanceContent{}, errors.New("无法切换模组状态，文件可能正被游戏占用")
			}
		}
	case KindResourcePack:
		if _, found := locateResourcePack(filepath.Join(paths.GameDir, "resourcepacks"), req.FileName); !found {
			return InstanceContent{}, errors.New("资源包不存在")
		}
		if updateErr := updateResourcePackSelection(paths.GameDir, req.FileName, req.Enabled); updateErr != nil {
			return InstanceContent{}, updateErr
		}
	case KindShader:
		shaderPath, found := locateShader(filepath.Join(paths.GameDir, "shaderpacks"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("光影包不存在")
		}
		valid, _ := inspectShaderPack(shaderPath)
		if req.Enabled && !valid {
			return InstanceContent{}, errors.New("该压缩包缺少 shaders/ 目录，无法作为光影包启用")
		}
		if err := setIrisShaderEnabled(paths.GameDir, req.FileName, req.Enabled); err != nil {
			return InstanceContent{}, err
		}
	default:
		return InstanceContent{}, errors.New("不支持的内容类别")
	}
	return s.scanContent(paths)
}

// RemoveContent 将内容移入实例内回收目录并清理索引；游戏存档与核心文件不受影响。
func (s *Service) removeContentLegacy(req RemoveContentRequest) (InstanceContent, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	if !validLogicalName(req.FileName) {
		return InstanceContent{}, errors.New("内容文件名无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	index, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return InstanceContent{}, err
	}
	switch req.Kind {
	case KindMod:
		actual, _, found := locateMod(filepath.Join(paths.GameDir, "mods"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("模组文件不存在")
		}
		if _, moveErr := moveToContentTrash(paths, "mods", actual); moveErr != nil {
			return InstanceContent{}, moveErr
		}
	case KindResourcePack:
		actual, found := locateResourcePack(filepath.Join(paths.GameDir, "resourcepacks"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("资源包不存在")
		}
		entries, optionsErr := readOptionsResourcePackEntries(paths.GameDir)
		wasEnabled := optionsErr == nil && containsResourcePackEntry(entries, req.FileName)
		trashPath, moveErr := moveToContentTrash(paths, "resourcepacks", actual)
		if moveErr != nil {
			return InstanceContent{}, moveErr
		}
		if wasEnabled {
			if updateErr := updateResourcePackSelection(paths.GameDir, req.FileName, false); updateErr != nil {
				_ = os.Rename(trashPath, actual)
				return InstanceContent{}, updateErr
			}
		}
	case KindShader:
		actual, found := locateShader(filepath.Join(paths.GameDir, "shaderpacks"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("光影包不存在")
		}
		state, _ := readIrisState(filepath.Join(paths.GameDir, "config", "iris.properties"))
		wasActive := state.Enabled && state.Pack == req.FileName
		trashPath, moveErr := moveToContentTrash(paths, "shaderpacks", actual)
		if moveErr != nil {
			return InstanceContent{}, moveErr
		}
		if wasActive {
			if updateErr := setIrisShaderEnabled(paths.GameDir, req.FileName, false); updateErr != nil {
				_ = os.Rename(trashPath, actual)
				return InstanceContent{}, updateErr
			}
		}
	default:
		return InstanceContent{}, errors.New("不支持的内容类别")
	}
	delete(index.Files, indexKey(req.Kind, req.FileName))
	if writeErr := writeContentIndex(paths.IndexFile, index); writeErr != nil {
		return InstanceContent{}, writeErr
	}
	return s.scanContent(paths)
}

// MoveContent 调整资源包优先级；up 表示提高优先级（更靠前覆盖其他资源包）。
func (s *Service) MoveContent(req MoveContentRequest) (InstanceContent, error) {
	if req.Kind != KindResourcePack {
		return InstanceContent{}, errors.New("只有资源包支持调整优先级")
	}
	unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
	if lockErr != nil {
		return InstanceContent{}, lockErr
	}
	defer unlock()
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	if !validLogicalName(req.FileName) {
		return InstanceContent{}, errors.New("资源包文件名无效")
	}
	direction := strings.ToLower(strings.TrimSpace(req.Direction))
	if direction != "up" && direction != "down" {
		return InstanceContent{}, errors.New("排序方向无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, found := locateResourcePack(filepath.Join(paths.GameDir, "resourcepacks"), req.FileName); !found {
		return InstanceContent{}, errors.New("资源包不存在")
	}
	updateErr := updateOptionsResourcePacks(paths.GameDir, func(entries []string) ([]string, error) {
		key := "file/" + req.FileName
		position := -1
		for index, entry := range entries {
			if entry == key {
				position = index
				break
			}
		}
		if position < 0 {
			return nil, errors.New("请先启用该资源包再调整优先级")
		}
		target := -1
		if direction == "up" {
			for index := position + 1; index < len(entries); index++ {
				if strings.HasPrefix(entries[index], "file/") {
					target = index
					break
				}
			}
		} else {
			for index := position - 1; index >= 0; index-- {
				if strings.HasPrefix(entries[index], "file/") {
					target = index
					break
				}
			}
		}
		if target < 0 {
			if direction == "up" {
				return nil, errors.New("已经处于最高优先级")
			}
			return nil, errors.New("已经处于最低优先级")
		}
		entries[position], entries[target] = entries[target], entries[position]
		return entries, nil
	})
	if updateErr != nil {
		return InstanceContent{}, updateErr
	}
	return s.scanContent(paths)
}

// moveToContentTrash 把文件或目录移入实例内回收目录，返回归档后的路径以便失败回滚。
func moveToContentTrash(paths instancePaths, kindDir, sourcePath string) (string, error) {
	trashDir := filepath.Join(paths.GameDir, contentTrashDirName, kindDir)
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return "", errors.New("无法创建内容回收目录")
	}
	base := safeFileName(filepath.Base(sourcePath))
	if base == "" {
		base = "content"
	}
	target := filepath.Join(trashDir, fmt.Sprintf("%d-%s", time.Now().UnixNano(), base))
	if err := os.Rename(sourcePath, target); err != nil {
		return "", errors.New("无法移入内容回收目录，文件可能正被游戏占用")
	}
	return target, nil
}

func countTrash(paths instancePaths) int {
	root := filepath.Join(paths.GameDir, contentTrashDirName)
	kinds, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	total := 0
	for _, kind := range kinds {
		if !kind.IsDir() {
			continue
		}
		entries, readErr := os.ReadDir(filepath.Join(root, kind.Name()))
		if readErr == nil {
			total += len(entries)
		}
	}
	return total
}

// ===== options.txt：资源包启用与优先级 =====

func optionsLineEnding(raw []byte) string {
	if bytes.Contains(raw, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}

func splitOptionLines(raw []byte) ([]string, string) {
	ending := optionsLineEnding(raw)
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines, ending
}

func findResourcePacksLine(lines []string) (int, []string, error) {
	for index, line := range lines {
		key, value, found := strings.Cut(line, ":")
		if !found || strings.TrimSpace(key) != "resourcePacks" {
			continue
		}
		value = strings.TrimSpace(value)
		entries := []string{}
		if value != "" {
			if err := json.Unmarshal([]byte(value), &entries); err != nil {
				return -1, nil, errors.New("options.txt 中 resourcePacks 格式无法解析")
			}
		}
		return index, entries, nil
	}
	return -1, []string{}, nil
}

func readOptionsResourcePackEntries(gameDir string) ([]string, error) {
	path := filepath.Join(gameDir, "options.txt")
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return []string{}, nil
		}
		return nil, errors.New("无法读取 options.txt")
	}
	lines, _ := splitOptionLines(raw)
	_, entries, parseErr := findResourcePacksLine(lines)
	if parseErr != nil {
		return nil, parseErr
	}
	return entries, nil
}

func updateOptionsResourcePacks(gameDir string, mutate func([]string) ([]string, error)) error {
	path := filepath.Join(gameDir, "options.txt")
	raw, err := os.ReadFile(path)
	ending := "\n"
	lines := []string{}
	mode := fs.FileMode(0o644)
	if err == nil {
		lines, ending = splitOptionLines(raw)
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.New("无法读取 options.txt")
	}
	lineIndex, entries, parseErr := findResourcePacksLine(lines)
	if parseErr != nil {
		return parseErr
	}
	nextEntries, mutateErr := mutate(append([]string{}, entries...))
	if mutateErr != nil {
		return mutateErr
	}
	encoded, marshalErr := json.Marshal(nextEntries)
	if marshalErr != nil {
		return errors.New("无法编码资源包设置")
	}
	newLine := "resourcePacks:" + string(encoded)
	if lineIndex >= 0 {
		lines[lineIndex] = newLine
	} else {
		lines = append(lines, newLine)
	}
	content := strings.Join(lines, ending) + ending
	if writeErr := writeFileAtomic(path, []byte(content), mode); writeErr != nil {
		return errors.New("无法保存 options.txt")
	}
	return nil
}

func containsResourcePackEntry(entries []string, fileName string) bool {
	key := "file/" + fileName
	for _, entry := range entries {
		if entry == key {
			return true
		}
	}
	return false
}

func updateResourcePackSelection(gameDir, fileName string, enabled bool) error {
	return updateOptionsResourcePacks(gameDir, func(entries []string) ([]string, error) {
		key := "file/" + fileName
		next := make([]string, 0, len(entries)+1)
		found := false
		for _, entry := range entries {
			if entry == key {
				found = true
				if !enabled {
					continue
				}
			}
			next = append(next, entry)
		}
		if enabled && !found {
			// options.txt 列表末尾优先级最高：新启用的资源包放在末尾。
			next = append(next, key)
		}
		return next, nil
	})
}

// ===== iris.properties：光影包当前启用项 =====

func parseIrisLines(lines []string) irisState {
	state := irisState{}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			continue
		}
		index := -1
		for i, char := range trimmed {
			if (char == '=' || char == ':') && (i == 0 || trimmed[i-1] != '\\') {
				index = i
				break
			}
		}
		if index < 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:index])
		value := strings.TrimSpace(trimmed[index+1:])
		switch key {
		case "enableShaders":
			state.Enabled = strings.EqualFold(unescapeProperty(value), "true")
		case "shaderPack":
			state.Pack = unescapeProperty(value)
		}
	}
	if state.Pack == "" {
		state.Enabled = false
	}
	return state
}

func readIrisState(path string) (irisState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return irisState{}, nil
		}
		return irisState{}, err
	}
	lines, _ := splitOptionLines(raw)
	return parseIrisLines(lines), nil
}

func unescapeProperty(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	var builder strings.Builder
	escaped := false
	for _, char := range value {
		if escaped {
			builder.WriteRune(char)
			escaped = false
			continue
		}
		if char == '\\' {
			escaped = true
			continue
		}
		builder.WriteRune(char)
	}
	if escaped {
		builder.WriteRune('\\')
	}
	return builder.String()
}

func escapePropertyValue(value string) string {
	var builder strings.Builder
	for index, char := range value {
		switch char {
		case '\\':
			builder.WriteString(`\\`)
		case '=', ':', '#', '!':
			builder.WriteString(`\`)
			builder.WriteRune(char)
		case ' ':
			if index == 0 {
				builder.WriteString(`\ `)
			} else {
				builder.WriteRune(char)
			}
		default:
			builder.WriteRune(char)
		}
	}
	return builder.String()
}

func setIrisProperties(path string, enabled bool, pack string) error {
	raw, err := os.ReadFile(path)
	lines := []string{}
	ending := "\n"
	if err == nil {
		lines, ending = splitOptionLines(raw)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.New("无法读取 Iris 光影配置")
	}
	setLine := func(key, value string) {
		replacement := key + "=" + value
		for index, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
				continue
			}
			lineKey, _, found := strings.Cut(trimmed, "=")
			if !found {
				continue
			}
			if strings.TrimSpace(lineKey) == key {
				lines[index] = replacement
				return
			}
		}
		lines = append(lines, replacement)
	}
	if enabled {
		setLine("enableShaders", "true")
		setLine("shaderPack", escapePropertyValue(pack))
	} else {
		setLine("enableShaders", "false")
		setLine("shaderPack", "")
	}
	content := strings.Join(lines, ending) + ending
	if writeErr := writeFileAtomic(path, []byte(content), 0o644); writeErr != nil {
		return errors.New("无法保存 Iris 光影配置")
	}
	return nil
}

func setIrisShaderEnabled(gameDir, fileName string, enabled bool) error {
	path := filepath.Join(gameDir, "config", "iris.properties")
	state, err := readIrisState(path)
	if err != nil {
		return errors.New("无法读取 Iris 光影配置")
	}
	if enabled {
		return setIrisProperties(path, true, fileName)
	}
	if state.Enabled && state.Pack == fileName {
		return setIrisProperties(path, false, "")
	}
	return nil
}
