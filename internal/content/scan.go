package content

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// 本文件实现内容索引与磁盘的轻量对账、本地 JAR 元数据/哈希缓存，以及
// 手动导入文件的 Modrinth 哈希识别。

// cachedFileHash 按路径+mtime+size 缓存 SHA-512，文件未变化时不重复读取。
func (s *Service) cachedFileHash(path string) (string, int64, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return "", 0, errors.New("文件不存在")
	}
	key := "hash:" + path
	s.scanMu.Lock()
	if entry, ok := s.scanCache[key]; ok && entry.ModTimeMs == info.ModTime().UnixMilli() && entry.Size == info.Size() && entry.HashErr == nil && entry.SHA512 != "" {
		s.scanMu.Unlock()
		return entry.SHA512, info.Size(), nil
	}
	s.scanMu.Unlock()
	hash, hashErr := hashFileSHA512(path)
	s.scanMu.Lock()
	if s.scanCache == nil {
		s.scanCache = map[string]scanMetadata{}
	}
	if hashErr == nil {
		s.scanCache[key] = scanMetadata{ModTimeMs: info.ModTime().UnixMilli(), Size: info.Size(), SHA512: hash}
	} else {
		s.scanCache[key] = scanMetadata{ModTimeMs: info.ModTime().UnixMilli(), Size: info.Size(), HashErr: hashErr}
	}
	s.scanMu.Unlock()
	if hashErr != nil {
		return "", info.Size(), hashErr
	}
	return hash, info.Size(), nil
}

// trashBytes 统计内容回收站占用空间。
func (s *Service) trashBytes(paths instancePaths) int64 {
	root := filepath.Join(paths.GameDir, contentTrashDirName)
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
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

// reconcileScannedContent 对扫描结果做索引对账：
//   - 索引记录但磁盘不存在的条目：报告并从索引移除（运行中只报告不落盘）；
//   - 磁盘存在但索引没有：标记为本地导入 / 未识别；
//   - 大小变化：modified；哈希不一致：damaged；一致：ok。
func (s *Service) reconcileScannedContent(paths instancePaths, index contentIndex, mods, shaders, packs []ContentItem) (contentIndex, []string, bool) {
	problems := make([]string, 0, 4)
	changed := false
	presentKeys := map[string]struct{}{}

	enrich := func(kind string, items []ContentItem) {
		dir := filepath.Join(paths.GameDir, kindTrashName(kind))
		for position := range items {
			item := &items[position]
			presentKeys[indexKey(kind, item.FileName)] = struct{}{}
			actualPath := filepath.Join(dir, item.FileName)
			if kind == KindMod {
				if located, _, found := locateMod(dir, item.FileName); found {
					actualPath = located
				}
			} else if kind == KindShader {
				if located, found := locateShader(dir, item.FileName); found {
					actualPath = located
				}
			} else if located, found := locateResourcePack(dir, item.FileName); found {
				actualPath = located
			}
			hash, size, hashErr := s.cachedFileHash(actualPath)
			if hashErr == nil {
				item.SHA512 = hash
				item.SizeBytes = size
			}
			record, indexed := index.Files[indexKey(kind, item.FileName)]
			if !indexed || record.ProjectID == "" && record.Origin == "" {
				item.Source = SourceLocal
				item.Origin = OriginImported
				item.Status = StatusUnrecognized
				if indexed && record.ProjectID == "" {
					// 老索引记录缺少项目标识：视为本地导入。
					item.Source = SourceLocal
				}
				if hashErr == nil {
					s.scanMu.Lock()
					identified, ok := s.identified[hash]
					s.scanMu.Unlock()
					if ok {
						item.ProjectID = identified.ProjectID
						item.VersionID = identified.VersionID
						if item.Version == "" {
							item.Version = identified.VersionNumber
						}
						item.Status = StatusOK
					}
				}
				continue
			}
			item.Source = SourceModrinth
			item.Origin = record.Origin
			if item.Origin == "" {
				item.Origin = OriginLauncher
			}
			item.ProjectID = record.ProjectID
			item.VersionID = record.VersionID
			if item.Version == "" {
				item.Version = record.VersionNumber
			}
			switch {
			case hashErr != nil:
				item.Status = StatusDamaged
			case record.SizeBytes > 0 && size != record.SizeBytes:
				item.Status = StatusModified
			case record.SHA512 != "" && !strings.EqualFold(hash, record.SHA512):
				item.Status = StatusDamaged
			default:
				item.Status = StatusOK
			}
		}
	}
	enrich(KindMod, mods)
	enrich(KindShader, shaders)
	enrich(KindResourcePack, packs)

	// 索引里存在但磁盘上找不到的记录：从内存索引移除并报告。
	for key, record := range index.Files {
		if record.Kind == "" {
			// 兼容旧索引缺少 kind 的键：从 key 前缀推断。
			if prefix, _, found := strings.Cut(key, ":"); found {
				record.Kind = prefix
			}
		}
		if _, present := presentKeys[key]; present {
			// 对于模组/资源包/光影，presentKeys 使用逻辑文件名；直接命中即可。
			continue
		}
		// 兼容旧键与记录文件名不一致的情况：按 kind+fileName 再检查一次。
		altKey := indexKey(record.Kind, record.FileName)
		if _, present := presentKeys[altKey]; present {
			continue
		}
		if _, found := actualContentPath(paths.GameDir, record.Kind, record.FileName); found {
			// 文件仍在磁盘（例如停用的模组），不算失联。
			continue
		}
		problems = append(problems, fmt.Sprintf("索引记录的文件不存在：%s（%s）", record.FileName, record.Kind))
		delete(index.Files, key)
		changed = true
	}
	// 如果整个类别扫描为空但索引有记录，上面循环已覆盖。
	// 非运行状态下把修正后的索引落盘；运行中只返回问题，由后续空闲时再写。
	if changed && s.checkInstanceMutable(paths.Meta.ID) == nil {
		if writeErr := writeContentIndex(paths.IndexFile, index); writeErr != nil {
			problems = append(problems, "索引对账结果无法保存")
			changed = false
		}
	} else if changed {
		problems = append(problems, "实例正在运行，索引修正将在退出后完成")
	}
	return index, problems, changed
}

// ReconcileInstanceContent 显式执行一次索引与磁盘对账并返回最新内容列表。
func (s *Service) ReconcileInstanceContent(req InstanceRequest) (InstanceContent, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanContent(paths)
}

// IdentifyLocalContent 对手动导入且未识别的内容计算 SHA-512，并通过 Modrinth
// 哈希接口识别 projectId / versionId；识别结果写入索引并刷新列表。
func (s *Service) IdentifyLocalContent(req InstanceRequest) (InstanceContent, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return InstanceContent{}, err
	}
	if err := s.checkInstanceMutable(req.InstanceID); err != nil {
		return InstanceContent{}, err
	}
	s.mu.Lock()
	current, scanErr := s.scanContent(paths)
	index, indexErr := readContentIndex(paths.IndexFile)
	s.mu.Unlock()
	if scanErr != nil {
		return InstanceContent{}, scanErr
	}
	if indexErr != nil {
		return InstanceContent{}, indexErr
	}
	ctx := contextWithTimeout()
	defer ctx.cancel()
	changed := false
	for _, group := range [][]ContentItem{current.Mods, current.Shaders, current.ResourcePacks} {
		for _, item := range group {
			if item.Origin != OriginImported || item.SHA512 == "" || item.ProjectID != "" {
				continue
			}
			var version modrinthVersion
			if err := s.apiGet(ctx.ctx, "/version_file/"+item.SHA512, nil, &version); err != nil {
				// 单个文件识别失败不阻塞其它文件。
				continue
			}
			if version.ProjectID == "" || version.ID == "" {
				continue
			}
			key := indexKey(item.Kind, item.FileName)
			index.Files[key] = indexedFile{
				Kind:          item.Kind,
				FileName:      item.FileName,
				ProjectID:     version.ProjectID,
				VersionID:     version.ID,
				Name:          version.Name,
				VersionNumber: version.VersionNumber,
				SHA512:        item.SHA512,
				SizeBytes:     item.SizeBytes,
				InstalledAtMS: s.currentTime().UnixMilli(),
				Origin:        OriginImported,
				Loaders:       append([]string{}, version.Loaders...),
				GameVersions:  append([]string{}, version.GameVersions...),
			}
			s.scanMu.Lock()
			if s.identified == nil {
				s.identified = map[string]identifiedVersion{}
			}
			s.identified[item.SHA512] = identifiedVersion{
				ProjectID:     version.ProjectID,
				VersionID:     version.ID,
				Name:          version.Name,
				VersionNumber: version.VersionNumber,
				Loaders:       version.Loaders,
				GameVersions:  version.GameVersions,
			}
			s.scanMu.Unlock()
			changed = true
		}
	}
	if changed {
		unlock, lockErr := s.lockInstanceWrite(req.InstanceID)
		if lockErr != nil {
			return InstanceContent{}, lockErr
		}
		defer unlock()
		if writeErr := writeContentIndex(paths.IndexFile, index); writeErr != nil {
			return InstanceContent{}, writeErr
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanContent(paths)
}

// searchTimeoutContext 提供带取消的轻量 context 包装。
type timeoutContext struct {
	ctx    context.Context
	cancel context.CancelFunc
}

func contextWithTimeout() timeoutContext {
	ctx, cancel := context.WithTimeout(context.Background(), contentAPITimeout)
	return timeoutContext{ctx: ctx, cancel: cancel}
}

// sortedKeys 返回 map 的稳定排序键（调试与测试使用）。
func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
