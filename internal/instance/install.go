package instance

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
	"example.com/ninevoxel/launcher/internal/version"
)

// install 是实例安装的统一入口。
//
// 已完整安装的版本直接复用：核心版本由所有实例共用，因此「复制 5 个同版本
// 实例」只应付一次安装代价。复用判据是核心安装清单（见 coreinstall.go）。
func (s *InstanceService) install(ctx context.Context, item Instance) error {
	if err := s.reportInstallationStage(item.ID, installResolving, 0, 0, 0); err != nil {
		return err
	}
	kind, err := loader.ParseKind(item.Loader)
	if err != nil {
		return err
	}

	// 快速路径：已完整安装时只补实例侧的版本记录，不下载、不跑安装器。
	if versionID, installed := s.installedVersionID(kind, item.MCVersion, item.LoaderVersion); installed {
		if err := s.setResolvedVersionID(item.ID, versionID); err != nil {
			return err
		}
		return s.reconcileLegacyFMLSupport(item.ID, kind, item.MCVersion, versionID)
	}

	var installErr error
	switch kind {
	case loader.KindVanilla:
		installErr = s.installWithManifest(ctx, kind, item.MCVersion, item.LoaderVersion, item.MCVersion, func() (installArtifacts, error) {
			return s.installPreparedVersion(ctx, item, item.MCVersion, 1)
		})
		if installErr == nil {
			installErr = s.setResolvedVersionID(item.ID, item.MCVersion)
		}
	case loader.KindFabric, loader.KindQuilt:
		installErr = s.installProfileLoader(ctx, item, kind)
	case loader.KindForge, loader.KindNeoForge:
		installErr = s.installInstallerLoader(ctx, item, kind)
	default:
		return errors.New("暂不支持该游戏核心")
	}
	if installErr != nil {
		return installErr
	}
	s.mu.Lock()
	current, readErr := s.getLocked(item.ID)
	s.mu.Unlock()
	if readErr != nil {
		return readErr
	}
	return s.reconcileLegacyFMLSupport(item.ID, kind, item.MCVersion, current.VersionID)
}

// installPreparedVersion 安装一个可直接推导出版本 ID 的版本（原版 / profile 类加载器）。
//
// 返回本次安装落盘的产物，供调用方构建清单。
func (s *InstanceService) installPreparedVersion(ctx context.Context, item Instance, versionID string, maxProgress float64) (installArtifacts, error) {
	if err := s.reportInstallationStage(item.ID, installResolving, 0, 0, 0); err != nil {
		return installArtifacts{}, err
	}
	prepared, err := version.PrepareInstallation(versionID)
	if err != nil {
		return installArtifacts{}, fmt.Errorf("解析版本安装信息失败：%w", err)
	}
	artifacts, err := s.installPreparedRange(ctx, item, prepared, s.runPlan, maxProgress)
	if err != nil {
		return artifacts, err
	}
	// 调用方随后依据实际产物校验文件并写核心清单。
	return artifacts, s.reportInstallationStage(item.ID, installVerifying, 0.92, 0, 0)
}

// installPrepared 使用调用方提供的下载函数安装给定计划（测试注入点）。
func (s *InstanceService) installPrepared(ctx context.Context, item Instance, prepared version.Installation, runPlan func(context.Context, string, download.TransferPlan, float64, float64) error) (installArtifacts, error) {
	return s.installPreparedRange(ctx, item, prepared, runPlan, 1)
}

// installPreparedRange 执行一次版本安装：下载制品、展开资源、解压 natives。
//
// 返回本次安装**确实落盘**的相对路径集合，供清单构建使用。返回值只包含
// 成功写入的文件，失败时调用方不会得到清单——这是「清单是唯一判据」的前提。
func (s *InstanceService) installPreparedRange(ctx context.Context, item Instance, prepared version.Installation, runPlan func(context.Context, string, download.TransferPlan, float64, float64) error, maxProgress float64) (installArtifacts, error) {
	artifacts := installArtifacts{}
	if maxProgress <= 0 || maxProgress > 1 {
		maxProgress = 1
	}
	if err := s.reportInstallationStage(item.ID, installDownloadingGame, 0, 0, 0); err != nil {
		return artifacts, err
	}
	if err := runPlan(ctx, item.ID, prepared.Plan, 0, 0.35*maxProgress); err != nil {
		return artifacts, err
	}
	for _, planItem := range prepared.Plan.Items {
		artifacts.Downloaded = append(artifacts.Downloaded, planItem.TargetRelPath)
	}

	if err := s.reportInstallationStage(item.ID, installCheckingAssets, 0.35*maxProgress, 0, 0); err != nil {
		return artifacts, err
	}
	index, appErr := download.LoadAssetIndex(s.root, prepared.AssetIndexID)
	if appErr != nil {
		return artifacts, appErr
	}
	expansion, appErr := download.ExpandAssetObjects(s.root, index, download.AssetExpandOptions{VerifyExisting: true})
	if appErr != nil {
		return artifacts, appErr
	}
	if len(expansion.Items) > 0 {
		if err := s.reportInstallationStage(item.ID, installDownloadingAssets, 0.35*maxProgress, 0, 0); err != nil {
			return artifacts, err
		}
		assets := download.TransferPlan{VersionID: item.MCVersion, PlanHash: prepared.Plan.PlanHash + "-assets", Items: expansion.Items}
		if err := runPlan(ctx, item.ID, assets, 0.35*maxProgress, 0.5*maxProgress); err != nil {
			return artifacts, err
		}
	}
	// 资源对象必须按**索引的全部对象**记录，而不是只记录本次下载的那些。
	//
	// ExpandAssetObjects 在 VerifyExisting 下会跳过已存在的对象，因此
	// expansion.Items 只包含「这次需要下载的」。若按它记录清单，第二次安装
	// 同一 MC 版本（资源已齐全）时清单就不含任何资源对象——重建会把这些
	// 对象当残留删掉，游戏随后找不到贴图与音效。
	if len(index.Objects) > 0 {
		artifacts.AssetObjects = make([]string, 0, len(index.Objects))
		for _, object := range index.Objects {
			rel, pathErr := artifact.AssetObjectRelPath(object.Hash)
			if pathErr != nil {
				return artifacts, errors.New("资源对象的存储路径无效")
			}
			artifacts.AssetObjects = append(artifacts.AssetObjects, rel)
		}
	}
	if prepared.AssetIndexID != "" {
		if rel, pathErr := artifact.AssetIndexRelPath(prepared.AssetIndexID); pathErr == nil {
			artifacts.AssetIndex = rel
		}
	}
	if index.Virtual || index.MapToResources {
		if err := s.assembleLegacyAssetsForInstall(&artifacts, index); err != nil {
			return artifacts, err
		}
	}
	if len(prepared.Files) > 0 {
		if err := s.reportInstallationStage(item.ID, installPreparingNatives, 0, 0, 0); err != nil {
			return artifacts, err
		}
	}
	for _, file := range prepared.Files {
		if err := ctx.Err(); err != nil {
			return artifacts, errors.New("安装已中断，请重试")
		}
		source, err := managedPath(s.root, file.Source)
		if err != nil {
			return artifacts, err
		}
		if file.SHA1 != "" {
			if _, appErr := download.VerifyFile(source, download.VerifyExpectation{ExpectedSize: file.Size, ExpectedSHA1: file.SHA1}); appErr != nil {
				return artifacts, appErr
			}
		}
		if !file.Extract {
			// 除 natives 外的制品在下载阶段已落在最终布局，不存在需要安装的步骤。
			return artifacts, errors.New("安装计划包含无法处理的制品")
		}
		// natives 解压到实例目录而不是核心：它是实例级派生产物，删除实例时
		// 随目录一起回收，也不参与核心重建与清单校验。
		nativesDir, pathErr := s.nativesDir(item.ID)
		if pathErr != nil {
			return artifacts, pathErr
		}
		if err := extractNatives(ctx, source, nativesDir, file.Exclude); err != nil {
			return artifacts, err
		}
	}
	// 现代资源对象下载后已经在 `assets/objects/` 的最终位置；旧式
	// virtual/map_to_resources 布局的派生文件已在上面组装并记入清单。
	return artifacts, s.progress(item.ID, "", 0.9*maxProgress, prepared.JavaMajor)
}

// installArtifacts 汇总一次安装落盘到核心的全部产物路径（相对核心根）。
//
// natives 不在其中：它解压到实例目录，不属于核心。
type installArtifacts struct {
	// Downloaded 是下载计划产出的路径。
	Downloaded []string
	// AssetIndex 是资源索引路径。
	AssetIndex string
	// AssetObjects 是资源对象路径。
	AssetObjects []string
	// ProcessorOutputs 是加载器 processor 生成的产物路径。
	//
	// 这些文件没有独立下载源，只能由安装流程生成；显式记录比事后扫描目录
	// 更可靠——扫描无法区分「本次生成」与「上次残留」。
	ProcessorOutputs []string
}

func (s *InstanceService) runPlan(ctx context.Context, id string, plan download.TransferPlan, base, span float64) error {
	return s.runPlanWithProgress(ctx, id, plan, base, span, true)
}

// runRepairPlan 执行修复用的下载计划：不写入安装进度/安装任务 ID。
func (s *InstanceService) runRepairPlan(ctx context.Context, id string, plan download.TransferPlan, base, span float64) error {
	return s.runPlanWithProgress(ctx, id, plan, base, span, false)
}

func (s *InstanceService) runPlanWithProgress(ctx context.Context, id string, plan download.TransferPlan, base, span float64, updateInstallProgress bool) error {
	if err := ctx.Err(); err != nil {
		return errors.New("安装已中断，请重试")
	}
	if s.downloads == nil {
		return errors.New("下载队列尚未接入，无法执行安装或修复下载")
	}
	// 同一次实例安装会拆成多个计划：用实例 ID 作为操作组，界面据此合并下载条目。
	plan.OperationID = id
	accepted, err := s.downloads.StartTransferPlan(ctx, plan)
	if err != nil {
		return err
	}
	report := func(ratio float64) error {
		if !updateInstallProgress {
			return nil
		}
		return s.progress(id, accepted.TaskID, base+span*ratio, 0)
	}
	if err := report(0); err != nil {
		s.cancelInstanceDownloads(id)
		return err
	}
	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()
	for {
		task, err := s.downloads.GetTransferTask(accepted.TaskID)
		if err != nil {
			s.cancelInstanceDownloads(id)
			return err
		}
		ratio := float64(0)
		if task.Progress != nil {
			ratio = *task.Progress
		}
		if err := report(ratio); err != nil {
			s.cancelInstanceDownloads(id)
			return err
		}
		switch task.State {
		case "completed":
			return nil
		case "failed":
			if task.Error != nil {
				return fmt.Errorf("下载失败：%s（%s）", task.Error.Message, task.Error.Code)
			}
			return errors.New("下载失败，请重试安装")
		case "cancelled":
			return errors.New("下载已取消，请重试安装")
		}
		select {
		case <-ctx.Done():
			// 安装器/应用退出时主动取消该实例仍在队列中的下载任务，释放
			// 网络请求与工作协程，避免后台继续占用连接导致进程无法退出。
			s.cancelInstanceDownloads(id)
			return errors.New("安装已中断，请重试")
		case <-ticker.C:
		}
	}
}

func (s *InstanceService) progress(id, task string, value float64, javaMajor int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.getLocked(id)
	if err != nil {
		return err
	}
	if item.InstallationStage != nil && item.InstallationState == "installing" {
		if item.InstallationStage.Phase == installCancelling {
			return context.Canceled
		}
		// 子下载计划的进度会随总量估计变化；整体估算不得倒退或提前到 100%。
		value = math.Max(item.InstallationProgress, math.Min(value, 0.99))
	}
	item.InstallationProgress = value
	if task != "" {
		item.InstallTaskID = task
	}
	if javaMajor > 0 {
		item.JavaVersion = fmt.Sprintf("Java %d", javaMajor)
	}
	return s.saveLocked(item)
}

// copyFile writes through a temporary file, leaving existing user files intact on error.
func copyFile(ctx context.Context, source, target string) error {
	if err := ctx.Err(); err != nil {
		return errors.New("安装已中断，请重试")
	}
	input, err := os.Open(source)
	if err != nil {
		return errors.New("无法读取已下载的游戏文件")
	}
	defer input.Close()
	if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
		return errors.New("创建游戏目录失败")
	}
	temp, err := os.CreateTemp(filepath.Dir(target), ".install-*")
	if err != nil {
		return errors.New("创建游戏文件失败")
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	_, writeErr := io.Copy(temp, &contextReader{ctx: ctx, reader: input})
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil {
		return errors.New("写入游戏文件失败")
	}
	if err := os.Chmod(tempPath, 0644); err != nil {
		return errors.New("设置游戏文件权限失败")
	}
	if err := os.Rename(tempPath, target); err != nil {
		return errors.New("提交游戏文件失败")
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

// extractNatives rejects traversal, links and oversized archives before extracting.
func extractNatives(ctx context.Context, source, target string, exclude []string) error {
	archive, err := zip.OpenReader(source)
	if err != nil {
		return errors.New("本地库压缩包无效")
	}
	defer archive.Close()
	if len(archive.File) > 10000 {
		return errors.New("本地库压缩包文件过多")
	}
	var total uint64
	for _, file := range archive.File {
		if file.Mode()&os.ModeSymlink != 0 {
			return errors.New("本地库压缩包包含符号链接")
		}
		total += file.UncompressedSize64
		if file.UncompressedSize64 > 256<<20 || total > 1<<30 {
			return errors.New("本地库解压大小超出限制")
		}
		if _, err := artifact.ValidateRelativePath(strings.TrimSuffix(file.Name, "/")); err != nil {
			return errors.New("本地库压缩包包含非法路径")
		}
	}
	for _, file := range archive.File {
		if err := ctx.Err(); err != nil {
			return errors.New("安装已中断，请重试")
		}
		skip := strings.HasPrefix(file.Name, "META-INF/")
		for _, prefix := range exclude {
			if strings.HasPrefix(file.Name, prefix) {
				skip = true
			}
		}
		if skip || file.FileInfo().IsDir() {
			continue
		}
		destination, err := managedPath(target, file.Name)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
			return errors.New("创建本地库目录失败")
		}
		reader, err := file.Open()
		if err != nil {
			return errors.New("读取本地库失败")
		}
		err = writeNative(ctx, reader, destination, int64(file.UncompressedSize64))
		reader.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func writeNative(ctx context.Context, reader io.Reader, destination string, size int64) error {
	temp, err := os.CreateTemp(filepath.Dir(destination), ".native-*")
	if err != nil {
		return errors.New("创建本地库失败")
	}
	name := temp.Name()
	defer os.Remove(name)
	count, writeErr := io.Copy(temp, &contextReader{ctx: ctx, reader: io.LimitReader(reader, size+1)})
	closeErr := temp.Close()
	if writeErr != nil || closeErr != nil || count != size {
		return errors.New("本地库文件校验失败")
	}
	if err := os.Chmod(name, 0755); err != nil {
		return errors.New("设置本地库权限失败")
	}
	if err := os.Rename(name, destination); err != nil {
		return errors.New("提交本地库失败")
	}
	return nil
}
