package content

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 本文件实现带事务日志的内容删除，以及内容回收站（与实例回收站无关）的
// 查看、恢复、永久删除与清空。

// RemoveContent 将内容移入实例内回收目录并提交索引，全过程写事务日志。
func (s *Service) RemoveContent(req RemoveContentRequest) (InstanceContent, error) {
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
	if req.Kind != KindMod && req.Kind != KindShader && req.Kind != KindResourcePack {
		return InstanceContent{}, errors.New("不支持的内容类别")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	index, err := readContentIndex(paths.IndexFile)
	if err != nil {
		return InstanceContent{}, err
	}
	indexAfter := index.clone()
	delete(indexAfter.Files, indexKey(req.Kind, req.FileName))

	var actualPath string
	switch req.Kind {
	case KindMod:
		actual, _, found := locateMod(filepath.Join(paths.GameDir, "mods"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("模组文件不存在")
		}
		actualPath = actual
	case KindResourcePack:
		actual, found := locateResourcePack(filepath.Join(paths.GameDir, "resourcepacks"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("资源包不存在")
		}
		actualPath = actual
	case KindShader:
		actual, found := locateShader(filepath.Join(paths.GameDir, "shaderpacks"), req.FileName)
		if !found {
			return InstanceContent{}, errors.New("光影包不存在")
		}
		actualPath = actual
	}
	// 记录启用状态，删除成功后要把它从 options.txt / iris.properties 中移除。
	wasEnabled := false
	if req.Kind == KindResourcePack {
		entries, optionsErr := readOptionsResourcePackEntries(paths.GameDir)
		wasEnabled = optionsErr == nil && containsResourcePackEntry(entries, req.FileName)
	} else if req.Kind == KindShader {
		state, _ := readIrisState(filepath.Join(paths.GameDir, "config", "iris.properties"))
		wasEnabled = state.Enabled && state.Pack == req.FileName
	}

	txnID := s.transactionID()
	kindDir := kindTrashName(req.Kind)
	trashDir := filepath.Join(paths.GameDir, contentTrashDirName, kindDir)
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return InstanceContent{}, errors.New("无法创建内容回收目录")
	}
	base := safeFileName(filepath.Base(actualPath))
	if base == "" {
		base = "content"
	}
	trashAbs := filepath.Join(trashDir, txnID+"-"+base)
	oldRel, relErr := relativeToGame(paths.GameDir, actualPath)
	if relErr != nil {
		return InstanceContent{}, relErr
	}
	trashRel, trashRelErr := relativeToGame(paths.GameDir, trashAbs)
	if trashRelErr != nil {
		return InstanceContent{}, trashRelErr
	}
	txn := &contentTransaction{
		ID:          txnID,
		Operation:   txnOperationRemove,
		InstanceID:  paths.Meta.ID,
		Phase:       "prepared",
		OldFiles:    []txnFile{{Path: oldRel, TrashPath: trashRel}},
		IndexBefore: index,
		IndexAfter:  indexAfter,
		CreatedAtMs: s.currentTime().UnixMilli(),
	}
	if writeErr := writeContentTransaction(paths.GameDir, txn); writeErr != nil {
		return InstanceContent{}, writeErr
	}
	if moveErr := os.Rename(actualPath, trashAbs); moveErr != nil {
		removeContentTransaction(paths.GameDir)
		return InstanceContent{}, errors.New("无法移入内容回收目录，文件可能正被游戏占用")
	}
	if wasEnabled {
		var disableErr error
		if req.Kind == KindResourcePack {
			disableErr = updateResourcePackSelection(paths.GameDir, req.FileName, false)
		} else {
			disableErr = setIrisShaderEnabled(paths.GameDir, req.FileName, false)
		}
		if disableErr != nil {
			_ = os.Rename(trashAbs, actualPath)
			removeContentTransaction(paths.GameDir)
			return InstanceContent{}, disableErr
		}
	}
	txn.Phase = "moved-old"
	_ = writeContentTransaction(paths.GameDir, txn)
	if writeErr := writeContentIndex(paths.IndexFile, indexAfter); writeErr != nil {
		// 回滚：从回收站移回并恢复 IndexBefore。
		_, _ = RecoverContentTransaction(paths.GameDir)
		if wasEnabled {
			if req.Kind == KindResourcePack {
				_ = updateResourcePackSelection(paths.GameDir, req.FileName, true)
			} else {
				_ = setIrisShaderEnabled(paths.GameDir, req.FileName, true)
			}
		}
		return InstanceContent{}, writeErr
	}
	if record, exists := index.Files[indexKey(req.Kind, req.FileName)]; exists {
		writeTrashMetadata(paths, kindDir, txnID+"-"+base, record)
	}
	removeContentTransaction(paths.GameDir)
	return s.scanContent(paths)
}

// parseTrashEntry 解析回收站条目名 `<unixNano>-<原文件名>`。
func parseTrashEntry(entry string) (int64, string) {
	prefix, rest, found := strings.Cut(entry, "-")
	if !found {
		return 0, entry
	}
	millis, err := strconv.ParseInt(prefix, 10, 64)
	if err != nil || millis <= 0 {
		return 0, entry
	}
	if millis > 1_000_000_000_000_000 {
		millis /= 1_000_000
	}
	return millis, rest
}

func trashKindFromDir(dir string) (string, bool) {
	switch dir {
	case "mods":
		return KindMod, true
	case "shaderpacks":
		return KindShader, true
	case "resourcepacks":
		return KindResourcePack, true
	default:
		return "", false
	}
}

func pathSize(path string) int64 {
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, statErr := entry.Info(); statErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}

// parseTrashID 校验并拆解 `<kindDir>/<entry>` 形式的回收站标识。
func parseTrashID(trashID string) (kindDir, entry, kind string, ok bool) {
	parts := strings.Split(filepath.ToSlash(trashID), "/")
	if len(parts) != 2 || !validLogicalName(parts[0]) || !validLogicalName(parts[1]) {
		return "", "", "", false
	}
	kind, valid := trashKindFromDir(parts[0])
	if !valid {
		return "", "", "", false
	}
	return parts[0], parts[1], kind, true
}

// ListContentTrash 返回实例内容回收站条目与占用统计。
func (s *Service) ListContentTrash(req InstanceRequest) (ContentTrashList, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return ContentTrashList{}, err
	}
	result := ContentTrashList{Items: []ContentTrashItem{}}
	root := filepath.Join(paths.GameDir, contentTrashDirName)
	for _, kindDir := range []string{"mods", "shaderpacks", "resourcepacks"} {
		dir := filepath.Join(root, kindDir)
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			continue
		}
		for _, entry := range entries {
			if entry.IsDir() || strings.HasSuffix(entry.Name(), ".meta.json") {
				continue
			}
			kind, _ := trashKindFromDir(kindDir)
			deletedAt, originalName := parseTrashEntry(entry.Name())
			if deletedAt == 0 {
				if info, infoErr := entry.Info(); infoErr == nil {
					deletedAt = info.ModTime().UnixMilli()
				}
				originalName = entry.Name()
			}
			abs := filepath.Join(dir, entry.Name())
			var size int64
			if info, statErr := os.Stat(abs); statErr == nil {
				if info.IsDir() {
					size = pathSize(abs)
				} else {
					size = info.Size()
				}
			}
			_, targetErr := os.Lstat(filepath.Join(paths.GameDir, kindDir, originalName))
			item := ContentTrashItem{
				TrashID:          kindDir + "/" + entry.Name(),
				Kind:             kind,
				OriginalFileName: originalName,
				DeletedAtMs:      deletedAt,
				SizeBytes:        size,
				Restorable:       os.IsNotExist(targetErr),
			}
			if !item.Restorable {
				item.Error = "目标位置已存在同名文件，无法直接恢复"
			}
			result.Items = append(result.Items, item)
			result.TotalBytes += size
		}
	}
	sort.SliceStable(result.Items, func(i, j int) bool {
		if result.Items[i].DeletedAtMs != result.Items[j].DeletedAtMs {
			return result.Items[i].DeletedAtMs > result.Items[j].DeletedAtMs
		}
		return result.Items[i].TrashID < result.Items[j].TrashID
	})
	return result, nil
}

// RestoreContent 把回收站中的一项内容恢复到原类别目录。
func (s *Service) RestoreContent(req RestoreContentRequest) (InstanceContent, error) {
	unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
	if lockErr != nil {
		return InstanceContent{}, lockErr
	}
	defer unlock()
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	kindDir, entry, _, ok := parseTrashID(req.TrashID)
	if !ok {
		return InstanceContent{}, errors.New("回收站条目无效")
	}
	_, originalName := parseTrashEntry(entry)
	if !validLogicalName(originalName) {
		return InstanceContent{}, errors.New("回收站原文件名无效")
	}
	trashDir := filepath.Join(paths.GameDir, contentTrashDirName, kindDir)
	source := filepath.Join(trashDir, entry)
	if info, statErr := os.Lstat(source); statErr != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return InstanceContent{}, errors.New("回收站内容不存在")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	targetDir := filepath.Join(paths.GameDir, kindDir)
	target := filepath.Join(targetDir, originalName)
	if _, statErr := os.Lstat(target); statErr == nil {
		return InstanceContent{}, errors.New("目标位置已存在同名文件，无法恢复")
	}
	if mkErr := os.MkdirAll(targetDir, 0o755); mkErr != nil {
		return InstanceContent{}, errors.New("无法创建内容目录")
	}
	if renameErr := os.Rename(source, target); renameErr != nil {
		return InstanceContent{}, errors.New("无法恢复内容，文件可能正被占用")
	}
	// 保留原索引记录（若删除前存在），恢复后来源与版本信息仍然可信。
	if metaRaw, readErr := os.ReadFile(filepath.Join(trashDir, entry+".meta.json")); readErr == nil {
		var record indexedFile
		if unmarshalErr := json.Unmarshal(metaRaw, &record); unmarshalErr == nil && record.ProjectID != "" {
			index, indexErr := readContentIndex(paths.IndexFile)
			if indexErr == nil {
				index.Files[indexKey(record.Kind, record.FileName)] = record
				_ = writeContentIndex(paths.IndexFile, index)
			}
		}
	}
	_ = os.Remove(filepath.Join(trashDir, entry+".meta.json"))
	return s.scanContent(paths)
}

// DeleteTrashContent 永久删除内容回收站中的一项。
func (s *Service) DeleteTrashContent(req DeleteTrashContentRequest) (ContentTrashList, error) {
	unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
	if lockErr != nil {
		return ContentTrashList{}, lockErr
	}
	defer unlock()
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return ContentTrashList{}, err
	}
	kindDir, entry, _, ok := parseTrashID(req.TrashID)
	if !ok {
		return ContentTrashList{}, errors.New("回收站条目无效")
	}
	trashDir := filepath.Join(paths.GameDir, contentTrashDirName, kindDir)
	target := filepath.Join(trashDir, entry)
	info, statErr := os.Lstat(target)
	if statErr != nil || info.Mode()&os.ModeSymlink != 0 {
		return ContentTrashList{}, errors.New("回收站内容不存在")
	}
	if removeErr := os.RemoveAll(target); removeErr != nil {
		return ContentTrashList{}, errors.New("无法永久删除该内容，文件可能正被占用")
	}
	_ = os.Remove(target + ".meta.json")
	return s.ListContentTrash(InstanceRequest{InstanceID: req.InstanceID})
}

// EmptyContentTrash 清空实例内容回收站并返回统计。
func (s *Service) EmptyContentTrash(req InstanceRequest) (ContentTrashList, error) {
	unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
	if lockErr != nil {
		return ContentTrashList{}, lockErr
	}
	defer unlock()
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return ContentTrashList{}, err
	}
	root := filepath.Join(paths.GameDir, contentTrashDirName)
	for _, kindDir := range []string{"mods", "shaderpacks", "resourcepacks"} {
		dir := filepath.Join(root, kindDir)
		entries, readErr := os.ReadDir(dir)
		if readErr != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			_ = os.RemoveAll(filepath.Join(dir, entry.Name()))
		}
	}
	return s.ListContentTrash(InstanceRequest{InstanceID: req.InstanceID})
}

// writeTrashMetadata 在回收站条目旁记录原索引记录，供恢复后保留来源信息。
func writeTrashMetadata(paths instancePaths, kindDir, entryName string, record indexedFile) {
	if record.ProjectID == "" {
		return
	}
	raw, err := json.Marshal(record)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(paths.GameDir, contentTrashDirName, kindDir, entryName+".meta.json"), raw, 0o644)
}

// contentTrashTime 用于测试构造可读时间。
func contentTrashTime(ms int64) time.Time { return time.UnixMilli(ms) }
