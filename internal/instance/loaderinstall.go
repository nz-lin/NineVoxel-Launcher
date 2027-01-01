package instance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/logging"
	"example.com/ninevoxel/launcher/internal/version"
)

func loaderLog(event, message string, attrs map[string]string) {
	logging.Default.WithComponent("instance").Info(message, logging.Fields{Event: event, Attributes: attrs})
}

var (
	ensureLoaderProfile    = loader.EnsureProfile
	prepareLoaderInstaller = loader.PrepareInstaller

	// 以下注入点便于测试替换：安装编排涉及网络与子进程，
	// 单元测试需要在不联网、不起 JVM 的前提下验证顺序与错误处理。
	planForgeInstall      = loader.PlanForgeInstall
	processorJarPlan      = loader.ProcessorJarPlan
	loaderLibraryPlan     = loader.LoaderLibraryPlan
	writeForgeVersionJSON = loader.WriteVersionJSON
	processorJarPaths     = loader.ProcessorJarPaths
	runForgeProcessors    = loader.RunForgeProcessors
	cleanupForgeInstall   = loader.CleanupTempDir

	// prepareInstallerBaseVersion / runInstallerBaseInstall 便于测试替换原版下载，
	// 让旧版 Forge 的安装编排可以在不联网、不写真实数据根的临时目录里验证。
	prepareInstallerBaseVersionHook func(string) (version.Installation, error)
	runInstallerBaseInstall         = func(s *instanceBackend, ctx context.Context, item Instance, prepared version.Installation, maxProgress float64) (installArtifacts, error) {
		return s.installPreparedRange(ctx, item, prepared, s.runPlan, maxProgress)
	}

	// runLoaderInstallPlan 执行安装期的下载计划。
	//
	// 抽成变量是因为它需要走全局下载队列（绑定真实数据根），
	// 而集成测试要在临时目录里跑完整安装流程。
	runLoaderInstallPlan = func(s *instanceBackend, ctx context.Context, id string, plan download.TransferPlan, base, span float64) error {
		return s.runPlan(ctx, id, plan, base, span)
	}
)

// prepareInstallerBaseVersion 解析原版基础版本的安装信息。
//
// 测试可用包级钩子 prepareInstallerBaseVersionHook 替换原版下载，让旧版 Forge 的
// 安装编排可以在不联网、不写真实数据根的临时目录里验证。
func (s *instanceBackend) prepareInstallerBaseVersion(versionID string) (version.Installation, error) {
	if hook := prepareInstallerBaseVersionHook; hook != nil {
		return hook(versionID)
	}
	return s.prepareInstallation(versionID)
}

// resolveInstallJava 解析加载器安装器使用的 Java 路径。
//
// 与启动使用同一优先级（实例运行时 → 实例路径 → 全局路径 → 按 MC 版本自动匹配），
// 解析器由组合根经 Deps.InstallJava 注入；未注入时返回明确错误。
// Java 16 的安装器要求由 runtime.ResolveRuntimeExecutableForInstaller 允许
// 使用更高的兼容 Java；游戏启动仍按版本声明严格匹配。
func (s *instanceBackend) resolveInstallJava(customPath, customRuntimeID, mcVersion string) (string, error) {
	if s.installJava == nil {
		return "", errors.New("尚未配置安装器 Java 解析器")
	}
	return s.installJava(customPath, customRuntimeID, mcVersion)
}

func (s *instanceBackend) installProfileLoader(ctx context.Context, item Instance, kind loader.Kind) error {
	if err := s.reportInstallationStage(item.ID, installResolvingLoader, 0, 0, 0); err != nil {
		return err
	}
	loaderLog("instance.loader.metadata.start", "读取加载器元数据", map[string]string{
		"instanceId": item.ID, "loader": string(kind), "mcVersion": item.MCVersion, "loaderVersion": item.LoaderVersion,
	})
	versionID, appErr := ensureLoaderProfile(ctx, kind, item.MCVersion, item.LoaderVersion, s.ensureMinecraftMetadata, s.sourceSelector())
	if appErr != nil {
		loaderLog("instance.loader.metadata.failed", "读取加载器元数据失败", map[string]string{"instanceId": item.ID})
		return appErr
	}
	loaderLog("instance.loader.metadata.completed", "加载器元数据已就绪", map[string]string{
		"instanceId": item.ID, "versionId": versionID,
	})
	if err := s.installWithManifest(ctx, kind, item.MCVersion, item.LoaderVersion, versionID, func() (installArtifacts, error) {
		return s.installPreparedVersion(ctx, item, versionID, 1)
	}); err != nil {
		return err
	}
	if err := s.setResolvedVersionID(item.ID, versionID); err != nil {
		return err
	}
	s.removeObsoleteLoaderVersion(item, versionID)
	return nil
}

// installInstallerLoader 安装 Forge / NeoForge。
//
// 流程（顺序不可调整）：
//  1. 下载原版：processor 需要原版 jar 作为输入；
//  2. 下载官方安装器（已通过 SHA-1 校验）；
//  3. 解析安装器里的 install_profile.json 与 version.json，得到安装计划；
//  4. 下载 processor 依赖与加载器依赖库；
//  5. 写入版本描述；
//  6. 按序执行 processor 并校验产出；
//  7. 写核心清单（唯一安装成功判据）。
//
// 为什么自己编排 processor 而不执行官方安装器的 main class：
// `--installClient` 是上游可能移除的入口，而 processor jar 是安装器自带、
// 由官方维护的产物。编排它们不改变「加载器产物由官方代码生成」这一前提，
// 只是不再依赖那个命令行入口。
func (s *instanceBackend) installInstallerLoader(ctx context.Context, item Instance, kind loader.Kind) error {
	loaderLog("instance.loader.metadata.start", "解析 Minecraft 基础版本元数据", map[string]string{
		"instanceId": item.ID, "loader": string(kind), "mcVersion": item.MCVersion, "loaderVersion": item.LoaderVersion,
	})
	prepared, err := s.prepareInstallerBaseVersion(item.MCVersion)
	if err != nil {
		return fmt.Errorf("解析 Minecraft 基础版本失败：%w", err)
	}
	if err := s.reportInstallationStage(item.ID, installResolvingLoader, 0, 0, 0); err != nil {
		return err
	}
	installer, appErr := prepareLoaderInstaller(ctx, kind, item.MCVersion, item.LoaderVersion, s.sourceSelector())
	if appErr != nil {
		return appErr
	}
	loaderLog("instance.loader.metadata.completed", "安装器与基础版本元数据已就绪", map[string]string{
		"instanceId": item.ID, "loader": string(kind),
	})

	// 原版下载占前 55%：它通常是最大的一块（客户端 jar + 资源对象）。
	artifacts, installErr := runInstallerBaseInstall(s, ctx, item, prepared, 0.55)
	if installErr != nil {
		return installErr
	}
	if err := s.reportInstallationStage(item.ID, installDownloadingInstaller, 0.55, 0, 0); err != nil {
		return err
	}
	if err := runLoaderInstallPlan(s, ctx, item.ID, installer.Plan, 0.55, 0.05); err != nil {
		return err
	}
	// 刻意不把安装器缓存记入 artifacts.Downloaded。
	//
	// 清单的语义是「运行这个版本必需的文件」；安装器只在安装期用一次，
	// 记进清单会让重建永久保留它，也会让「修复」去重新下载一个运行期
	// 根本用不到的文件。

	if err := s.reportInstallationStage(item.ID, installParsingInstaller, 0.60, 0, 0); err != nil {
		return err
	}
	vanillaJar, jarErr := vanillaClientJarPath(s.root, item.MCVersion)
	if jarErr != nil {
		return jarErr
	}
	plan, planErr := planForgeInstall(ctx, kind, s.root, installer.InstallerPath, vanillaJar, s.sourceSelector())
	if planErr != nil {
		loaderLog("instance.loader.processor_plan.failed", "生成 processor 安装计划失败", map[string]string{
			"instanceId": item.ID, "loader": string(kind),
		})
		return planErr
	}
	defer cleanupForgeInstall(plan)
	loaderLog("instance.loader.processor_plan.completed", "processor 安装计划已生成", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
		"processors": fmt.Sprintf("%d", len(plan.Processors)), "processorJars": fmt.Sprintf("%d", len(plan.ProcessorJars)),
		"libraries": fmt.Sprintf("%d", len(plan.Libraries)),
	})
	// 旧版 Forge（install + versionInfo）与 1.12.2 内嵌 Maven 格式都没有
	// processor，不需要 Java，也不运行任何安装器 JVM；只有带 processors 的
	// 格式才解析 Java。
	javaPath := ""
	if !plan.Legacy && len(plan.Processors) > 0 {
		javaPath, err = s.resolveInstallJava(item.CustomJavaPath, item.CustomJavaRuntimeID, item.MCVersion)
		if err != nil {
			return fmt.Errorf("无法为 %s 安装器准备 Java：%w", strings.ToUpper(string(kind)), err)
		}
	}

	if err := s.progress(item.ID, "", 0.62, 0); err != nil {
		return err
	}
	// processor 依赖：只有几十 KB 到几百 KB，先下载它们才能执行。
	if jarPlan := processorJarPlan(plan); len(jarPlan.Items) > 0 {
		if err := s.reportInstallationStage(item.ID, installDownloadingProcessors, 0.62, 0, 0); err != nil {
			return err
		}
		loaderLog("instance.loader.processor_downloads.start", "开始下载 processor 依赖", map[string]string{
			"instanceId": item.ID, "count": fmt.Sprintf("%d", len(jarPlan.Items)),
		})
		if err := runLoaderInstallPlan(s, ctx, item.ID, jarPlan, 0.62, 0.08); err != nil {
			loaderLog("instance.loader.processor_downloads.failed", "processor 依赖下载失败", map[string]string{"instanceId": item.ID})
			return err
		}
		loaderLog("instance.loader.processor_downloads.completed", "processor 依赖下载完成", map[string]string{
			"instanceId": item.ID, "count": fmt.Sprintf("%d", len(jarPlan.Items)),
		})
		if err := s.progress(item.ID, "", 0.70, 0); err != nil {
			return err
		}
	}
	// 加载器依赖库：几十 MB，是安装阶段的主要下载量。
	if libPlan := loaderLibraryPlan(plan); len(libPlan.Items) > 0 {
		if err := s.reportInstallationStage(item.ID, installDownloadingLibraries, 0.70, 0, 0); err != nil {
			return err
		}
		loaderLog("instance.loader.libraries.start", "开始下载加载器依赖库", map[string]string{
			"instanceId": item.ID, "count": fmt.Sprintf("%d", len(libPlan.Items)),
		})
		if err := runLoaderInstallPlan(s, ctx, item.ID, libPlan, 0.7, 0.15); err != nil {
			loaderLog("instance.loader.libraries.failed", "加载器依赖库下载失败", map[string]string{"instanceId": item.ID})
			return err
		}
		loaderLog("instance.loader.libraries.completed", "加载器依赖库下载完成", map[string]string{
			"instanceId": item.ID, "count": fmt.Sprintf("%d", len(libPlan.Items)),
		})
		if err := s.progress(item.ID, "", 0.85, 0); err != nil {
			return err
		}
	}
	if len(plan.GameLibraries) > 0 {
		if err := s.reportInstallationStage(item.ID, installDownloadingLegacyFML, 0.84, 0, 0); err != nil {
			return err
		}
		legacyPlan := download.TransferPlan{
			VersionID: plan.VersionID,
			PlanHash:  plan.VersionID + "-legacy-fml",
			Items:     legacyFMLPlanItems(plan.GameLibraries),
		}
		if err := runLoaderInstallPlan(s, ctx, item.ID, legacyPlan, 0.84, 0.04); err != nil {
			return fmt.Errorf("下载旧版 FML 兼容库失败：%w", err)
		}
		for _, library := range plan.GameLibraries {
			artifacts.Downloaded = append(artifacts.Downloaded, library.TargetRelPath)
		}
	}
	for _, library := range plan.Libraries {
		artifacts.Downloaded = append(artifacts.Downloaded, library.TargetRelPath)
	}
	// 旧版 Forge 的 universal jar 已由规划阶段从安装器安全解出并校验 SHA-1；
	// 它与依赖库一样是运行期必需文件，必须进入清单，否则物化/重建会漏掉加载器本体。
	artifacts.Downloaded = append(artifacts.Downloaded, plan.ExtractedArtifacts...)
	// 仅安装期使用的库不进清单：它们是 processor 的运行时素材，
	// 不在该版本的 classpath 上。记进清单会让重建永久保留用不到的文件。
	artifacts.Downloaded = excludePaths(artifacts.Downloaded, plan.InstallOnlyLibraries)

	preparationStage := installPreparingProcessors
	if plan.Legacy {
		preparationStage = installVerifying
	}
	if err := s.reportInstallationStage(item.ID, preparationStage, 0.85, 0, 0); err != nil {
		return err
	}
	if err := writeForgeVersionJSON(s.root, plan); err != nil {
		return err
	}
	loaderLog("instance.loader.processor_plan.version_json_written", "加载器版本 JSON 已写入缓存", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
	})
	if plan.Legacy || len(plan.Processors) == 0 {
		// 旧版/内嵌库安装器只依赖解出的加载器 jar 与官方库，不执行 processor。
		if err := s.progress(item.ID, "", 0.90, 0); err != nil {
			return err
		}
		loaderLog("instance.loader.legacy.completed", "旧版加载器文件已就绪，跳过 processor", map[string]string{
			"instanceId": item.ID, "versionId": plan.VersionID,
		})
	} else {
		jarPaths, pathsErr := processorJarPaths(s.root, plan)
		if pathsErr != nil {
			return pathsErr
		}
		if err := s.progress(item.ID, "", 0.86, 0); err != nil {
			return err
		}
		loaderLog("instance.loader.processor_execution.start", "开始执行 processor", map[string]string{
			"instanceId": item.ID, "versionId": plan.VersionID, "processors": fmt.Sprintf("%d", len(plan.Processors)),
		})
		processorProgress := func(index, total int, description string) {
			ratio := 0.0
			if total > 0 {
				ratio = float64(index) / float64(total)
			}
			// loader 的回调在处理或检查本步产出前发生；显示当前序号，不标为已完成。
			_ = s.reportInstallationStage(item.ID, installRunningProcessors, 0.86+0.08*ratio, index+1, total)
			loaderLog("instance.loader.processor_execution.progress", description, map[string]string{
				"instanceId": item.ID, "index": fmt.Sprintf("%d", index+1), "total": fmt.Sprintf("%d", total),
			})
		}
		if err := runForgeProcessors(ctx, javaPath, plan, jarPaths, processorProgress); err != nil {
			loaderLog("instance.loader.processor_execution.failed", "processor 执行失败", map[string]string{
				"instanceId": item.ID, "versionId": plan.VersionID,
			})
			return err
		}
		loaderLog("instance.loader.processor_execution.completed", "processor 执行完成", map[string]string{
			"instanceId": item.ID, "versionId": plan.VersionID,
		})
	}

	// processor 产出显式记入清单：它们没有下载源，扫描目录无法区分
	// 「本次生成」与「上次残留」。
	if err := s.reportInstallationStage(item.ID, installVerifying, 0.94, 0, 0); err != nil {
		return err
	}
	artifacts.ProcessorOutputs = append(artifacts.ProcessorOutputs, processorArtifacts(s.root, plan)...)

	// 清单是唯一的「安装成功」判据：写不出来就说明产物不完整。
	// 加载器版本以计划解析出的规范值为准（例如旧版 Forge 的 Maven 别名
	// 10.13.4.1614 归一化为 10.13.4.1614-1.7.10），清单身份必须与版本目录一致。
	resolvedLoaderVersion := strings.TrimSpace(plan.LoaderVersion)
	if resolvedLoaderVersion == "" {
		resolvedLoaderVersion = item.LoaderVersion
	}
	if err := s.writeCoreManifest(kind, item.MCVersion, resolvedLoaderVersion, plan.VersionID, artifacts); err != nil {
		loaderLog("instance.loader.output_verification.failed", "写入核心清单失败", map[string]string{"instanceId": item.ID})
		return err
	}
	loaderLog("instance.loader.output_verification.completed", "核心输出已校验并写入清单", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
	})
	loaderLog("instance.loader.core_materialization.start", "开始物化实例核心", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
	})
	if err := s.setResolvedLoaderVersionID(item.ID, plan.VersionID, resolvedLoaderVersion); err != nil {
		loaderLog("instance.loader.core_materialization.failed", "物化实例核心失败", map[string]string{
			"instanceId": item.ID, "versionId": plan.VersionID,
		})
		return err
	}
	loaderLog("instance.loader.core_materialization.completed", "实例核心物化完成", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
	})
	if err := s.progress(item.ID, "", 0.99, 0); err != nil {
		return err
	}
	s.removeObsoleteLoaderVersion(item, plan.VersionID)
	loaderLog("instance.loader.commit.completed", "加载器安装已提交", map[string]string{
		"instanceId": item.ID, "versionId": plan.VersionID,
	})
	return nil
}

// excludePaths 从 paths 中移除 excludes 里的条目，保持原顺序。
func excludePaths(paths, excludes []string) []string {
	if len(excludes) == 0 {
		return paths
	}
	drop := make(map[string]struct{}, len(excludes))
	for _, path := range excludes {
		drop[path] = struct{}{}
	}
	result := make([]string, 0, len(paths))
	for _, path := range paths {
		if _, skip := drop[path]; skip {
			continue
		}
		result = append(result, path)
	}
	return result
}

// processorArtifacts 汇总本次安装生成的、没有独立下载源的产物。
//
// 两个来源缺一不可：
//
//	outputs 声明    Forge 提供；有哈希，可校验
//	data 声明       NeoForge 不提供 outputs，产物路径只在 data 里出现
//
// 只记录**实际存在**的路径：data 里的 `[net.minecraft:client:<ver>]` 一类
// 是原版输入而不是产物，安装后并不存在，不该进清单。
func processorArtifacts(root string, plan loader.ForgeInstallPlan) []string {
	result := make([]string, 0, len(plan.Processors)+len(plan.DeclaredArtifacts))
	seen := make(map[string]struct{}, cap(result))

	record := func(absolute string) {
		info, statErr := os.Stat(absolute)
		if statErr != nil || !info.Mode().IsRegular() {
			return
		}
		relative, relErr := filepath.Rel(root, absolute)
		if relErr != nil || strings.HasPrefix(relative, "..") {
			return
		}
		slash := filepath.ToSlash(relative)
		if _, exists := seen[slash]; exists {
			return
		}
		seen[slash] = struct{}{}
		result = append(result, slash)
	}

	for _, step := range plan.Processors {
		for _, output := range step.Outputs {
			record(output.AbsolutePath)
		}
	}
	for _, declared := range plan.DeclaredArtifacts {
		record(declared)
	}
	return result
}

// vanillaClientJarPath 返回原版客户端 jar 的绝对路径。
//
// 这是 processor 的输入。它必须已经存在：加载器安装永远排在原版安装之后，
// 缺失说明原版安装本身不完整，应让用户先修好原版而不是在加载器阶段猜。
func vanillaClientJarPath(root, minecraftVersion string) (string, error) {
	relative, pathErr := artifact.VersionRelPath(minecraftVersion, minecraftVersion+".jar")
	if pathErr != nil {
		return "", errors.New("原版客户端路径无效")
	}
	absolute, resolveErr := artifact.ResolveInsideRoot(root, relative)
	if resolveErr != nil {
		return "", errors.New("原版客户端路径无效")
	}
	info, statErr := os.Stat(absolute)
	if statErr != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return "", errors.New("原版客户端文件缺失，请先完成原版安装")
	}
	return absolute, nil
}

func (s *instanceBackend) setResolvedVersionID(instanceID, versionID string) error {
	if !safeVersionDirectoryName(versionID) {
		return errors.New("加载器版本目录无效")
	}
	if err := s.reportInstallationStage(instanceID, installMaterializing, 0.96, 0, 0); err != nil {
		return err
	}
	// 先把下载缓存中的必需文件按清单复制到实例自己的 core，再记录版本：
	// 复制失败时实例不会被标记为已指向一个不完整的核心。旧开发数据没有
	// 清单时退回「复制版本目录文件」的迁移路径。
	if coreManifestExists(s.root, versionID) {
		if err := s.materializeInstanceCore(instanceID, versionID, true); err != nil {
			return err
		}
	} else if coreVersionInstalled(s.root, versionID) {
		if err := migrateLegacyInstanceCore(s.root, instanceID, versionID); err != nil {
			return err
		}
	} else {
		return errors.New("安装清单缺失，无法生成实例核心")
	}
	if err := s.reportInstallationStage(instanceID, installCommitting, 0.99, 0, 0); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.getLocked(instanceID)
	if err != nil {
		return err
	}
	if item.InstallationState == "installing" && item.InstallationStage != nil && item.InstallationStage.Phase == installCancelling {
		return context.Canceled
	}
	item.VersionID = versionID
	return s.saveLocked(item)
}

// setResolvedLoaderVersionID 在版本目录与实例核心落稳后，同时记录实例版本标识
// 和规范化后的加载器版本。旧版 Forge 历史实例可能带着短别名
// （如 10.13.4.1614）；若不归一化，下一次安装的快速路径会按别名算出另一个
// loader.VersionID 而找不到刚写出的清单，表现为重复安装或实例核心不可用。
func (s *instanceBackend) setResolvedLoaderVersionID(instanceID, versionID, loaderVersion string) error {
	if err := s.setResolvedVersionID(instanceID, versionID); err != nil {
		return err
	}
	loaderVersion = strings.TrimSpace(loaderVersion)
	if loaderVersion == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.getLocked(instanceID)
	if err != nil {
		return err
	}
	if item.LoaderVersion == loaderVersion {
		return nil
	}
	item.LoaderVersion = loaderVersion
	return s.saveLocked(item)
}

// removeObsoleteLoaderVersion 清理切换加载器后不再需要的旧核心版本。
//
// 必须做引用检查：核心版本由所有实例共用，直接删除会让其他仍在使用该版本的
// 实例无法启动，而故障现象与操作对象完全无关（A 实例换加载器，B 实例起不来）。
func (s *instanceBackend) removeObsoleteLoaderVersion(item Instance, currentVersionID string) {
	previous := strings.TrimSpace(item.VersionID)
	if previous == "" || previous == item.MCVersion || previous == currentVersionID {
		return
	}
	s.removeInstanceCoreVersion(item.ID, previous)
	// 共享下载缓存里若该旧版本已无实例引用，也一并清理，避免缓存堆积。
	s.removeCoreVersionIfUnreferenced(previous, item.ID)
}

func safeVersionDirectoryName(versionID string) bool {
	if versionID == "" || versionID == "." || versionID == ".." || len(versionID) > 128 {
		return false
	}
	normalized, err := artifact.ValidateRelativePath(versionID)
	return err == nil && normalized == versionID && !strings.ContainsAny(versionID, `/\\:`)
}

// UpdateLoader switches an instance to a new loader release and starts a real
// reinstall. The old loader directory is removed only after the new install succeeds.
func (s *instanceBackend) UpdateLoader(req ChangeLoaderRequest) (Instance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return Instance{}, err
	}
	item, err := s.getLocked(req.InstanceID)
	if err != nil {
		return Instance{}, err
	}
	if err := s.checkInstanceMutableLocked(item.ID); err != nil {
		return Instance{}, err
	}
	if item.InstallationState == "installing" {
		return Instance{}, errors.New("当前实例正在安装，请稍后再切换加载器")
	}
	kind, err := loader.ParseKind(req.Loader)
	if err != nil || kind == loader.KindVanilla {
		return Instance{}, errors.New("请选择有效的模组加载器")
	}
	c := item.Config
	c.Loader = string(kind)
	c.LoaderVersion = strings.TrimSpace(req.LoaderVersion)
	c, err = validConfig(c)
	if err != nil {
		return Instance{}, err
	}
	if supportErr := validateInstallConfigTarget(c); supportErr != nil {
		return Instance{}, supportErr
	}
	if _, err := s.gameDir(item); err != nil {
		return Instance{}, err
	}
	if item.Loader == c.Loader && item.LoaderVersion == c.LoaderVersion && item.InstallationState == "installed" {
		return item, nil
	}
	item.Config = c
	item.InstallationState = "not_installed"
	item.InstallationError = ""
	item.InstallationProgress = 0
	item.InstallTaskID = ""
	item.InstallationStage = nil
	if err := s.saveLocked(item); err != nil {
		return Instance{}, err
	}
	return s.startInstallLocked(item, true)
}

// UninstallLoader returns an instance to the vanilla core. Loader-only version
// files are removed and jar mods are disabled so the next launch is truly vanilla.
func (s *instanceBackend) UninstallLoader(req IDRequest) (Instance, error) {
	s.mu.Lock()
	if err := s.openLocked(); err != nil {
		s.mu.Unlock()
		return Instance{}, err
	}
	item, err := s.getLocked(req.InstanceID)
	if err != nil {
		s.mu.Unlock()
		return Instance{}, err
	}
	if err := s.checkInstanceMutableLocked(item.ID); err != nil {
		s.mu.Unlock()
		return Instance{}, err
	}
	if item.InstallationState == "installing" {
		s.mu.Unlock()
		return Instance{}, errors.New("当前实例正在安装，请稍后再卸载加载器")
	}
	if item.Loader == string(loader.KindVanilla) || item.Loader == "" {
		s.mu.Unlock()
		return item, nil
	}
	game, err := s.gameDir(item)
	if err != nil {
		s.mu.Unlock()
		return Instance{}, err
	}
	oldVersionID := strings.TrimSpace(item.VersionID)
	if oldVersionID == "" && item.LoaderVersion != "" {
		if kind, kindErr := loader.ParseKind(item.Loader); kindErr == nil {
			if computed, versionErr := loader.VersionID(kind, item.MCVersion, item.LoaderVersion); versionErr == nil {
				oldVersionID = computed
			}
		}
	}
	item.Loader = string(loader.KindVanilla)
	item.LoaderVersion = ""
	item.InstallTaskID = ""
	item.InstallationError = ""
	item.InstallationProgress = 0
	item.InstallationStage = nil
	if s.instanceCoreInstalled(item.ID, item.MCVersion) {
		item.VersionID = item.MCVersion
		item.InstallationState = "installed"
		item.InstallationProgress = 1
	} else {
		item.VersionID = ""
		item.InstallationState = "not_installed"
	}
	if err := s.saveLocked(item); err != nil {
		s.mu.Unlock()
		return Instance{}, err
	}
	s.mu.Unlock()

	if oldVersionID != "" && oldVersionID != item.MCVersion && safeVersionDirectoryName(oldVersionID) {
		// 只清理当前实例 core 中的旧加载器版本，不触碰其他实例与共享缓存。
		s.removeInstanceCoreVersion(item.ID, oldVersionID)
		// 共享下载缓存中的旧版本在没有其他实例引用时可回收。
		s.removeCoreVersionIfUnreferenced(oldVersionID, item.ID)
	}
	_ = disableJarMods(game)
	removeLegacyFMLFromGameDir(s.root, item.ID)
	return item, nil
}

func disableJarMods(gameDirectory string) error {
	mods, err := managedPath(gameDirectory, "mods")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(mods)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return errors.New("无法读取模组目录")
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".jar") {
			continue
		}
		source, pathErr := managedPath(mods, entry.Name())
		if pathErr != nil {
			continue
		}
		disabled, pathErr := managedPath(mods, entry.Name()+".disabled")
		if pathErr != nil {
			continue
		}
		if _, statErr := os.Stat(disabled); statErr == nil {
			continue
		}
		_ = os.Rename(source, disabled)
	}
	return nil
}
