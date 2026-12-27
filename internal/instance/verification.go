package instance

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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
//   - 正式启动优先执行一次同步核验，不依赖本缓存，其结果供后续列表读取。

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

type coreVerificationRun struct {
	cancel context.CancelFunc
	done   chan struct{}
}

// 后台核验的全局并发上限。列表刷新可能同时发现数百个过期实例；此前每个实例
// 立即起 goroutine 做数千次 Lstat，会把重试后的普通刷新放大成全机 CPU 风暴。
// 两个 worker 足以后台补齐缓存，又不会抢走交互/安装所需资源。
const verificationMaxConcurrent = 2

// verificationCacheDebounce 合并后台核验完成的缓存落盘。
const verificationCacheDebounce = 250 * time.Millisecond

type coreVerificationTask struct {
	ctx        context.Context
	instanceID string
	versionID  string
	generation uint64
	run        *coreVerificationRun
}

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
		s.verificationInFlight = make(map[string]*coreVerificationRun)
	}
	if s.verificationGates == nil {
		s.verificationGates = make(map[string]chan struct{})
	}
	if s.verificationLaunchActive == nil {
		s.verificationLaunchActive = make(map[string]int)
	}
	if s.verificationPriority == nil {
		s.verificationPriority = make(map[string]bool)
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
	disk := coreVerificationDiskFile{
		SchemaVersion: coreVerificationDiskSchema,
		Entries:       make(map[string]CoreVerificationCache, len(s.verificationCache)),
	}
	for id, entry := range s.verificationCache {
		disk.Entries[id] = entry
	}
	revision := atomic.AddUint64(&s.verificationCacheRevision, 1)
	s.persistVerificationSnapshot(s.root, disk, revision)
}

// persistVerificationSnapshot 串行提交缓存快照；只有修订号仍是最新才写盘。
// 这样较早捕获的延迟快照不会覆盖后来主动失效或显式校验的结果。
func (s *InstanceService) persistVerificationSnapshot(root string, disk coreVerificationDiskFile, revision uint64) {
	s.verificationPersistMu.Lock()
	defer s.verificationPersistMu.Unlock()
	if atomic.LoadUint64(&s.verificationCacheRevision) != revision {
		return
	}
	writeCoreVerificationCache(root, disk)
}

// writeCoreVerificationCache 在锁外写快照。root 为空表示数据根不可用。
func writeCoreVerificationCache(root string, disk coreVerificationDiskFile) {
	if strings.TrimSpace(root) == "" {
		return
	}
	encoded, err := json.MarshalIndent(disk, "", "  ")
	if err != nil {
		return
	}
	target := filepath.Join(root, "cache", "core-verification.json")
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

// scheduleCoreVerificationPersistLocked 延迟合并后台核验结果的缓存写盘。
//
// 每完成一个实例就重写整个缓存会制造数百次写文件，而且旧实现是在 s.mu 内完成。
// 这里仅首次登记一个延迟任务；后续完成只重置计时，由计时器在锁外取快照写盘。
func (s *InstanceService) scheduleCoreVerificationPersistLocked() {
	atomic.AddUint64(&s.verificationCacheRevision, 1)
	if timer := s.verificationCacheFlushTimer; timer != nil && timer.Stop() {
		// Stop 成功说明旧回调尚未运行，可以继续使用同一个计时器和同一次
		// workers 计数，只需重置触发时间。
		timer.Reset(verificationCacheDebounce)
		return
	}
	// 没有计时器，或旧计时器已经触发、回调正在等待 s.mu：创建新 token 和
	// 新计时器。旧回调稍后仍会执行，但会发现 token 不匹配而只归还一次计数。
	s.verificationCacheFlushToken++
	token := s.verificationCacheFlushToken
	s.workers.Add(1)
	s.verificationCacheFlushTimer = time.AfterFunc(verificationCacheDebounce, func() {
		defer s.workers.Done()
		s.mu.Lock()
		if s.verificationCacheFlushToken != token {
			s.mu.Unlock()
			return
		}
		s.verificationCacheFlushTimer = nil
		root := s.root
		disk := coreVerificationDiskFile{
			SchemaVersion: coreVerificationDiskSchema,
			Entries:       make(map[string]CoreVerificationCache, len(s.verificationCache)),
		}
		for id, entry := range s.verificationCache {
			disk.Entries[id] = entry
		}
		revision := atomic.LoadUint64(&s.verificationCacheRevision)
		s.mu.Unlock()
		s.persistVerificationSnapshot(root, disk, revision)
	})
}

// invalidateCoreVerificationLocked 主动失效某个实例的核验缓存。
//
// generation 递增使正在进行的后台核验结果作废；缓存条目删除后下一次列表
// 会重新触发后台核验（修复/重建/安装完成后的新核心需要重新核验）。
func (s *InstanceService) invalidateCoreVerificationLocked(instanceID string) {
	s.ensureVerificationMapsLocked()
	s.verificationGenerations[instanceID]++
	if run := s.verificationInFlight[instanceID]; run != nil {
		run.cancel()
		if s.removeQueuedCoreVerification(run) {
			delete(s.verificationInFlight, instanceID)
			close(run.done)
		}
	}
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
			s.scheduleCoreVerificationPersistLocked()
		}
		now := coreVerificationNow()
		age := now.Sub(time.UnixMilli(entry.VerifiedAtMs))
		fresh := age >= 0 && age <= coreVerificationTTL
		if !fresh {
			s.startCoreVerificationLocked(item.ID, versionID, s.verificationPriority[item.ID])
		}
		return applyCoreVerificationEntry(item, entry,
			!fresh || s.verificationInFlight[item.ID] != nil || s.verificationLaunchActive[item.ID] > 0)
	}

	// 首次/清单变化：不阻塞列表，登记后台核验。
	s.startCoreVerificationLocked(item.ID, versionID, s.verificationPriority[item.ID])
	item.VerificationStatus = coreVerificationUnknown
	item.VerificationInProgress = s.verificationInFlight[item.ID] != nil || s.verificationLaunchActive[item.ID] > 0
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
func (s *InstanceService) startCoreVerificationLocked(instanceID, versionID string, priority bool) {
	s.ensureVerificationMapsLocked()
	if s.closed || s.verificationLaunchActive[instanceID] > 0 || s.verificationInFlight[instanceID] != nil {
		return
	}
	ctx := s.ctx
	if ctx == nil {
		return
	}
	verifyCtx, cancel := context.WithCancel(ctx)
	run := &coreVerificationRun{cancel: cancel, done: make(chan struct{})}
	s.verificationInFlight[instanceID] = run
	generation := s.verificationGenerations[instanceID]
	delete(s.verificationPriority, instanceID)
	s.enqueueCoreVerification(&coreVerificationTask{
		ctx: verifyCtx, instanceID: instanceID, versionID: versionID, generation: generation, run: run,
	}, priority)
}

// enqueueCoreVerification 把任务放入全局有界队列；高优先级供刚重试的实例使用。
func (s *InstanceService) enqueueCoreVerification(task *coreVerificationTask, priority bool) {
	s.verificationMu.Lock()
	defer s.verificationMu.Unlock()
	if priority {
		s.verificationHigh = append(s.verificationHigh, task)
	} else {
		s.verificationLow = append(s.verificationLow, task)
	}
	if s.verificationBatch == 0 {
		s.dispatchCoreVerificationLocked()
	}
}

// beginCoreVerificationBatch/endCoreVerificationBatch 在一次列表收集期间暂缓派发，
// 让高优先级目标可以先进入队列。调用方持有 s.mu，调度锁只在短临界区内获取。
func (s *InstanceService) beginCoreVerificationBatch() {
	s.verificationMu.Lock()
	s.verificationBatch++
	s.verificationMu.Unlock()
}

func (s *InstanceService) endCoreVerificationBatch() {
	s.verificationMu.Lock()
	if s.verificationBatch > 0 {
		s.verificationBatch--
	}
	if s.verificationBatch == 0 {
		s.dispatchCoreVerificationLocked()
	}
	s.verificationMu.Unlock()
}

func (s *InstanceService) dispatchCoreVerificationLocked() {
	if s.verificationBatch > 0 {
		return
	}
	if s.ctx != nil && s.ctx.Err() != nil {
		s.discardQueuedCoreVerificationLocked()
		return
	}
	for s.verificationActive < verificationMaxConcurrent && (len(s.verificationHigh) > 0 || len(s.verificationLow) > 0) {
		var task *coreVerificationTask
		if len(s.verificationHigh) > 0 {
			task = s.verificationHigh[0]
			s.verificationHigh = s.verificationHigh[1:]
		} else {
			task = s.verificationLow[0]
			s.verificationLow = s.verificationLow[1:]
		}
		s.verificationActive++
		s.workers.Add(1)
		go s.executeCoreVerification(task)
	}
}

func (s *InstanceService) executeCoreVerification(task *coreVerificationTask) {
	defer s.workers.Done()
	s.runCoreVerification(task.ctx, task.instanceID, task.versionID, task.generation, task.run)
	s.verificationMu.Lock()
	if s.verificationActive > 0 {
		s.verificationActive--
	}
	s.dispatchCoreVerificationLocked()
	s.verificationMu.Unlock()
}

func (s *InstanceService) discardQueuedCoreVerificationLocked() {
	for _, task := range append(s.verificationHigh, s.verificationLow...) {
		task.run.cancel()
		close(task.run.done)
	}
	s.verificationHigh = nil
	s.verificationLow = nil
}

// removeQueuedCoreVerification 移除尚未开始的核验；已开始的任务返回 false，
// 由 runCoreVerification 在正常退出时关闭 done。调用方持有 s.mu。
func (s *InstanceService) removeQueuedCoreVerification(run *coreVerificationRun) bool {
	s.verificationMu.Lock()
	defer s.verificationMu.Unlock()
	remove := func(queue []*coreVerificationTask) ([]*coreVerificationTask, bool) {
		for index, task := range queue {
			if task.run == run {
				return append(queue[:index], queue[index+1:]...), true
			}
		}
		return queue, false
	}
	var removed bool
	s.verificationHigh, removed = remove(s.verificationHigh)
	if !removed {
		s.verificationLow, removed = remove(s.verificationLow)
	}
	return removed
}

// runCoreVerification 在锁外完成扫描/校验，再回到锁内按 generation 决定是否入库。
func (s *InstanceService) runCoreVerification(ctx context.Context, instanceID, versionID string, generation uint64, run *coreVerificationRun) {
	defer close(run.done)
	defer run.cancel()
	gate := s.verificationGate(instanceID)
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		s.mu.Lock()
		if s.verificationInFlight[instanceID] == run {
			delete(s.verificationInFlight, instanceID)
		}
		s.mu.Unlock()
		return
	}
	var entry CoreVerificationCache
	var ok bool
	if ctx.Err() == nil {
		entry, ok = s.computeCoreVerification(ctx, instanceID, versionID)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.verificationInFlight[instanceID] == run {
		delete(s.verificationInFlight, instanceID)
	}
	if !ok || s.closed || ctx.Err() != nil {
		return
	}
	if s.verificationGenerations[instanceID] != generation {
		// 核验期间发生了修复/重建/删除/重新安装：丢弃过期结果。
		return
	}
	s.ensureVerificationMapsLocked()
	s.verificationCache[instanceID] = entry
	s.scheduleCoreVerificationPersistLocked()
}

func (s *InstanceService) verificationGate(instanceID string) chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureVerificationMapsLocked()
	gate := s.verificationGates[instanceID]
	if gate == nil {
		gate = make(chan struct{}, 1)
		s.verificationGates[instanceID] = gate
	}
	return gate
}

func (s *InstanceService) recordLaunchVerification(instanceID string, generation uint64, entry CoreVerificationCache) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.verificationGenerations[instanceID] != generation {
		return
	}
	s.verificationCache[instanceID] = entry
	s.persistCoreVerificationCacheLocked()
}

func (s *InstanceService) invalidateLaunchVerification(instanceID string, generation uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.verificationGenerations[instanceID] != generation {
		return
	}
	if _, exists := s.verificationCache[instanceID]; exists {
		delete(s.verificationCache, instanceID)
		s.persistCoreVerificationCacheLocked()
	}
}

func verifyCoreForLaunch(ctx context.Context, root, instanceID, versionID string) (bool, CoreVerificationCache, bool) {
	coreRoot := instanceCoreRootPackage(root, instanceID)
	versionDir, found, err := artifact.ResolveVersionDir(coreRoot, versionID)
	if err != nil || !found {
		return false, CoreVerificationCache{}, false
	}
	versionFile, err := artifact.ResolveInsideRoot(coreRoot, versionDir+"/"+versionID+".json")
	if err != nil {
		return false, CoreVerificationCache{}, false
	}
	if info, statErr := os.Stat(versionFile); statErr != nil || !info.Mode().IsRegular() {
		return false, CoreVerificationCache{}, false
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil || !found {
		return false, CoreVerificationCache{}, false
	}
	report, snapshot, verifyErr := verifyCoreWithSnapshot(ctx, coreRoot, manifest, core.VerifyFast)
	if verifyErr != nil {
		return false, CoreVerificationCache{}, false
	}
	service := &InstanceService{root: root}
	entry, ok := service.verificationEntryFromReport(instanceID, versionID, manifest, report, snapshot)
	return report.Complete(), entry, ok
}

type coreLaunchVerification struct {
	ctx        context.Context
	service    *InstanceService
	generation uint64
	release    func()
}

// prioritizeCoreVerification 暂停同实例后台核验，待其取消后独占核验门闩。
func prioritizeCoreVerification(root, instanceID string) (*coreLaunchVerification, bool) {
	withoutGate := &coreLaunchVerification{ctx: context.Background(), release: func() {}}
	service := defaultInstanceService
	if service == nil {
		return withoutGate, true
	}
	service.mu.Lock()
	if service.root != root {
		service.mu.Unlock()
		return withoutGate, true
	}
	if service.closed {
		service.mu.Unlock()
		return nil, false
	}
	ctx := service.ctx
	if ctx == nil {
		// 尚未打开服务就不会有后台核验；不必为此初始化数据库。
		service.mu.Unlock()
		return withoutGate, true
	}
	service.ensureVerificationMapsLocked()
	service.verificationLaunchActive[instanceID]++
	// 关闭服务先取消 ctx，再在锁外等待后台与正式核验一起退出。
	service.workers.Add(1)
	service.verificationGenerations[instanceID]++
	generation := service.verificationGenerations[instanceID]
	run := service.verificationInFlight[instanceID]
	if run != nil {
		run.cancel()
	}
	gate := service.verificationGates[instanceID]
	if gate == nil {
		gate = make(chan struct{}, 1)
		service.verificationGates[instanceID] = gate
	}
	service.mu.Unlock()
	unreserve := func() {
		service.mu.Lock()
		service.verificationLaunchActive[instanceID]--
		if service.verificationLaunchActive[instanceID] == 0 {
			delete(service.verificationLaunchActive, instanceID)
		}
		service.mu.Unlock()
		service.workers.Done()
	}
	if run != nil {
		select {
		case <-run.done:
		case <-ctx.Done():
			unreserve()
			return nil, false
		}
	}
	select {
	case gate <- struct{}{}:
	case <-ctx.Done():
		unreserve()
		return nil, false
	}
	release := func() { <-gate; unreserve() }
	if ctx.Err() != nil {
		release()
		return nil, false
	}
	return &coreLaunchVerification{ctx: ctx, service: service, generation: generation, release: release}, true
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
