package instance

import (
	"context"
	"math"
)

// InstallationStage 标记安装编排器实际进入的步骤。StartedAtMS 是本轮安装
// 的开始时间；步骤计数只在处理加载器 processor 时提供。
type InstallationStage struct {
	Phase       string `json:"phase"`
	StartedAtMS int64  `json:"startedAtMs"`
	Current     int    `json:"current,omitempty"`
	Total       int    `json:"total,omitempty"`
}

const (
	installQueued                = "queued"
	installResolving             = "resolving"
	installResolvingLoader       = "resolving_loader"
	installDownloadingGame       = "downloading_minecraft_libraries"
	installCheckingAssets        = "checking_assets"
	installDownloadingAssets     = "downloading_assets"
	installPreparingNatives      = "preparing_natives"
	installVerifying             = "verifying"
	installDownloadingInstaller  = "downloading_installer"
	installParsingInstaller      = "parsing_installer"
	installDownloadingProcessors = "downloading_processor_dependencies"
	installDownloadingLibraries  = "downloading_loader_dependencies"
	installDownloadingLegacyFML  = "downloading_legacy_fml_libraries"
	installPreparingProcessors   = "preparing_processors"
	installRunningProcessors     = "running_processors"
	installMaterializing         = "materializing_instance"
	installCommitting            = "committing"
	installCancelling            = "cancelling"
	installCompleted             = "completed"
	installFailed                = "failed"
	installCancelled             = "cancelled"
)

func (item *Instance) setInstallationStage(phase string, current, total int) {
	if item.InstallationStage != nil {
		item.InstallationStage = &InstallationStage{
			Phase: phase, StartedAtMS: item.InstallationStage.StartedAtMS, Current: current, Total: total,
		}
	}
}

// reportInstallationStage 仅由真实的安装步骤调用。估算比例用于已有的整体进度，
// 不会按比例推导步骤，也不会因为某个下载计划完成就报告安装完成。
func (s *InstanceService) reportInstallationStage(id, phase string, progress float64, current, total int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	item, err := s.getLocked(id)
	if err != nil {
		return err
	}
	if item.InstallationState != "installing" || item.InstallationStage == nil {
		return nil
	}
	if item.InstallationStage.Phase == installCancelling {
		return context.Canceled
	}
	item.setInstallationStage(phase, current, total)
	item.InstallationProgress = math.Max(item.InstallationProgress, math.Min(progress, 0.99))
	return s.saveLocked(item)
}
