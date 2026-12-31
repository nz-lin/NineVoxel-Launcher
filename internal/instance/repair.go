package instance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/version"
)

// 本文件实现核心资源修复：按清单比对实际文件，只补齐缺失或损坏的部分。
//
// 与「重新安装」的区别：重装会重新下载全部产物并重跑加载器安装器（几十秒
// 到几分钟）；修复只处理有问题的文件，通常只有几个 MB。
//
// 修复的边界（哪些能修、哪些只能重装）取决于产物来源：
//
//	资源对象  → 按资源索引重新下载（哈希寻址，必然可恢复）
//	依赖库    → 按版本 JSON 的下载元数据重新下载
//	原版 JAR  → 同上
//	natives   → 从对应的 native 压缩包重新解压到实例目录
//	版本 JSON → 按版本清单重新获取
//	安装器产物 → **只能重装**：它由加载器的 processor 生成，没有独立下载源
//
// natives 从清单 schema v2 起属于实例目录，不再登记在核心清单里，因此它的
// 缺失不会被清单校验发现：修复流程单独检查实例 natives 目录并整体重新解压。

// RepairReport 是一次修复的结果。
type RepairReport struct {
	// VersionID 是被修复的版本。
	VersionID string `json:"versionId"`
	// Checked 是校验的文件数量。
	Checked int `json:"checked"`
	// Repaired 是本次成功恢复的文件数量。
	Repaired int `json:"repaired"`
	// Failed 是无法恢复的文件数量。
	Failed int `json:"failed"`
	// NeedsReinstall 表示问题超出修复能力，必须重装。
	NeedsReinstall bool `json:"needsReinstall"`
	// Reason 是 NeedsReinstall 时的可读原因。
	Reason string `json:"reason,omitempty"`
}

// repairInstance 修复某个实例依赖的核心版本。
//
// 参数 instanceID 为实例标识；progress 可选，用于上报阶段。
func (s *instanceBackend) repairInstance(ctx context.Context, instanceID string, progress func(string, float64)) (RepairReport, error) {
	// 修复是独立操作：只更新修复进度回调/任务表，绝不能改写安装状态里的
	// installationProgress 与 installTaskId（否则完成后的 1 会回退成 0.7）。
	return s.repairWithRunner(ctx, instanceID, progress, func(runCtx context.Context, runID string, plan download.TransferPlan, base, span float64) error {
		return repairDownloadRunner(s, runCtx, runID, plan, base, span)
	})
}

var repairDownloadRunner = func(s *instanceBackend, ctx context.Context, id string, plan download.TransferPlan, base, span float64) error {
	return s.runRepairPlan(ctx, id, plan, base, span)
}

// repairWithRunner 是可测试的修复实现。
//
// 参数 runPlan 为下载执行器：生产用 s.runPlan，测试注入假实现，
// 这样可以在不联网的前提下验证「挑出哪些条目」与「结果如何判定」。
func (s *instanceBackend) repairWithRunner(ctx context.Context, instanceID string, progress func(string, float64), runPlan func(context.Context, string, download.TransferPlan, float64, float64) error) (RepairReport, error) {
	config, err := ResolveLaunchConfig(instanceID)
	if err != nil {
		return RepairReport{}, err
	}
	versionID := strings.TrimSpace(config.MCVersion)
	if versionID == "" {
		return RepairReport{}, errors.New("实例未记录启动版本，无法修复")
	}
	report := RepairReport{VersionID: versionID}

	// 加锁：修复与安装、删除互斥，否则可能边删边补。
	unlock := s.coreInstallLock("repair:" + instanceID)
	defer unlock()

	// 修复只作用于当前实例自己的 core。首次校验前确保实例 core 已按缓存
	// 清单物化（兼容旧共享核心数据）。
	if ensureErr := s.ensureInstanceCoreMaterialized(instanceID, versionID); ensureErr != nil {
		report.NeedsReinstall = true
		report.Reason = "该版本缺少安装清单，请重新安装"
		return report, nil
	}
	coreRoot, coreErr := s.instanceCoreRootFor(instanceID)
	if coreErr != nil {
		return report, coreErr
	}
	if migrated, migrateErr := upgradeLegacyNeoForgeRuntime(s.root, instanceID, versionID); migrateErr != nil {
		return report, migrateErr
	} else if migrated {
		report.Repaired++
	}

	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil || !found {
		// 没有清单就无法知道该有什么：按「需要重装」处理，
		// 而不是盲目重下一份全量。
		report.NeedsReinstall = true
		report.Reason = "该版本缺少安装清单，请重新安装"
		return report, nil
	}
	// 旧 Forge 清单可能把 install_profile 中的父版本运行库误标为安装期素材，
	// 因而 manifest 本身没有那条路径。声明扫描发现缺库时明确要求重装，
	// 防止空修复成功，也避免把用户的 mods/saves 纳入任何清理操作。
	kind := loader.Kind(manifest.LoaderKind)
	if (kind == loader.KindForge || kind == loader.KindNeoForge) && !manifestCoversRuntimeLibraries(coreRoot, manifest) {
		report.NeedsReinstall = true
		report.Reason = "安装清单缺少运行库，请重新安装加载器"
		return report, nil
	}
	if repaired, legacyErr := s.repairLegacyFMLSupport(ctx, instanceID, manifest, coreRoot, versionID, runPlan); legacyErr != nil {
		return report, legacyErr
	} else {
		report.Repaired += repaired
	}

	verify, verifyErr := core.VerifyManifest(coreRoot, manifest, core.VerifyFull)
	if verifyErr != nil {
		report.NeedsReinstall = true
		report.Reason = "安装清单损坏，请重新安装"
		return report, nil
	}
	report.Checked = verify.Checked

	nativesDeclared := s.versionDeclaresNatives(versionID)
	nativesReady := !nativesDeclared || s.nativesReady(instanceID)
	if verify.Complete() && nativesReady {
		// 核心完整时仍检查 pre-1.6 的实例级 resources 派生目录；它不在
		// 核心清单内，但缺失/损坏时可以从已校验核心重新同步。
		copied, syncErr := s.syncMapToResources(instanceID, versionID)
		if syncErr != nil {
			return report, syncErr
		}
		report.Repaired += copied
		return report, nil
	}

	// 判定可修复性：安装器产物与版本 JSON 没有独立下载源。
	if !verify.Complete() {
		if reason, blocked := unrecoverableReason(manifest, verify.ProblemFiles()); blocked {
			report.NeedsReinstall = true
			report.Reason = reason
			return report, nil
		}
	}

	if progress != nil {
		progress("正在重建下载计划", 0.05)
	}
	// 下载计划按**原版版本**构建：加载器版本的依赖库没有独立的官方安装计划，
	// 但它们的原生库与资源都来自原版版本。加载器专有库缺失时会留在最终校验里，
	// 如实报告需要重装。
	prepared, prepErr := s.prepareForRepair(repairBaseVersion(manifest, versionID))
	if prepErr != nil {
		return report, fmt.Errorf("无法解析该版本的下载信息：%w", prepErr)
	}

	problems := make(map[string]struct{}, len(verify.ProblemFiles()))
	for _, path := range verify.ProblemFiles() {
		problems[path] = struct{}{}
	}

	// 只下载有问题的条目：其余条目已经完整，重复下载没有收益。
	pending := make([]download.PlanItem, 0, len(problems))
	for _, item := range prepared.Plan.Items {
		if _, broken := problems[item.TargetRelPath]; broken {
			pending = append(pending, item)
		}
	}
	// 旧清单可能漏记了 natives 压缩包（1.18.2 及以下 Fabric/Quilt 的安装合并
	// 缺陷）。先补齐这些压缩包并登记到清单，下面的解压步骤才能拿到真实来源。
	nativesArchivesRepaired, manifestChanged, archiveErr := s.ensureNativesArchives(
		ctx, instanceID, coreRoot, &manifest, prepared, runPlan)
	if archiveErr != nil {
		// 缺少 native 压缩包又没有下载来源：如实要求重装，而不是留给启动阶段报错。
		report.NeedsReinstall = true
		report.Reason = archiveErr.Error()
		return report, nil
	}
	report.Repaired += nativesArchivesRepaired
	if len(pending) > 0 {
		if progress != nil {
			progress("正在恢复文件", 0.2)
		}
		plan := download.TransferPlan{
			VersionID: versionID,
			PlanHash:  prepared.Plan.PlanHash + "-repair",
			Items:     pending,
		}
		if runErr := runPlan(ctx, instanceID, plan, 0.2, 0.5); runErr != nil {
			return report, runErr
		}
		// 下载落在数据根缓存；把本次恢复的条目复制进实例自己的 core。
		for _, item := range pending {
			if copyErr := core.CopyFile(s.root, coreRoot, item.TargetRelPath); copyErr != nil {
				return report, fmt.Errorf("无法写入实例核心：%w", copyErr)
			}
		}
		report.Repaired += len(pending)
	}

	// 资源对象：交给资源展开流程，它会跳过仍然有效的对象，只补缺失与损坏。
	// 旧式 virtual 派生文件也在这一步重建：它们不在 prepared.Plan 中，而是
	// 由核心对象按索引重新组装后复制回实例核心。
	legacyVirtualProblems := manifest.Assets != nil && anyPathIn(problems, "assets/virtual/")
	if manifest.Assets != nil && (anyPathIn(problems, assetsPrefix) || legacyVirtualProblems) {
		if progress != nil {
			progress("正在恢复游戏资源", 0.7)
		}
		index, indexErr := download.LoadAssetIndex(s.root, manifest.Assets.IndexID)
		if indexErr != nil {
			return report, fmt.Errorf("无法读取资源索引：%w", indexErr)
		}
		expansion, expandErr := download.ExpandAssetObjects(s.root, index, download.AssetExpandOptions{VerifyExisting: true})
		if expandErr != nil {
			return report, fmt.Errorf("无法展开资源清单：%w", expandErr)
		}
		if len(expansion.Items) > 0 {
			assets := download.TransferPlan{
				VersionID: versionID,
				PlanHash:  prepared.Plan.PlanHash + "-repair-assets",
				Items:     expansion.Items,
			}
			if runErr := runPlan(ctx, instanceID, assets, 0.7, 0.2); runErr != nil {
				return report, runErr
			}
			for path := range problems {
				if strings.HasPrefix(path, assetsPrefix) {
					if copyErr := core.CopyFile(s.root, coreRoot, path); copyErr != nil {
						return report, fmt.Errorf("无法写入实例核心资源：%w", copyErr)
					}
				}
			}
			report.Repaired += len(expansion.Items)
		}
		if index.Virtual || index.MapToResources {
			if _, assembleErr := assembleLegacyAssetsAt(s.root, index); assembleErr != nil {
				return report, assembleErr
			}
			for _, file := range manifest.Files {
				if !strings.HasPrefix(file.Path, "assets/virtual/") {
					continue
				}
				if _, broken := problems[file.Path]; !broken {
					continue
				}
				if copyErr := core.CopyFile(s.root, coreRoot, file.Path); copyErr != nil {
					return report, fmt.Errorf("无法写入实例核心旧式资源：%w", copyErr)
				}
				report.Repaired++
			}
		}
	}

	// natives：解压产物无法单独下载，从对应压缩包整体重新解压到实例目录。
	// 这一步很便宜（本地 IO），不需要先判断哪个文件缺失。
	if nativesDeclared && !nativesReady && len(prepared.Files) > 0 {
		if progress != nil {
			progress("正在重新解压原生产物", 0.9)
		}
		nativesDir, pathErr := s.nativesDir(instanceID)
		if pathErr != nil {
			return report, pathErr
		}
		for _, file := range prepared.Files {
			if !file.Extract {
				continue
			}
			source, sourceErr := managedPath(s.root, file.Source)
			if sourceErr != nil {
				return report, sourceErr
			}
			if extractErr := extractNatives(ctx, source, nativesDir, file.Exclude); extractErr != nil {
				return report, extractErr
			}
			report.Repaired++
		}
	}

	if verify.Complete() {
		// 只补了 natives，核心文件没有变化，不需要重写清单。
		if manifestChanged {
			if writeErr := core.WriteManifest(coreRoot, manifest); writeErr != nil {
				return report, writeErr
			}
		}
		if progress != nil {
			progress("修复完成", 1)
		}
		return report, nil
	}

	// 重新校验：修复后仍不完整则如实报告，不谎报成功。
	finalVerify, finalErr := core.VerifyManifest(coreRoot, manifest, core.VerifyFull)
	if finalErr != nil {
		return report, finalErr
	}
	report.Failed = len(finalVerify.ProblemFiles())
	if report.Failed > 0 {
		report.NeedsReinstall = true
		report.Reason = "部分文件无法恢复，请重新安装"
		return report, nil
	}
	// 核心已恢复完整；重新同步 pre-1.6 的实例资源目录。
	copied, syncErr := s.syncMapToResources(instanceID, versionID)
	if syncErr != nil {
		return report, syncErr
	}
	report.Repaired += copied

	// 修复成功后重写清单：文件内容已变化，旧哈希不再有效。
	if writeErr := s.writeCoreManifest(
		loader.Kind(manifest.LoaderKind),
		manifest.MCVersion,
		manifest.LoaderVersion,
		versionID,
		artifactsFromManifest(manifest),
	); writeErr != nil {
		// 清单写失败不影响已修复的文件，但下次仍会判定为不完整。
		return report, writeErr
	}
	// 数据根清单只是下载缓存的记录；实例 core 的清单才是运行期真相源。
	refreshed, refreshedFound, refreshedErr := core.ReadManifest(s.root, versionID)
	if refreshedErr != nil || !refreshedFound {
		return report, errors.New("修复后的安装清单无法读取")
	}
	if writeErr := core.WriteManifest(coreRoot, refreshed); writeErr != nil {
		return report, writeErr
	}
	_ = core.CopyIndex(s.root, coreRoot)

	if progress != nil {
		progress("修复完成", 1)
	}
	return report, nil
}

// ensureNativesArchives 确保 prepared 中每个需要解压的 native 压缩包在下载缓存
// 与实例核心中都存在，并把这些压缩包补记进核心清单。
//
// 返回值依次为本次新增/复制的压缩包数量、清单是否变化、错误。只读取清单中缺失
// 的压缩包，不触碰其它文件；没有下载来源时返回错误，由调用方转为 NeedsReinstall。
func (s *instanceBackend) ensureNativesArchives(
	ctx context.Context,
	instanceID string,
	coreRoot string,
	manifest *core.Manifest,
	prepared version.Installation,
	runPlan func(context.Context, string, download.TransferPlan, float64, float64) error,
) (int, bool, error) {
	if manifest == nil || len(prepared.Files) == 0 {
		return 0, false, nil
	}
	planByPath := make(map[string]download.PlanItem, len(prepared.Plan.Items))
	for _, item := range prepared.Plan.Items {
		planByPath[item.TargetRelPath] = item
	}
	listed := make(map[string]struct{}, len(manifest.Files))
	for _, file := range manifest.Files {
		listed[file.Path] = struct{}{}
	}
	missingDownloads := make([]download.PlanItem, 0, len(prepared.Files))
	seenMissing := make(map[string]struct{}, len(prepared.Files))
	for _, file := range prepared.Files {
		if !file.Extract {
			continue
		}
		source, pathErr := managedPath(s.root, file.Source)
		if pathErr != nil {
			return 0, false, pathErr
		}
		if info, statErr := os.Stat(source); statErr == nil && info.Mode().IsRegular() && info.Size() > 0 {
			continue
		}
		item, ok := planByPath[file.Source]
		if !ok {
			return 0, false, fmt.Errorf("缺少 native 压缩包且没有下载来源：%s", filepath.Base(file.Source))
		}
		if _, exists := seenMissing[file.Source]; exists {
			continue
		}
		seenMissing[file.Source] = struct{}{}
		missingDownloads = append(missingDownloads, item)
	}
	if len(missingDownloads) > 0 {
		plan := download.TransferPlan{
			VersionID: prepared.Plan.VersionID,
			PlanHash:  prepared.Plan.PlanHash + "-natives",
			Items:     missingDownloads,
		}
		if runErr := runPlan(ctx, instanceID, plan, 0.7, 0.15); runErr != nil {
			return 0, false, runErr
		}
	}
	repaired := 0
	changed := false
	for _, file := range prepared.Files {
		if !file.Extract {
			continue
		}
		source, pathErr := managedPath(s.root, file.Source)
		if pathErr != nil {
			return repaired, changed, pathErr
		}
		info, statErr := os.Stat(source)
		if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			return repaired, changed, fmt.Errorf("native 压缩包不可用：%s", filepath.Base(file.Source))
		}
		coreFile, pathErr := managedPath(coreRoot, file.Source)
		if pathErr != nil {
			return repaired, changed, pathErr
		}
		if _, statErr := os.Stat(coreFile); statErr != nil {
			if copyErr := core.CopyFile(s.root, coreRoot, file.Source); copyErr != nil {
				return repaired, changed, copyErr
			}
			repaired++
		}
		if _, exists := listed[file.Source]; !exists {
			entry, entryErr := core.NewManifestFile(coreRoot, file.Source, core.GroupLibrary)
			if entryErr != nil {
				return repaired, changed, entryErr
			}
			manifest.Files = append(manifest.Files, entry)
			listed[file.Source] = struct{}{}
			changed = true
		}
	}
	return repaired, changed, nil
}

// repairBaseVersion 返回构建下载计划时使用的原版版本。
//
// 加载器版本没有独立的官方安装计划，但它继承的原版版本有：原生库、客户端
// JAR 与资源都随原版安装。缺失的加载器专有库无法从这里恢复，会留在最终校验里。
func repairBaseVersion(manifest core.Manifest, versionID string) string {
	if strings.TrimSpace(manifest.MCVersion) != "" {
		return manifest.MCVersion
	}
	return versionID
}

// unrecoverableReason 判断问题文件是否超出修复能力。
//
// 返回原因与是否阻断。阻断项必须在下载前判定：否则会先白白下载一批文件，
// 最后仍然要求用户重装。
func unrecoverableReason(manifest core.Manifest, problems []string) (string, bool) {
	if len(problems) == 0 {
		return "", false
	}
	blocked := make(map[string]struct{}, 8)
	for _, file := range manifest.Files {
		if file.Group == core.GroupProcessor || file.Group == core.GroupVersionJSON {
			blocked[file.Path] = struct{}{}
		}
	}
	for _, path := range problems {
		if _, isBlocked := blocked[path]; isBlocked {
			return "加载器产物或版本元数据损坏，无法单独修复，请重新安装", true
		}
	}
	return "", false
}

// anyPathIn 判断问题集合里是否有以指定前缀开头的路径。
func anyPathIn(problems map[string]struct{}, prefix string) bool {
	for path := range problems {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// assetsPrefix 返回资源对象目录前缀。
//
// 资源对象路径固定为 `assets/objects/<前两位>/<哈希>`，与索引标识无关，
// 因此不需要从清单里取。
const assetsPrefix = "assets/objects/"

// artifactsFromManifest 从旧清单还原安装产物，供重写清单使用。
//
// 修复不改变「有哪些产物」，只是让它们重新变得完整，因此直接沿用旧清单的
// 分组与路径即可；大小与哈希由 writeCoreManifest 重新计算。
func artifactsFromManifest(manifest core.Manifest) installArtifacts {
	artifacts := installArtifacts{}
	for _, file := range manifest.Files {
		switch file.Group {
		case core.GroupVersionJSON:
			// 版本 JSON 由 writeCoreManifest 按版本链重新收集，不重复塞进下载产物。
		case core.GroupProcessor:
			artifacts.ProcessorOutputs = append(artifacts.ProcessorOutputs, file.Path)
		default:
			// 保留 client / library 分类由 buildCoreManifest 按路径重新判定。
			artifacts.Downloaded = append(artifacts.Downloaded, file.Path)
		}
	}
	if manifest.Assets != nil {
		artifacts.AssetIndex = manifest.Assets.Index.Path
		for _, object := range manifest.Assets.Objects {
			artifacts.AssetObjects = append(artifacts.AssetObjects, object.Path)
		}
	}
	return artifacts
}

// prepareForRepairHook 是测试替换点：不设置时走注入的版本服务解析安装信息。
var prepareForRepairHook func(string) (version.Installation, error)

// prepareForRepair 提供版本安装信息（版本服务经组合根注入）。
func (s *instanceBackend) prepareForRepair(versionID string) (version.Installation, error) {
	if prepareForRepairHook != nil {
		return prepareForRepairHook(versionID)
	}
	return s.prepareInstallation(versionID)
}
