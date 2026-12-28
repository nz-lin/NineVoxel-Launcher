package instance

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
	"example.com/ninevoxel/launcher/internal/loader"
)

// legacyFMLGameLibraries 是旧 FML 固定文件表；测试可替换它，用小型夹具覆盖
// 复制、校验与清理流程，生产始终读取 loader 包中的固定表。
var legacyFMLGameLibraries = loader.LegacyFMLGameLibraries

// legacyFMLSpecs 返回某个核心版本需要的旧 FML 兼容文件。
//
// 这些文件必须在实例游戏目录 .minecraft/lib/ 下，不能只放进 core 或
// libraries/。核心中保留一份受清单管理的副本，用于校验、修复和启动前补回。
func legacyFMLSpecs(manifest core.Manifest) []loader.LegacyFMLFile {
	if manifest.LoaderKind != string(loader.KindForge) || manifest.MCVersion != "1.5.2" {
		return nil
	}
	return legacyFMLGameLibraries(manifest.MCVersion)
}

func legacyFMLPlanItems(files []loader.LegacyFMLFile) []download.PlanItem {
	items := make([]download.PlanItem, 0, len(files))
	for _, file := range files {
		items = append(items, download.PlanItem{
			ArtifactID:    "legacy-fml/" + file.Name,
			TaskType:      download.TaskTypeLibrary,
			SourceURI:     file.URL,
			TargetRelPath: file.TargetRelPath,
			TargetKind:    download.TargetKindShared,
			ExpectedSHA1:  file.SHA1,
			ExpectedSize:  file.Size,
		})
	}
	return items
}

func legacyFMLGamePath(root, instanceID, name string) (string, error) {
	return managedPath(root, activeGameRel(instanceID)+"/lib/"+name)
}

func legacyFMLFileValid(absolute string, expected loader.LegacyFMLFile) bool {
	if _, err := download.VerifyFile(absolute, download.VerifyExpectation{
		ExpectedSize: expected.Size, ExpectedSHA1: expected.SHA1,
	}); err != nil {
		return false
	}
	return true
}

// ensureLegacyFMLInGameDir 从实例核心把旧 FML 库同步到游戏目录 lib/。
// 核心副本本身必须通过固定 SHA-1 校验；缺失时要求修复/重装，不能静默用损坏文件。
func ensureLegacyFMLInGameDir(root, instanceID, versionID string) (int, error) {
	coreRoot := instanceCoreRootPackage(root, instanceID)
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil {
		return 0, errors.New("无法读取实例安装清单")
	}
	if !found {
		return 0, errors.New("实例安装清单不存在，请修复或重新安装")
	}
	specs := legacyFMLSpecs(manifest)
	if len(specs) == 0 {
		return 0, nil
	}
	repaired := 0
	for _, spec := range specs {
		corePath := filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))
		if !legacyFMLFileValid(corePath, spec) {
			return repaired, fmt.Errorf("旧版 FML 兼容库 %s 缺失或损坏，请修复或重新安装", spec.Name)
		}
		target, pathErr := legacyFMLGamePath(root, instanceID, spec.Name)
		if pathErr != nil {
			return repaired, pathErr
		}
		if legacyFMLFileValid(target, spec) {
			continue
		}
		if copyErr := copyFile(context.Background(), corePath, target); copyErr != nil {
			return repaired, fmt.Errorf("无法写入旧版 FML 兼容库 %s：%w", spec.Name, copyErr)
		}
		if !legacyFMLFileValid(target, spec) {
			return repaired, fmt.Errorf("旧版 FML 兼容库 %s 校验失败", spec.Name)
		}
		repaired++
	}
	return repaired, nil
}

// removeLegacyFMLFromGameDir 清理本启动器拥有、且只为 Forge 1.5.2 提供的文件。
// 只删除固定文件名，不遍历或清空用户的 lib 目录。
func removeLegacyFMLFromGameDir(root, instanceID string) {
	for _, spec := range legacyFMLGameLibraries("1.5.2") {
		target, pathErr := legacyFMLGamePath(root, instanceID, spec.Name)
		if pathErr != nil {
			continue
		}
		// 只删除内容仍与本启动器固定表一致的文件，避免把用户自行放置的
		// 同名库误认为启动器产物。
		if !legacyFMLFileValid(target, spec) {
			continue
		}
		_ = os.Remove(target)
	}
}

// reconcileLegacyFMLSupport 在安装成功后让实例的 lib/ 与当前加载器一致：
// Forge 1.5.2 补回需要的旧 FML 文件，其它加载器清理本启动器曾创建的文件。
func (s *InstanceService) reconcileLegacyFMLSupport(instanceID string, kind loader.Kind, mcVersion, versionID string) error {
	if kind == loader.KindForge && mcVersion == "1.5.2" {
		_, err := ensureLegacyFMLInGameDir(s.root, instanceID, versionID)
		return err
	}
	removeLegacyFMLFromGameDir(s.root, instanceID)
	return nil
}

func countLegacyFMLGameProblems(root, instanceID string, manifest core.Manifest) (int, int) {
	specs := legacyFMLSpecs(manifest)
	problems := 0
	for _, spec := range specs {
		target, pathErr := legacyFMLGamePath(root, instanceID, spec.Name)
		if pathErr != nil || !legacyFMLFileValid(target, spec) {
			problems++
		}
	}
	return len(specs), problems
}

// repairLegacyFMLSupport 修复核心中的旧 FML 副本并同步到实例游戏目录。
//
// 只补与本启动器固定表匹配的文件；runPlan 由修复入口注入，测试不需要联网。
func (s *InstanceService) repairLegacyFMLSupport(ctx context.Context, instanceID string, manifest core.Manifest, coreRoot, versionID string, runPlan func(context.Context, string, download.TransferPlan, float64, float64) error) (int, error) {
	specs := legacyFMLSpecs(manifest)
	if len(specs) == 0 {
		return 0, nil
	}
	missingCore := make([]loader.LegacyFMLFile, 0, len(specs))
	gameProblems := 0
	for _, spec := range specs {
		corePath := filepath.Join(coreRoot, filepath.FromSlash(spec.TargetRelPath))
		if !legacyFMLFileValid(corePath, spec) {
			missingCore = append(missingCore, spec)
		}
		gamePath, pathErr := legacyFMLGamePath(s.root, instanceID, spec.Name)
		if pathErr != nil || !legacyFMLFileValid(gamePath, spec) {
			gameProblems++
		}
	}
	repaired := 0
	if len(missingCore) > 0 {
		plan := download.TransferPlan{
			VersionID: versionID,
			PlanHash:  versionID + "-legacy-fml-repair",
			Items:     legacyFMLPlanItems(missingCore),
		}
		if err := runPlan(ctx, instanceID, plan, 0.05, 0.1); err != nil {
			return 0, err
		}
		for _, spec := range missingCore {
			if err := core.CopyFile(s.root, coreRoot, spec.TargetRelPath); err != nil {
				return repaired, fmt.Errorf("无法恢复旧版 FML 兼容库 %s", spec.Name)
			}
			repaired++
		}
	}
	if len(missingCore) > 0 || gameProblems > 0 {
		copied, err := ensureLegacyFMLInGameDir(s.root, instanceID, versionID)
		if err != nil {
			return repaired, err
		}
		repaired += copied
	}
	return repaired, nil
}
