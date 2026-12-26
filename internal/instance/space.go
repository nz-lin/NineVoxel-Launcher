package instance

import (
	"errors"

	"example.com/ninevoxel/launcher/internal/core"
)

// CoreSpacePreview 是实例核心操作前的磁盘空间预估，供确认对话框如实展示：
// 预计需要多少、当前可用多少、缺口多少、是否会产生额外副本（独立 core 为
// 下载缓存之外的一份物理副本）。
type CoreSpacePreview struct {
	NeedBytes       int64 `json:"needBytes"`
	AvailableBytes  int64 `json:"availableBytes"`
	ShortfallBytes  int64 `json:"shortfallBytes"`
	MarginBytes     int64 `json:"marginBytes"`
	ExtraCacheBytes int64 `json:"extraCacheBytes"`
	Sufficient      bool  `json:"sufficient"`
	Unknown         bool  `json:"unknown,omitempty"`
}

// PreviewInstanceCoreSpace 在重建实例核心前预估磁盘空间，不执行任何写入。
func (s *InstanceService) PreviewInstanceCoreSpace(req IDRequest) (CoreSpacePreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.openLocked(); err != nil {
		return CoreSpacePreview{}, err
	}
	item, err := s.getLocked(req.InstanceID)
	if err != nil {
		return CoreSpacePreview{}, err
	}
	versionID := launchVersionIDOf(item)
	if versionID == "" {
		return CoreSpacePreview{}, errors.New("实例尚未绑定启动版本")
	}
	coreRoot, err := s.instanceCoreRootFor(item.ID)
	if err != nil {
		return CoreSpacePreview{}, err
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, versionID)
	if readErr != nil {
		return CoreSpacePreview{}, errors.New("实例核心安装清单损坏，无法预估空间")
	}
	if !found {
		manifest, found, readErr = core.ReadManifest(s.root, versionID)
		if readErr != nil || !found {
			return CoreSpacePreview{}, errors.New("尚未安装完成或缺少安装清单，无法预估空间")
		}
	}
	var needBytes int64
	for _, file := range manifest.RequiredFiles() {
		needBytes += file.Size
	}
	report, spaceErr := core.CheckSpace(coreRoot, needBytes, rebuildFreeSpaceMargin, needBytes)
	if spaceErr != nil {
		var shortage *core.ShortageError
		if !errors.As(spaceErr, &shortage) {
			return CoreSpacePreview{}, spaceErr
		}
	}
	return CoreSpacePreview{
		NeedBytes:       report.NeedBytes,
		AvailableBytes:  report.AvailableBytes,
		ShortfallBytes:  report.ShortfallBytes,
		MarginBytes:     report.MarginBytes,
		ExtraCacheBytes: report.ExtraCacheBytes,
		Sufficient:      report.Sufficient,
		Unknown:         report.Unknown,
	}, nil
}

// formatSpaceMessage 为错误提示提供统一的 MB 文本（测试/诊断使用）。
func formatSpaceMessage(bytes int64) string {
	return core.FormatSpaceMB(bytes)
}
