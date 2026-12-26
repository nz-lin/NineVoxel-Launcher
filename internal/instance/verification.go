package instance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
)

// 本文件实现实例核心完整性核验缓存，把「列表快速加载」与「数万文件的核验」分开。
//
// 设计约束：
//   - 列表只读缓存与 manifest 的 stat 指纹；缓存命中时不逐文件遍历；
//   - 首次/失效/过期时在后台核验，列表立即返回已安装基本信息并标记
//     verificationInProgress；
//   - 核验结果持久化到 <root>/cache/core-verification.json，重启后首次列表
//     也能命中（manifest 未变时）；
//   - 修复、重建、安装、删除、手动校验通过 generation 递增主动失效，
//     晚到的后台结果会因 generation 不匹配被丢弃；
//   - 启动游戏前的校验在 launch 包路径里同步执行，不读取本缓存。

const (
	// coreVerificationOK 表示清单与全部文件（存在性与大小）通过核验。
	coreVerificationOK = "ok"
	// coreVerificationDamaged 表示清单存在但文件大小不符/清单损坏。
	coreVerificationDamaged = "damaged"
	// coreVerificationIncomplete 表示清单存在但部分必需文件缺失。
	coreVerificationIncomplete = "incomplete"
	// coreVerificationUnknown 表示尚无核验结果（列表当前触发后台核验）。
	coreVerificationUnknown = "unknown"

	// coreVerificationDiskSchema 是持久化缓存文件的结构版本。
	coreVerificationDiskSchema = 1
)

// coreVerificationTTL 是核验结果的「新鲜」窗口。
//
// 窗口内列表直接信任结果、不触发任何文件遍历；过期后列表仍先返回缓存状态，
// 同时在后台重新核验。改为变量便于测试注入短 TTL。
var coreVerificationTTL = 5 * time.Minute

// coreVerificationNow 是时钟注入点（测试用）。
var coreVerificationNow = time.Now

// verifyCoreWithSnapshot 是核验实现的注入点，测试可统计列表缓存命中时是否
// 仍触发逐文件遍历。
var verifyCoreWithSnapshot = core.VerifyManifestWithSnapshot

// CoreVerificationCache 是某个实例核心最近一次完整性核验的结果。
type CoreVerificationCache struct {
	InstanceID string `json:"instanceId"`
	VersionID  string `json:"versionId,omitempty"`
	// ManifestHash 是 manifest 文件内容的 SHA-256（manifest 指纹）。
	ManifestHash string `json:"manifestHash"`
	// ManifestFileSize / ManifestFileModNs 用于列表快速判断 manifest 是否变化，
	// 命中时无需重新读取整个清单文件。
	ManifestFileSize  int64 `json:"manifestFileSize,omitempty"`
	ManifestFileModNs int64 `json:"manifestFileModNs,omitempty"`
	// FileCount 是清单要求的文件总数。
	FileCount int `json:"fileCount"`
	// SnapshotHash 是按清单顺序对路径/存在性/大小/mtime 计算的文件快照指纹。
	SnapshotHash string `json:"snapshotHash"`
	// VerifiedAtMs 是核验完成时间（Unix 毫秒）。
	VerifiedAtMs int64 `json:"verifiedAtMs"`
	// Status 为 ok / damaged / incomplete。
	Status string `json:"status"`
	// ProblemCount 是问题文件数量。
	ProblemCount int `json:"problemCount"`
	// ProblemFiles 保存前若干个问题文件相对路径，便于诊断（不进入 DTO）。
	ProblemFiles []string `json:"problemFiles,omitempty"`
	// LegacyClientJarBad 标记旧版 Fabric/Quilt 清单把客户端 JAR 放错目录，
	// 命中时必须继续显示 not_installed 以触发正确重装。
	LegacyClientJarBad bool `json:"legacyClientJarBad,omitempty"`
	// LastError 是清单读取/校验过程错误（不含敏感路径）。
	LastError string `json:"lastError,omitempty"`
}

// coreVerificationDiskFile 是缓存文件的落盘结构。
type coreVerificationDiskFile struct {
	SchemaVersion int                              `json:"schemaVersion"`
	Entries       map[string]CoreVerificationCache `json:"entries"`
}

// ensureVerificationMapsLocked 初始化缓存相关映射（调用方持有 s.mu）。
func (s *InstanceService) ensureVerificationMapsLocked() {
	if s.verificationCache == nil {
		s.verificationCache = make(map[string]CoreVerificationCache)
	}
	if s.verificationGenerations == nil {
		s.verificationGenerations = make(map[string]uint64)
	}
	if s.verificationInFlight == nil {
		s.verificationInFlight = make(map[string]bool)
	}
}

// coreVerificationFilePath 返回缓存文件绝对路径。
func (s *InstanceService) coreVerificationFilePath() string {
	return filepath.Join(s.root, "cache", "core-verification.json")
}

// loadCoreVerificationCacheLocked 在服务打开时载入持久化核验缓存。
func (s *InstanceService) loadCoreVerificationCacheLocked() {
	s.ensureVerificationMapsLocked()
	raw, err := os.ReadFile(s.coreVerificationFilePath())
	if err != nil {
		return
	}
	if len(raw) == 0 || len(raw) > 32<<20 {
		return
	}
	var disk coreVerificationDiskFile
	if jsonErr := json.Unmarshal(raw, &disk); jsonErr != nil {
		return
	}
	if disk.SchemaVersion != coreVerificationDiskSchema {
		return
	}
	for id, entry := range disk.Entries {
		if entry.InstanceID != id || strings.TrimSpace(entry.ManifestHash) == "" || entry.VerifiedAtMs <= 0 {
			continue
		}
		switch entry.Status {
		case coreVerificationOK, coreVerificationDamaged, coreVerificationIncomplete:
		default:
			continue
		}
		s.verificationCache[id] = entry
	}
}

// persistCoreVerificationCacheLocked 原子写入缓存文件（失败不影响业务）。
//
// 只在核验完成/主动失效时调用；列表命中快速路径不写盘。
func (s *InstanceService) persistCoreVerificationCacheLocked() {
	if strings.TrimSpace(s.root) == "" {
		return
	}
	disk := coreVerificationDiskFile{
		SchemaVersion: coreVerificationDiskSchema,
		Entries:       make(map[string]CoreVerificationCache, len(s.verificationCache)),
	}
	for id, entry := range s.verificationCache {
		disk.Entries[id] = entry
	}
	encoded, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return
	}
	target := s.coreVerificationFilePath()
	directory := filepath.Dir(target)
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return
	}
	temp, err := os.CreateTemp(directory, ".core-verification-*.json")
	if err != nil {
		return
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if _, err := temp.Write(encoded); err != nil {
		_ = temp.Close()
		return
	}
	if err := temp.Close(); err != nil {
		return
	}
	_ = os.Rename(tempPath, target)
}

// invalidateCoreVerificationLocked 主动失效某个实例的核验缓存。
//
// generation 递增使正在进行的后台核验结果作废；缓存条目删除后下一次列表
// 会重新触发后台核验（修复/重建/安装完成后的新核心需要重新核验）。
func (s *InstanceService) invalidateCoreVerificationLocked(instanceID string) {
	s.ensureVerificationMapsLocked()
	s.verificationGenerations[instanceID]++
	if _, exists := s.verificationCache[instanceID]; exists {
		delete(s.verificationCache, instanceID)
		s.persistCoreVerificationCacheLocked()
	}
}

// invalidateVerification 在持有 s.mu 之外主动失效某实例的核验缓存。
func (s *InstanceService) invalidateVerification(instanceID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.invalidateCoreVerificationLocked(instanceID)
}

// coreManifestFileInfo 快速定位实例核心的 manifest 并返回 stat 信息。
func (s *InstanceService) coreManifestFileInfo(coreRoot, versionID string) (string, os.FileInfo, bool) {
	versionDir, found, dirErr := artifact.ResolveVersionDir(coreRoot, versionID)
	if dirErr != nil || !found {
		return "", nil, false
	}
	relative := core.ManifestPath(versionDir, versionID)
	absolute, resolveErr := artifact.ResolveInsideRoot(coreRoot, relative)
	if resolveErr != nil {
		return "", nil, false
	}
	info, statErr := os.Stat(absolute)
	if statErr != nil || !info.Mode().IsRegular() {
		return absolute, nil, false
	}
	return absolute, info, true
}

// hashManifestBytes 计算 manifest 文件指纹。
func hashManifestBytes(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// withActualInstallState 用核心现状修正实例的安装状态（列表快速路径）。
//
// 只处理「清单说已安装」的实例：
//   - 版本目录/清单缺失：同步返回 not_installed（仅两次 stat，不遍历文件）；
//   - manifest 指纹命中且缓存新鲜：直接返回缓存状态，不访问数千文件；
//   - 缓存缺失/过期/manifest 变化：立即返回基本信息并后台核验。
func (s *InstanceService) withActualInstallState(item Instance) Instance {
	if item.InstallationState != "installed" {
		return item
	}
	versionID := strings.TrimSpace(item.VersionID)
	if versionID == "" {
		versionID = strings.TrimSpace(item.MCVersion)
	}
	if versionID == "" {
		return item
	}
	s.ensureVerificationMapsLocked()
	coreRoot := instanceCoreRootPackage(s.root, item.ID)

	// 清单不在时保留旧版共享核心的一次性迁移路径（低频，仅旧开发数据命中）。
	manifestPath, info, present := s.coreManifestFileInfo(coreRoot, versionID)
	if !present && !instanceCoreHasManifest(s.root, item.ID, versionID) && coreVersionInstalled(s.root, versionID) {
		if migrateErr := migrateLegacyInstanceCore(s.root, item.ID, versionID); migrateErr == nil {
			manifestPath, info, present = s.coreManifestFileInfo(coreRoot, versionID)
		}
	}
	if !present {
		s.invalidateCoreVerificationLocked(item.ID)
		item.InstallationState = "not_installed"
		item.InstallationProgress = 0
		item.VerificationStatus = ""
		item.VerificationInProgress = false
		item.VerificationCheckedAtMs = 0
		item.VerificationProblemCount = 0
		return item
	}

	entry, hasEntry := s.verificationCache[item.ID]
	if hasEntry && entry.VersionID != versionID {
		hasEntry = false
		delete(s.verificationCache, item.ID)
		s.persistCoreVerificationCacheLocked()
	}

	manifestHash := ""
	statUnchanged := hasEntry && entry.ManifestHash != "" &&
		entry.ManifestFileSize == info.Size() && entry.ManifestFileModNs == info.ModTime().UnixNano()
	if statUnchanged {
		manifestHash = entry.ManifestHash
	} else {
		raw, readErr := os.ReadFile(manifestPath)
		if readErr != nil {
			s.invalidateCoreVerificationLocked(item.ID)
			item.InstallationState = "damaged"
			item.VerificationStatus = coreVerificationDamaged
			item.VerificationCheckedAtMs = coreVerificationNow().UnixMilli()
			item.VerificationProblemCount = 1
			return item
		}
		manifestHash = hashManifestBytes(raw)
	}

	if hasEntry && entry.VersionID == versionID && entry.ManifestHash == manifestHash {
		// manifest 没变；stat 变化（如被 touch）只更新内存里的 stat，不写盘。
		if entry.ManifestFileSize != info.Size() || entry.ManifestFileModNs != info.ModTime().UnixNano() {
			entry.ManifestFileSize = info.Size()
			entry.ManifestFileModNs = info.ModTime().UnixNano()
			s.verificationCache[item.ID] = entry
		}
		now := coreVerificationNow()
		age := now.Sub(time.UnixMilli(entry.VerifiedAtMs))
		fresh := age >= 0 && age <= coreVerificationTTL
		if !fresh {
			s.startCoreVerificationLocked(item.ID, versionID)
		}
		return applyCoreVerificationEntry(item, entry, !fresh || s.verificationInFlight[item.ID])
	}

	// 首次/清单变化：不阻塞列表，登记后台核验。
	s.startCoreVerificationLocked(item.ID, versionID)
	item.VerificationStatus = coreVerificationUnknown
	item.VerificationInProgress = s.verificationInFlight[item.ID]
	item.VerificationCheckedAtMs = 0
	item.VerificationProblemCount = 0
	return item
}

// applyCoreVerificationEntry 把缓存结果映射为实例 DTO 的派生状态。
func applyCoreVerificationEntry(item Instance, entry CoreVerificationCache, inProgress bool) Instance {
	item.VerificationStatus = entry.Status
	item.VerificationInProgress = inProgress
	item.VerificationCheckedAtMs = entry.VerifiedAtMs
	item.VerificationProblemCount = entry.ProblemCount
	if entry.LegacyClientJarBad {
		item.InstallationState = "not_installed"
		item.InstallationProgress = 0
		return item
	}
	switch entry.Status {
	case coreVerificationOK:
		// 保持 installed。
	case coreVerificationIncomplete:
		item.InstallationState = "incomplete"
	case coreVerificationDamaged:
		item.InstallationState = "damaged"
	}
	return item
}

// startCoreVerificationLocked 登记并在后台运行一次核心核验。
//
// 同一实例同时只允许一个后台核验；调用方持有 s.mu。
func (s *InstanceService) startCoreVerificationLocked(instanceID, versionID string) {
	s.ensureVerificationMapsLocked()
	if s.closed || s.verificationInFlight[instanceID] {
		return
	}
	ctx := s.ctx
	if ctx == nil {
		return
	}
	s.verificationInFlight[instanceID] = true
	generation := s.verificationGenerations[instanceID]
	s.workers.Add(1)
	go s.runCoreVerification(ctx, instanceID, versionID, generation)
}

// runCoreVerification 在锁外完成扫描/校验，再回到锁内按 generation 决定是否入库。
func (s *InstanceService) runCoreVerification(ctx context.Context, instanceID, versionID string, generation uint64) {
	defer s.workers.Done()
	entry, ok := s.computeCoreVerification(ctx, instanceID, versionID)

	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.verificationInFlight, instanceID)
	if !ok || s.closed {
		return
	}
	if s.verificationGenerations[instanceID] != generation {
		// 核验期间发生了修复/重建/删除/重新安装：丢弃过期结果。
		return
	}
	s.ensureVerificationMapsLocked()
	s.verificationCache[instanceID] = entry
	s.persistCoreVerificationCacheLocked()
}

// computeCoreVerification 读取清单、扫描全部清单文件并生成缓存条目。
//
// 返回 ok=false 表示被 ctx 取消（结果不可用）。这是后台核验，只返回元数据，
// 不写入任何实例文件。
func (s *InstanceService) computeCoreVerification(ctx context.Context, instanceID, versionID string) (CoreVerificationCache, bool) {
	nowMs := coreVerificationNow().UnixMilli()
	entry := CoreVerificationCache{
		InstanceID:   instanceID,
		VersionID:    versionID,
		Status:       coreVerificationDamaged,
		VerifiedAtMs: nowMs,
	}
	coreRoot := instanceCoreRootPackage(s.root, instanceID)
	manifestPath, info, present := s.coreManifestFileInfo(coreRoot, versionID)
	if !present {
		entry.Status = coreVerificationIncomplete
		entry.ProblemCount = 1
		entry.LastError = "安装清单缺失"
		return entry, true
	}
	raw, readErr := os.ReadFile(manifestPath)
	if readErr != nil {
		entry.ProblemCount = 1
		entry.LastError = "无法读取安装清单"
		return entry, true
	}
	entry.ManifestHash = hashManifestBytes(raw)
	entry.ManifestFileSize = info.Size()
	entry.ManifestFileModNs = info.ModTime().UnixNano()

	manifest, found, manifestErr := core.ReadManifest(coreRoot, versionID)
	if manifestErr != nil || !found {
		entry.ProblemCount = 1
		entry.LastError = "安装清单无法解析"
		return entry, true
	}
	required := manifest.RequiredFiles()
	entry.FileCount = len(required)
	report, snapshot, verifyErr := verifyCoreWithSnapshot(ctx, coreRoot, manifest, core.VerifyFast)
	if verifyErr != nil {
		if ctx.Err() != nil {
			return CoreVerificationCache{}, false
		}
		entry.ProblemCount = 1
		entry.LastError = "核心文件校验失败"
		return entry, true
	}
	entry.SnapshotHash = snapshot
	problems := report.ProblemFiles()
	entry.ProblemCount = len(problems)
	if len(problems) > 20 {
		problems = problems[:20]
	}
	entry.ProblemFiles = append([]string(nil), problems...)
	switch {
	case report.Complete():
		entry.Status = coreVerificationOK
	case len(report.Missing) > 0:
		entry.Status = coreVerificationIncomplete
	default:
		entry.Status = coreVerificationDamaged
	}
	// 旧 Fabric/Quilt 清单把客户端 JAR 放错到加载器目录：继续显示未安装，
	// 让重装走正确的 versions/<mc>/<mc>.jar 布局。
	if manifest.LoaderKind != "" && manifest.LoaderKind != "vanilla" && manifest.LoaderVersion != "" {
		if versionChainDeclaresClientDownload(coreRoot, versionID) &&
			!manifestContainsInheritedClientJar(manifest, manifest.MCVersion) {
			entry.LegacyClientJarBad = true
		}
	}
	return entry, true
}

// storeCoreVerificationResultLocked 把一次显式（全量哈希）校验结果写入缓存。
//
// generation 由调用方在开始校验前捕获；若期间发生失效则不写入。
func (s *InstanceService) storeCoreVerificationResultLocked(instanceID, versionID string, generation uint64, entry CoreVerificationCache) {
	s.ensureVerificationMapsLocked()
	if s.verificationGenerations[instanceID] != generation {
		return
	}
	s.verificationCache[instanceID] = entry
	s.persistCoreVerificationCacheLocked()
}

// verificationEntryFromReport 把一次显式校验（VerifyFull）的结果转成缓存条目。
func (s *InstanceService) verificationEntryFromReport(instanceID, versionID string, manifest core.Manifest, report core.VerifyReport, snapshot string) (CoreVerificationCache, bool) {
	coreRoot := instanceCoreRootPackage(s.root, instanceID)
	entry := CoreVerificationCache{
		InstanceID:   instanceID,
		VersionID:    versionID,
		FileCount:    len(manifest.RequiredFiles()),
		SnapshotHash: snapshot,
		VerifiedAtMs: coreVerificationNow().UnixMilli(),
		ProblemCount: len(report.ProblemFiles()),
	}
	manifestPath, info, present := s.coreManifestFileInfo(coreRoot, versionID)
	if !present {
		return CoreVerificationCache{}, false
	}
	raw, readErr := os.ReadFile(manifestPath)
	if readErr != nil {
		return CoreVerificationCache{}, false
	}
	entry.ManifestHash = hashManifestBytes(raw)
	entry.ManifestFileSize = info.Size()
	entry.ManifestFileModNs = info.ModTime().UnixNano()
	problems := report.ProblemFiles()
	if len(problems) > 20 {
		problems = problems[:20]
	}
	entry.ProblemFiles = append([]string(nil), problems...)
	switch {
	case report.Complete():
		entry.Status = coreVerificationOK
	case len(report.Missing) > 0:
		entry.Status = coreVerificationIncomplete
	default:
		entry.Status = coreVerificationDamaged
	}
	if manifest.LoaderKind != "" && manifest.LoaderKind != "vanilla" && manifest.LoaderVersion != "" {
		if versionChainDeclaresClientDownload(coreRoot, versionID) &&
			!manifestContainsInheritedClientJar(manifest, manifest.MCVersion) {
			entry.LegacyClientJarBad = true
		}
	}
	return entry, true
}
