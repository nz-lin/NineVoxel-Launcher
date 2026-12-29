package instance

import (
	"errors"
	"os"
	"path/filepath"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// launchAbnormalMarkerName 是「上次启动异常结束」的实例级标记。
//
// 正常启动成功时不存在；启动失败、游戏异常退出或启动阶段失败后写入。
// 下一次启动该实例时由启动解析消费，触发完整哈希校验与修复，避免每次启动
// 都扫描全部文件。标记放在实例目录而不是核心清单中，不参与版本文件校验。
const launchAbnormalMarkerName = ".nv-launch-abnormal"

func launchAbnormalMarkerPath(root, instanceID string) (string, error) {
	if !validateInstanceID(instanceID) {
		return "", errors.New("实例标识无效")
	}
	absolute, appErr := artifact.ResolveInsideRoot(root, activeInstanceRel(instanceID)+"/"+launchAbnormalMarkerName)
	if appErr != nil {
		return "", errors.New("实例目录无效")
	}
	return absolute, nil
}

// MarkInstanceLaunchAbnormal 记录某实例最近一次启动异常结束。
//
// 由启动结果的装配层回调调用；写入失败不影响游戏收尾，下次启动最多少做一次
// 深度校验。
func MarkInstanceLaunchAbnormal(instanceID string) {
	root, rootErr := launchDataRoot()
	if rootErr != nil {
		return
	}
	marker, pathErr := launchAbnormalMarkerPath(root, instanceID)
	if pathErr != nil {
		return
	}
	if mkdirErr := os.MkdirAll(filepath.Dir(marker), 0o755); mkdirErr != nil {
		return
	}
	_ = os.WriteFile(marker, []byte("abnormal\n"), 0o644)
}

// MarkInstanceLaunchAbnormalAfterOutcome 把启动结局转换为异常标记。
//
// OutcomeCrashed 与启动前失败（startup_failed）需要下次完整校验；正常退出、
// 用户主动停止或强杀不强制升级为全量哈希校验。
func MarkInstanceLaunchAbnormalAfterOutcome(instanceID, outcome string) {
	switch outcome {
	case "crashed", "startup_failed":
		MarkInstanceLaunchAbnormal(instanceID)
	}
}

// consumeInstanceLaunchAbnormal 读取并删除异常标记；存在时本次启动应做完整校验。
func consumeInstanceLaunchAbnormal(root, instanceID string) bool {
	marker, pathErr := launchAbnormalMarkerPath(root, instanceID)
	if pathErr != nil {
		return false
	}
	info, statErr := os.Stat(marker)
	if statErr != nil || !info.Mode().IsRegular() {
		return false
	}
	if removeErr := os.Remove(marker); removeErr != nil {
		// 删不掉时仍触发一次完整校验，避免每次启动都重复全量扫描或漏检。
		return true
	}
	return true
}
