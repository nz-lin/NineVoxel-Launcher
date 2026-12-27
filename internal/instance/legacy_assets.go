package instance

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/core"
	"example.com/ninevoxel/launcher/internal/download"
)

// legacyVirtualAssetsRel 返回旧式资源布局在核心内的规范化相对目录。
//
// virtual（1.6.4 的 legacy 索引）与 map_to_resources（1.5.2/1.4.7 的
// pre-1.6 索引）都先把对象按逻辑名组装到该目录，再分别用于 core 启动或将
// 副本同步到实例游戏目录的 resources。
func legacyVirtualAssetsRel(indexID string) (string, error) {
	if strings.TrimSpace(indexID) == "" {
		return "", errors.New("资源索引标识为空")
	}
	rel := "assets/virtual/" + indexID
	normalized, appErr := artifact.ValidateRelativePath(rel)
	if appErr != nil || normalized != rel {
		return "", errors.New("资源索引标识不能用于旧式资源目录")
	}
	return rel, nil
}

// assembleLegacyAssetsAt 按索引把已校验的对象组装为逻辑名目录树，并返回
// 相对 dataRoot 的派生文件路径。对象缺失超过零个视为失败，不能把不完整
// 资源目录写入安装清单。
func assembleLegacyAssetsAt(dataRoot string, index download.AssetIndex) ([]string, error) {
	if !index.Virtual && !index.MapToResources {
		return nil, nil
	}
	relRoot, err := legacyVirtualAssetsRel(index.ID)
	if err != nil {
		return nil, err
	}
	targetDir := filepath.Join(dataRoot, filepath.FromSlash(relRoot))
	assembly, appErr := download.AssembleVirtualAssets(dataRoot, targetDir, index)
	if appErr != nil {
		return nil, fmt.Errorf("组装旧式资源布局失败：%w", appErr)
	}
	if assembly.Skipped > 0 {
		return nil, fmt.Errorf("组装旧式资源布局失败：缺少 %d 个资源对象", assembly.Skipped)
	}
	paths := make([]string, 0, len(index.Objects))
	for _, object := range index.Objects {
		rel := relRoot + "/" + object.LogicalName
		normalized, pathErr := artifact.ValidateRelativePath(rel)
		if pathErr != nil || normalized != rel {
			return nil, errors.New("资源逻辑名不能用于旧式资源布局")
		}
		paths = append(paths, rel)
	}
	return paths, nil
}

// assembleLegacyAssetsForInstall 把安装期旧式资源派生文件加入清单的下载
// 产物列表，让核心物化/重建/校验都覆盖它们。
func (s *InstanceService) assembleLegacyAssetsForInstall(artifacts *installArtifacts, index download.AssetIndex) error {
	paths, err := assembleLegacyAssetsAt(s.root, index)
	if err != nil {
		return err
	}
	artifacts.Downloaded = append(artifacts.Downloaded, paths...)
	return nil
}

// syncMapToResources 将实例核心中的旧式资源派生目录同步到游戏实例的
// `.minecraft/resources`。pre-1.6 版本会从游戏目录读取 resources；该目录
// 属于可变游戏目录，不是核心清单的一部分，但必须可由已验证的核心对象恢复。
//
// 已通过大小与 SHA-1 校验的目标会跳过；文件缺失、损坏或存在非法链接时
// 从实例核心复制，绝不反向修改核心。
func (s *InstanceService) syncMapToResources(instanceID, versionID string) (int, error) {
	coreRoot, err := s.instanceCoreRootFor(instanceID)
	if err != nil {
		return 0, err
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil {
		return 0, errors.New("无法读取实例核心清单")
	}
	if !found || manifest.Assets == nil {
		return 0, nil
	}
	index, appErr := download.LoadAssetIndex(coreRoot, manifest.Assets.IndexID)
	if appErr != nil {
		return 0, fmt.Errorf("无法读取资源索引：%w", appErr)
	}
	if !index.MapToResources {
		return 0, nil
	}
	relRoot, relErr := legacyVirtualAssetsRel(index.ID)
	if relErr != nil {
		return 0, relErr
	}
	sourceRoot := filepath.Join(coreRoot, filepath.FromSlash(relRoot))
	gameDir, dirErr := managedPath(s.root, activeGameRel(instanceID))
	if dirErr != nil {
		return 0, dirErr
	}
	targetRoot := filepath.Join(gameDir, "resources")
	if info, statErr := os.Lstat(targetRoot); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return 0, errors.New("实例 resources 目录无效，无法同步旧式资源")
		}
	} else if !os.IsNotExist(statErr) {
		return 0, errors.New("无法访问实例 resources 目录")
	}
	copied := 0
	for _, object := range index.Objects {
		target := filepath.Join(targetRoot, filepath.FromSlash(object.LogicalName))
		if _, verifyErr := download.VerifyFile(target, download.VerifyExpectation{
			ExpectedSize: object.Size,
			ExpectedSHA1: object.Hash,
		}); verifyErr == nil {
			continue
		}
		if copyErr := core.CopyFile(sourceRoot, targetRoot, object.LogicalName); copyErr != nil {
			return copied, fmt.Errorf("同步旧式资源 %s 失败：%w", object.LogicalName, copyErr)
		}
		copied++
	}
	return copied, nil
}
