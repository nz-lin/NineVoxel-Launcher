package instance

import (
	"context"
	"errors"

	"example.com/ninevoxel/launcher/internal/core"
)

// RepairInstanceRequest 是「修复实例核心资源」的入参。
type RepairInstanceRequest struct {
	// InstanceID 是要修复的实例。
	InstanceID string `json:"instanceId"`
}

// VerifyInstanceRequest 是「校验实例核心资源」的入参。
type VerifyInstanceRequest struct {
	// InstanceID 是要校验的实例。
	InstanceID string `json:"instanceId"`
}

// VerifyInstanceResult 是校验结果。
//
// 只报告问题数量与是否完整，不返回文件路径：核心目录的绝对路径不进入前端，
// 相对路径对用户也没有操作价值（用户不会手动去补某个 jar）。
type VerifyInstanceResult struct {
	// VersionID 是被校验的版本。
	VersionID string `json:"versionId"`
	// Checked 是校验的文件数。
	Checked int `json:"checked"`
	// ProblemCount 是有问题的文件数。
	ProblemCount int `json:"problemCount"`
	// Complete 表示全部文件都通过校验。
	Complete bool `json:"complete"`
	// HasManifest 表示该版本是否已有安装清单；false 时无法校验。
	HasManifest bool `json:"hasManifest"`
}

// VerifyInstance 校验实例依赖的核心资源完整性。
//
// 逐文件计算哈希（L2）：这是「知道到底坏没坏」的唯一方式，
// 只比对存在性与大小会漏掉内容被替换的情况。
func (s *instanceBackend) VerifyInstance(req VerifyInstanceRequest) (VerifyInstanceResult, error) {
	s.mu.Lock()
	if err := s.openLocked(); err != nil {
		s.mu.Unlock()
		return VerifyInstanceResult{}, err
	}
	// 显式校验前先让旧缓存失效；本次全量哈希结果会作为最新的核验状态写回。
	s.invalidateCoreVerificationLocked(req.InstanceID)
	generation := s.verification.generations[req.InstanceID]
	s.mu.Unlock()

	config, err := ResolveLaunchConfig(req.InstanceID)
	if err != nil {
		return VerifyInstanceResult{}, err
	}
	result := VerifyInstanceResult{VersionID: config.MCVersion}

	if ensureErr := s.ensureInstanceCoreMaterialized(req.InstanceID, result.VersionID); ensureErr != nil {
		result.HasManifest = false
		return result, nil
	}
	coreRoot, coreErr := s.instanceCoreRootFor(req.InstanceID)
	if coreErr != nil {
		return result, coreErr
	}
	manifest, found, readErr := core.ReadManifest(coreRoot, result.VersionID)
	if readErr != nil {
		return result, readErr
	}
	if !found {
		result.HasManifest = false
		return result, nil
	}
	result.HasManifest = true
	result.Checked = len(manifest.RequiredFiles())

	report, snapshot, verifyErr := verifyCoreWithSnapshot(context.Background(), coreRoot, manifest, core.VerifyFull)
	if verifyErr != nil {
		return result, verifyErr
	}
	legacyChecked, legacyProblems := countLegacyFMLGameProblems(s.root, req.InstanceID, manifest)
	result.Checked += legacyChecked
	result.ProblemCount = len(report.ProblemFiles()) + legacyProblems
	result.Complete = report.Complete() && legacyProblems == 0
	if legacyProblems == 0 {
		if entry, ok := s.verificationEntryFromReport(req.InstanceID, result.VersionID, manifest, report, snapshot); ok {
			s.mu.Lock()
			s.storeCoreVerificationResultLocked(req.InstanceID, result.VersionID, generation, entry)
			s.mu.Unlock()
		}
	}
	return result, nil
}

// RepairInstanceForUser 修复实例依赖的核心资源。
//
// 与安装不同，修复只补齐缺失或损坏的文件；当问题超出修复能力
// （加载器产物或版本元数据损坏）时，返回 NeedsReinstall 让界面引导用户重装。
func (s *instanceBackend) RepairInstanceForUser(req RepairInstanceRequest) (RepairReport, error) {
	s.mu.Lock()
	if err := s.openLocked(); err != nil {
		s.mu.Unlock()
		return RepairReport{}, err
	}
	item, err := s.getLocked(req.InstanceID)
	if err != nil {
		s.mu.Unlock()
		return RepairReport{}, err
	}
	if item.InstallationState == "installing" {
		s.mu.Unlock()
		return RepairReport{}, errors.New("该实例正在安装，请等待完成后再修复")
	}
	if err := s.checkInstanceMutableLocked(item.ID); err != nil {
		s.mu.Unlock()
		return RepairReport{}, err
	}
	// 修复开始即失效核验缓存，避免修复期间列表继续展示旧的「完整」结论。
	s.invalidateCoreVerificationLocked(item.ID)
	s.mu.Unlock()

	report, repairErr := s.repairInstance(context.Background(), req.InstanceID, nil)
	// 修复结束后再次失效：丢弃修复期间可能完成的后台核验结果，由后续列表重新核验。
	s.mu.Lock()
	s.invalidateCoreVerificationLocked(req.InstanceID)
	s.mu.Unlock()
	return report, repairErr
}
