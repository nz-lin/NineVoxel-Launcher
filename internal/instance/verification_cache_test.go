package instance

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/core"
)

// 本文件覆盖「列表快速加载 + 核心完整性核验缓存」：
//   - 两个大 manifest 首次列表不被数万文件检查阻塞，后台核验完成后状态更新；
//   - 缓存命中/重启命中时不再逐文件遍历；
//   - mtime/size/manifest 变化会让缓存重新核验并如实更新状态；
//   - 安装/修复/重建/删除主动失效缓存；
//   - 实例 A 的后台核验不阻塞实例 B 的列表读取；
//   - 启动前严格校验不读取列表缓存。

// setupLargeCoreInstance 创建一个带真实 manifest 的大核心实例。
func setupLargeCoreInstance(t *testing.T, s *InstanceService, name string, fileCount int) (Instance, string, string) {
	t.Helper()
	item, err := s.CreateInstance(testConfig(name))
	if err != nil {
		t.Fatal(err)
	}
	versionID := item.MCVersion
	coreRoot := filepath.Join(s.root, "instances", item.ID, "core")
	versionRel := "versions/" + versionID + "/" + versionID + ".json"
	versionAbs := filepath.Join(coreRoot, filepath.FromSlash(versionRel))
	if err := os.MkdirAll(filepath.Dir(versionAbs), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(versionAbs, []byte(`{"id":"`+versionID+`","mainClass":"net.minecraft.client.main.Main"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	files := make([]core.ManifestFile, 0, fileCount+1)
	versionEntry, err := core.NewManifestFile(coreRoot, versionRel, core.GroupVersionJSON)
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, versionEntry)
	firstLibraryAbs := ""
	for index := 0; index < fileCount; index++ {
		rel := fmt.Sprintf("libraries/test/lib-%05d.jar", index)
		abs := filepath.Join(coreRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(fmt.Sprintf("library-%d", index)), 0o644); err != nil {
			t.Fatal(err)
		}
		entry, fileErr := core.NewManifestFile(coreRoot, rel, core.GroupLibrary)
		if fileErr != nil {
			t.Fatal(fileErr)
		}
		files = append(files, entry)
		if firstLibraryAbs == "" {
			firstLibraryAbs = abs
		}
	}
	manifest := core.Manifest{
		SchemaVersion: 2,
		Identity:      "test-identity-" + versionID,
		VersionID:     versionID,
		VersionDir:    "versions/" + versionID,
		LoaderKind:    "vanilla",
		MCVersion:     versionID,
		InstalledAtMs: 1000,
		Files:         files,
	}
	if err := core.WriteManifest(coreRoot, manifest); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	stored, getErr := s.getLocked(item.ID)
	if getErr != nil {
		s.mu.Unlock()
		t.Fatal(getErr)
	}
	stored.VersionID = versionID
	stored.InstallationState = "installed"
	stored.InstallationProgress = 1
	if err := s.saveLocked(stored); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	return stored, coreRoot, firstLibraryAbs
}

// waitForVerification 轮询列表直到实例后台核验完成并满足断言条件。
func waitForVerification(t *testing.T, s *InstanceService, instanceID string, timeout time.Duration, condition func(Instance) bool) Instance {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last Instance
	for time.Now().Before(deadline) {
		list, err := s.ListInstances()
		if err != nil {
			t.Fatalf("ListInstances: %v", err)
		}
		for _, item := range list.Items {
			if item.ID != instanceID {
				continue
			}
			last = item
			if !item.VerificationInProgress && item.VerificationStatus != "" && item.VerificationStatus != coreVerificationUnknown && condition(item) {
				return item
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待核验超时，最后状态：%+v", last)
	return Instance{}
}

// cacheEntryOf 读取内存中的核验缓存条目。
func cacheEntryOf(t *testing.T, s *InstanceService, instanceID string) (CoreVerificationCache, bool) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.verificationCache[instanceID]
	return entry, ok
}

// TestListInstancesLargeFirstLoadReturnsBeforeBackgroundVerify 验证首次加载
// 不等待完整核验：两个大核心的列表立即返回基本信息，后台核验结束后更新状态。
func TestListInstancesLargeFirstLoadReturnsBeforeBackgroundVerify(t *testing.T) {
	s := testService(t)
	first, _, _ := setupLargeCoreInstance(t, s, "大核心一", 1800)
	second, _, _ := setupLargeCoreInstance(t, s, "大核心二", 1600)

	originalVerify := verifyCoreWithSnapshot
	gate := make(chan struct{})
	var calls int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		atomic.AddInt32(&calls, 1)
		select {
		case <-gate:
		case <-ctx.Done():
			return core.VerifyReport{}, "", ctx.Err()
		}
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	listCh := make(chan struct {
		list List
		err  error
	}, 1)
	started := time.Now()
	go func() {
		list, err := s.ListInstances()
		listCh <- struct {
			list List
			err  error
		}{list, err}
	}()
	var firstList List
	select {
	case result := <-listCh:
		if result.err != nil {
			t.Fatal(result.err)
		}
		firstList = result.list
	case <-time.After(2 * time.Second):
		t.Fatal("ListInstances 等待后台核验，阻塞了首页")
	}
	firstElapsed := time.Since(started)
	if len(firstList.Items) != 2 {
		t.Fatalf("实例数量 = %d，期望 2", len(firstList.Items))
	}
	for _, item := range firstList.Items {
		if item.InstallationState != "installed" {
			t.Fatalf("首次列表应保留已安装基本信息：%+v", item)
		}
		if !item.VerificationInProgress {
			t.Fatalf("首次列表应标记后台核验进行中：%+v", item)
		}
		if item.Name == "" || item.Icon == "" || item.MCVersion == "" || item.Loader == "" || item.ID == "" {
			t.Fatalf("首次列表缺少基本信息：%+v", item)
		}
		if item.ID != first.ID && item.ID != second.ID {
			t.Fatalf("出现未知实例：%+v", item)
		}
	}
	close(gate)

	for _, id := range []string{first.ID, second.ID} {
		final := waitForVerification(t, s, id, 30*time.Second, func(item Instance) bool {
			return item.VerificationStatus == coreVerificationOK && item.InstallationState == "installed"
		})
		if final.VerificationProblemCount != 0 || final.VerificationCheckedAtMs <= 0 {
			t.Fatalf("后台核验完成状态异常：%+v", final)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 2 {
		t.Fatalf("后台核验次数 = %d，期望每个实例一次共 2", got)
	}
	if firstElapsed > 700*time.Millisecond {
		t.Logf("首次列表在后台核验被阻塞时耗时 %s（含测试调度）", firstElapsed)
	}
}

// TestListInstancesCacheHitSkipsFileTraversal 验证缓存命中（包括重启后）不逐文件遍历。
func TestListInstancesCacheHitSkipsFileTraversal(t *testing.T) {
	s := testService(t)
	item, _, _ := setupLargeCoreInstance(t, s, "缓存命中", 900)

	originalVerify := verifyCoreWithSnapshot
	var calls int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		atomic.AddInt32(&calls, 1)
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("首次核验次数 = %d，期望 1", got)
	}
	entry, ok := cacheEntryOf(t, s, item.ID)
	if !ok {
		t.Fatal("核验后应写入缓存")
	}
	if entry.ManifestHash == "" || entry.SnapshotHash == "" || entry.FileCount != 901 || entry.VerifiedAtMs <= 0 || entry.Status != coreVerificationOK {
		t.Fatalf("缓存字段不完整：%+v", entry)
	}

	// 连续多次列表：缓存命中，不触发任何文件遍历。
	for round := 0; round < 5; round++ {
		list, err := s.ListInstances()
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Items) != 1 || list.Items[0].VerificationStatus != coreVerificationOK || list.Items[0].VerificationInProgress {
			t.Fatalf("第 %d 次列表状态异常：%+v", round+1, list.Items)
		}
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("缓存命中后仍执行了核验：调用次数 = %d", got)
	}
	// 切换实例同样走 listLocked 快速路径：不得重新遍历数千文件。
	switchStarted := time.Now()
	if _, err := s.SelectInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(switchStarted); elapsed > time.Second {
		t.Fatalf("切换实例耗时 %s，缓存命中仍出现明显阻塞", elapsed)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("切换实例触发了核验：调用次数 = %d", got)
	}

	// 模拟重启：新服务实例从 <root>/cache 载入持久化缓存，仍应直接命中。
	// 后台缓存写盘是合并延迟的；等待本轮合并落盘后再模拟另一个进程打开。
	deadline := time.Now().Add(2 * time.Second)
	for {
		raw, readErr := os.ReadFile(filepath.Join(s.root, "cache", "core-verification.json"))
		if readErr == nil && strings.Contains(string(raw), item.ID) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("等待合并后的核验缓存落盘超时")
		}
		time.Sleep(10 * time.Millisecond)
	}
	reopened := &InstanceService{root: s.root}
	t.Cleanup(func() { _ = reopened.ServiceShutdown() })
	list, err := reopened.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || list.Items[0].VerificationStatus != coreVerificationOK || list.Items[0].VerificationInProgress {
		t.Fatalf("重启后列表未命中持久化缓存：%+v", list.Items)
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("重启后缓存命中仍触发了核验：调用次数 = %d", got)
	}
}

// TestStaleVerificationSnapshotDoesNotResurrectInvalidatedEntry 验证延迟落盘
// 与主动失效并发时，较早捕获的快照不能覆盖已删除的缓存条目。
func TestStaleVerificationSnapshotDoesNotResurrectInvalidatedEntry(t *testing.T) {
	s := testService(t)
	const staleID = "inst-stale-snapshot"
	s.mu.Lock()
	s.ensureVerificationMapsLocked()
	staleEntry := CoreVerificationCache{InstanceID: staleID, Status: coreVerificationOK, VerifiedAtMs: 1}
	s.verificationCache[staleID] = staleEntry
	s.persistCoreVerificationCacheLocked()
	staleRevision := atomic.LoadUint64(&s.verificationCacheRevision)
	staleDisk := coreVerificationDiskFile{
		SchemaVersion: coreVerificationDiskSchema,
		Entries:       map[string]CoreVerificationCache{staleID: staleEntry},
	}
	delete(s.verificationCache, staleID)
	s.persistCoreVerificationCacheLocked()
	s.mu.Unlock()

	// 模拟一个已捕获旧快照的后台计时器，在新一轮持久化完成之后才提交。
	s.persistVerificationSnapshot(s.root, staleDisk, staleRevision)
	raw, err := os.ReadFile(filepath.Join(s.root, "cache", "core-verification.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), staleID) {
		t.Fatalf("过期快照复活了已失效的核验缓存：%s", raw)
	}
}

// TestDebouncedCacheFlushHandlesFiredCallbackRestart 复现计时器已触发但回调
// 尚在等待全局锁时再次登记的情况：旧回调只能退出，不能与新回调重复 Done
// 或共同写盘。最终文件必须是新快照。
func TestDebouncedCacheFlushHandlesFiredCallbackRestart(t *testing.T) {
	s := testService(t)
	const id = "inst-debounce"
	s.mu.Lock()
	s.ensureVerificationMapsLocked()
	oldEntry := CoreVerificationCache{InstanceID: id, VersionID: "old", Status: coreVerificationOK, VerifiedAtMs: 1}
	s.verificationCache[id] = oldEntry
	s.scheduleCoreVerificationPersistLocked()
	// 持有 s.mu 直到第一个计时器触发并卡在回调入口。
	time.Sleep(verificationCacheDebounce + 80*time.Millisecond)
	latest := oldEntry
	latest.VersionID, latest.VerifiedAtMs = "new", 2
	s.verificationCache[id] = latest
	s.scheduleCoreVerificationPersistLocked()
	s.mu.Unlock()

	s.workers.Wait()
	raw, err := os.ReadFile(filepath.Join(s.root, "cache", "core-verification.json"))
	if err != nil {
		t.Fatal(err)
	}
	var disk coreVerificationDiskFile
	if err := json.Unmarshal(raw, &disk); err != nil {
		t.Fatal(err)
	}
	if entry := disk.Entries[id]; entry.VersionID != "new" || entry.VerifiedAtMs != 2 {
		t.Fatalf("延迟落盘不是最新快照：%+v", entry)
	}
}

// triggerStaleVerification 把 TTL 临时设为极小值，让下一次列表触发后台核验，
// 然后恢复 TTL 以便后续轮询能命中新缓存。
func triggerStaleVerification(t *testing.T, s *InstanceService) {
	t.Helper()
	originalTTL := coreVerificationTTL
	coreVerificationTTL = time.Nanosecond
	t.Cleanup(func() { coreVerificationTTL = originalTTL })
	time.Sleep(2 * time.Millisecond)
	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || !list.Items[0].VerificationInProgress {
		t.Fatalf("缓存过期后下一次列表应触发后台核验：%+v", list.Items)
	}
	coreVerificationTTL = originalTTL
}

// TestVerificationCacheInvalidatesOnMtimeAndSizeChange 验证文件 mtime/size 变化
// 会在下一次核验时被快照指纹发现并更新缓存/状态。
func TestVerificationCacheInvalidatesOnMtimeAndSizeChange(t *testing.T) {
	s := testService(t)
	item, _, libraryAbs := setupLargeCoreInstance(t, s, "文件变化", 40)
	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})
	before, _ := cacheEntryOf(t, s, item.ID)

	// 仅修改 mtime：状态仍完整，但快照指纹必须变化，说明重新核验了。
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(libraryAbs, future, future); err != nil {
		t.Fatal(err)
	}
	triggerStaleVerification(t, s)
	afterMtime := waitForVerification(t, s, item.ID, 5*time.Second, func(candidate Instance) bool {
		entry, ok := cacheEntryOf(t, s, item.ID)
		return ok && entry.VerifiedAtMs > before.VerifiedAtMs && entry.SnapshotHash != before.SnapshotHash
	})
	if afterMtime.VerificationStatus != coreVerificationOK || afterMtime.InstallationState != "installed" {
		t.Fatalf("仅 mtime 变化不应判定损坏：%+v", afterMtime)
	}
	mtimeEntry, _ := cacheEntryOf(t, s, item.ID)

	// 大小变化：必须判定为 damaged，列表不能继续显示已安装。
	info, err := os.Stat(libraryAbs)
	if err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(libraryAbs, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("tampered")); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	_ = info
	triggerStaleVerification(t, s)
	damaged := waitForVerification(t, s, item.ID, 5*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationDamaged
	})
	if damaged.InstallationState != "damaged" {
		t.Fatalf("大小不符时列表状态应为 damaged，实际 %+v", damaged)
	}
	if damaged.VerificationProblemCount != 1 {
		t.Fatalf("问题文件数 = %d，期望 1", damaged.VerificationProblemCount)
	}
	damagedEntry, _ := cacheEntryOf(t, s, item.ID)
	if damagedEntry.SnapshotHash == mtimeEntry.SnapshotHash {
		t.Fatal("大小变化后快照指纹应变化")
	}
	if damagedEntry.Status != coreVerificationDamaged || damagedEntry.ProblemCount != 1 {
		t.Fatalf("缓存未记录 damaged：%+v", damagedEntry)
	}
	// 损坏状态在新鲜期内也走快速路径（缓存命中，不重复遍历）。
	originalVerify := verifyCoreWithSnapshot
	var calls int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		atomic.AddInt32(&calls, 1)
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })
	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if list.Items[0].VerificationStatus != coreVerificationDamaged || list.Items[0].InstallationState != "damaged" {
		t.Fatalf("缓存命中未保持 damaged：%+v", list.Items[0])
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("damaged 缓存新鲜期内不应再次遍历，实际调用 %d 次", calls)
	}
}

// TestVerificationCacheInvalidatesOnManifestChange 验证 manifest 内容变化使
// manifest 指纹失配并触发重新核验。
func TestVerificationCacheInvalidatesOnManifestChange(t *testing.T) {
	s := testService(t)
	item, coreRoot, _ := setupLargeCoreInstance(t, s, "清单变化", 20)
	verified := waitForVerification(t, s, item.ID, 5*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})
	before, _ := cacheEntryOf(t, s, item.ID)

	// 仅 touch manifest（内容不变）：stat 变化但哈希一致，应命中缓存，不重新遍历。
	manifestPath, info, present := s.coreManifestFileInfo(coreRoot, verified.VersionID)
	if !present {
		t.Fatal("找不到实例 manifest")
	}
	future := time.Now().Add(2 * time.Hour)
	if err := os.Chtimes(manifestPath, future, future); err != nil {
		t.Fatal(err)
	}
	originalVerify := verifyCoreWithSnapshot
	var calls int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		atomic.AddInt32(&calls, 1)
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })
	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(&calls) != 0 {
		t.Fatalf("manifest 内容未变不应重新核验，实际 %d 次", calls)
	}
	_ = info

	// 内容变化：追加一个额外条目（仍指向存在的版本 JSON），manifest 指纹应失配并重新核验。
	manifest, found, readErr := core.ReadManifest(coreRoot, verified.VersionID)
	if readErr != nil || !found {
		t.Fatalf("读取 manifest 失败：%v", readErr)
	}
	manifest.InstalledAtMs++
	if err := core.WriteManifest(coreRoot, manifest); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListInstances()
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || !list.Items[0].VerificationInProgress {
		t.Fatalf("manifest 变化后列表应触发后台核验：%+v", list.Items)
	}
	waitForVerification(t, s, item.ID, 5*time.Second, func(candidate Instance) bool {
		entry, ok := cacheEntryOf(t, s, item.ID)
		return candidate.VerificationStatus == coreVerificationOK && ok && entry.ManifestHash != before.ManifestHash
	})
	after, _ := cacheEntryOf(t, s, item.ID)
	if after.ManifestHash == before.ManifestHash || after.VerifiedAtMs <= before.VerifiedAtMs {
		t.Fatalf("manifest 变化后缓存未刷新：before=%+v after=%+v", before, after)
	}
	if atomic.LoadInt32(&calls) < 1 {
		t.Fatal("manifest 变化后应重新执行核验")
	}
}

// TestVerificationCacheInvalidatedByInstallRepairRebuildDelete 验证安装、修复、
// 重建、删除后主动失效对应实例缓存（不影响其他实例）。
func TestVerificationCacheInvalidatedByInstallRepairRebuildDelete(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, _ := setupLargeCoreInstance(t, s, "操作失效", 16)
	other, _, _ := setupLargeCoreInstance(t, s, "另一实例", 8)
	for _, id := range []string{item.ID, other.ID} {
		waitForVerification(t, s, id, 20*time.Second, func(candidate Instance) bool {
			return candidate.VerificationStatus == coreVerificationOK
		})
	}
	if otherBefore, ok := cacheEntryOf(t, s, other.ID); !ok || otherBefore.Status != coreVerificationOK {
		t.Fatalf("另一实例缓存未建立：%+v", otherBefore)
	}

	// 安装完成：缓存被主动失效。
	s.mu.Lock()
	s.installer = func(context.Context, Instance) error { return nil }
	s.mu.Unlock()
	if _, err := s.InstallInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	s.workers.Wait()
	if _, exists := cacheEntryOf(t, s, item.ID); exists {
		t.Fatal("安装后核验缓存应失效")
	}
	if _, ok := cacheEntryOf(t, s, other.ID); !ok {
		t.Fatal("安装一个实例不应影响其他实例缓存")
	}
	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})

	// 修复（健康核心也走修复入口）：缓存被主动失效并重新核验。
	if _, err := s.RepairInstanceForUser(RepairInstanceRequest{InstanceID: item.ID}); err != nil {
		t.Fatalf("RepairInstanceForUser: %v", err)
	}
	if _, exists := cacheEntryOf(t, s, item.ID); exists {
		t.Fatal("修复后核验缓存应失效")
	}
	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})

	// 重建：成功后缓存再次被主动失效并可在后台重新核验。
	if _, err := s.RebuildInstanceCore(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatalf("RebuildInstanceCore: %v", err)
	}
	if _, exists := cacheEntryOf(t, s, item.ID); exists {
		t.Fatal("重建后核验缓存应失效")
	}
	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})

	// 删除：缓存条目及落盘记录都被清理，另一实例不受影响。
	if _, err := s.DeleteInstance(IDRequest{InstanceID: item.ID}); err != nil {
		t.Fatal(err)
	}
	if _, exists := cacheEntryOf(t, s, item.ID); exists {
		t.Fatal("删除后核验缓存应移除")
	}
	raw, err := os.ReadFile(filepath.Join(s.root, "cache", "core-verification.json"))
	if err == nil && strings.Contains(string(raw), item.ID) {
		t.Fatalf("删除后落盘缓存仍包含实例：%s", item.ID)
	}
	if _, ok := cacheEntryOf(t, s, other.ID); !ok {
		t.Fatal("删除一个实例不应移除其他实例缓存")
	}
}

// TestInstanceAVerificationDoesNotBlockInstanceBList 验证实例 A 的后台核验
// 卡住时，实例 B 的基本列表读取仍快速返回且能独立完成核验。
func TestInstanceAVerificationDoesNotBlockInstanceBList(t *testing.T) {
	s := testService(t)
	instanceA, coreRootA, _ := setupLargeCoreInstance(t, s, "实例A", 1200)
	instanceB, _, _ := setupLargeCoreInstance(t, s, "实例B", 80)
	normalizedA := filepath.Clean(coreRootA)

	originalVerify := verifyCoreWithSnapshot
	gate := make(chan struct{})
	var blocked, passed int32
	verifyCoreWithSnapshot = func(ctx context.Context, root string, manifest core.Manifest, level core.VerifyLevel) (core.VerifyReport, string, error) {
		if filepath.Clean(root) == normalizedA {
			atomic.AddInt32(&blocked, 1)
			select {
			case <-gate:
			case <-ctx.Done():
				return core.VerifyReport{}, "", ctx.Err()
			}
		} else {
			atomic.AddInt32(&passed, 1)
		}
		return originalVerify(ctx, root, manifest, level)
	}
	t.Cleanup(func() { verifyCoreWithSnapshot = originalVerify })

	// 首次列表：两者都立即返回，A 的后台核验被卡住。
	if _, err := s.ListInstances(); err != nil {
		t.Fatal(err)
	}
	// 轮询直到 B 完成，期间 A 一直被阻塞。
	deadline := time.Now().Add(3 * time.Second)
	bDone := false
	for time.Now().Before(deadline) {
		started := time.Now()
		list, err := s.ListInstances()
		if err != nil {
			t.Fatal(err)
		}
		if time.Since(started) > 500*time.Millisecond {
			t.Fatalf("实例 A 核验阻塞了列表读取：%s", time.Since(started))
		}
		for _, candidate := range list.Items {
			if candidate.ID == instanceB.ID && candidate.VerificationStatus == coreVerificationOK && !candidate.VerificationInProgress {
				bDone = true
			}
			if candidate.ID == instanceA.ID && candidate.VerificationStatus == coreVerificationOK {
				t.Fatalf("A 仍被阻塞时不应显示核验完成：%+v", candidate)
			}
		}
		if bDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !bDone {
		t.Fatal("实例 A 被阻塞时实例 B 未能完成核验")
	}
	if atomic.LoadInt32(&blocked) != 1 {
		t.Fatalf("实例 A 核验次数 = %d，期望 1", blocked)
	}
	if atomic.LoadInt32(&passed) != 1 {
		t.Fatalf("实例 B 核验次数 = %d，期望 1", passed)
	}
	close(gate)
	waitForVerification(t, s, instanceA.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})
}

// TestLaunchStrictCheckIgnoresListCache 验证列表缓存显示完整时，启动前解析
// 仍同步逐文件校验清单，发现缺文件/大小不符立即判定不可启动。
func TestLaunchStrictCheckIgnoresListCache(t *testing.T) {
	s := testService(t)
	redirectLaunchDataRoot(t, s)
	item, _, libraryAbs := setupLargeCoreInstance(t, s, "启动前严格校验", 30)
	waitForVerification(t, s, item.ID, 20*time.Second, func(candidate Instance) bool {
		return candidate.VerificationStatus == coreVerificationOK
	})
	// 缓存显示完整且处于新鲜期。
	config, err := ResolveLaunchConfig(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !config.Installed {
		t.Fatal("完整核心应可启动")
	}

	// 修改文件大小，列表缓存仍是 ok（尚未过期/未重新核验），启动前检查必须失败。
	file, err := os.OpenFile(libraryAbs, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write([]byte("x")); err != nil {
		file.Close()
		t.Fatal(err)
	}
	file.Close()
	cachedEntry, ok := cacheEntryOf(t, s, item.ID)
	if !ok || cachedEntry.Status != coreVerificationOK {
		t.Fatalf("测试前提：列表缓存仍应为 ok：%+v", cachedEntry)
	}
	config, err = ResolveLaunchConfig(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if config.Installed {
		t.Fatal("启动前严格校验被列表缓存跳过：大小已变化的实例仍被视为可启动")
	}

	// 缺失文件同样必须被发现。
	if err := os.Remove(libraryAbs); err != nil {
		t.Fatal(err)
	}
	config, err = ResolveLaunchConfig(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if config.Installed {
		t.Fatal("启动前严格校验未发现缺失的核心文件")
	}
}
