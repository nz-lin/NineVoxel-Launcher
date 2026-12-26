package core

import (
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/platform"
)

// 本文件是「核心写入」的统一入口：核心文件复制、索引复制、独立 core 物化、
// 以及写入前的磁盘空间预检都必须经过这里。
//
// 约束：
//   - 实例、启动、加载器包不得自行实现核心目录的复制/替换/删除；
//     它们只能调用本包导出的 CopyFile / CopyIndex / MaterializeVersion /
//     WriteManifest / Rebuild / RemoveVersionDir。
//   - 独立 core 的物化按严格顺序执行：空间预检 → 复制文件（临时文件 + 原子改名）
//     → 逐文件完整校验 → 写入清单 → 复制索引。清单是「已完成」的唯一标记，
//     未通过校验不会写出清单，因此半份 core 永远不会被判定为可安装/可启动。

// copyTempSuffix 是核心文件复制临时文件前缀。
const copyTempSuffix = ".nv-copy-*"

// defaultMaterializeMarginBytes 是物化独立 core 时额外预留的磁盘余量（64 MiB）。
// 清单与索引写入、文件系统块开销、目录项都需要额外空间，不能只按文件大小卡临界值。
const defaultMaterializeMarginBytes = int64(64 << 20)

// EnsureLayout 初始化一个独立核心目录的骨架（versions/loaders/libraries/
// assets/core-index）。核心目录创建同样属于核心写入职责，由本包统一负责。
func EnsureLayout(coreRoot string) error {
	if coreRoot == "" {
		return errors.New("核心根目录为空")
	}
	for _, sub := range []string{versionsDirName, loadersDirName, librariesDirName, assetsDirName, indexDirName} {
		if err := os.MkdirAll(filepath.Join(coreRoot, sub), 0o755); err != nil {
			return errors.New("创建核心目录失败")
		}
	}
	return nil
}

// SpaceReport 是一次磁盘空间预检的结果，供错误文案与界面展示。
type SpaceReport struct {
	// NeedBytes 是复制/写入所需的字节数（含预留余量）。
	NeedBytes int64 `json:"needBytes"`
	// AvailableBytes 是目标卷当前可用字节数。
	AvailableBytes int64 `json:"availableBytes"`
	// ShortfallBytes 是缺口字节数（充足时为 0）。
	ShortfallBytes int64 `json:"shortfallBytes"`
	// MarginBytes 是预留余量。
	MarginBytes int64 `json:"marginBytes"`
	// ExtraCacheBytes 是本次操作额外产生的缓存/临时副本预计字节数。
	ExtraCacheBytes int64 `json:"extraCacheBytes"`
	// Sufficient 表示空间是否充足。
	Sufficient bool `json:"sufficient"`
	// Unknown 表示平台无法读取可用空间（此时按保守策略不因空间阻断，但报告）
	Unknown bool `json:"unknown,omitempty"`
}

// ShortageError 描述空间不足。
type ShortageError struct {
	Report SpaceReport
}

// Error 实现 error，给出预计需要、当前可用、缺口与额外缓存说明。
func (e *ShortageError) Error() string {
	const mib = int64(1 << 20)
	need := (e.Report.NeedBytes + mib - 1) / mib
	available := e.Report.AvailableBytes / mib
	shortfall := (e.Report.ShortfallBytes + mib - 1) / mib
	extra := (e.Report.ExtraCacheBytes + mib - 1) / mib
	return fmt.Sprintf(
		"磁盘空间不足：预计需要 %d MB（含额外副本/缓存约 %d MB），当前可用 %d MB，缺少 %d MB。",
		need, extra, available, shortfall,
	)
}

// nearestExistingDir 从目标路径向上寻找已存在的目录，供磁盘空间探测使用。
func nearestExistingDir(path string) string {
	current := path
	for {
		if info, err := os.Stat(current); err == nil && info.IsDir() {
			return current
		}
		parent := filepath.Dir(current)
		if parent == current || parent == "" {
			return current
		}
		current = parent
	}
}

// CheckSpace 在复制前检查目标路径所在卷是否足以容纳 needBytes + margin。
//
// 返回的 SpaceReport 总是可用；空间不足时返回 *ShortageError。
// 无法读取可用空间时 Sufficient=true 且 Unknown=true（平台不支持探测时保持可用性）。
func CheckSpace(targetPath string, needBytes, marginBytes, extraCacheBytes int64) (SpaceReport, error) {
	if needBytes < 0 {
		needBytes = 0
	}
	if marginBytes < 0 {
		marginBytes = 0
	}
	if extraCacheBytes < 0 {
		extraCacheBytes = 0
	}
	report := SpaceReport{
		NeedBytes:       needBytes + marginBytes,
		MarginBytes:     marginBytes,
		ExtraCacheBytes: extraCacheBytes,
		Sufficient:      true,
	}
	probePath := nearestExistingDir(targetPath)
	available, err := platform.Current.Disk.AvailableBytes(probePath)
	if err != nil {
		report.Unknown = true
		return report, nil
	}
	report.AvailableBytes = available
	if available < report.NeedBytes {
		report.Sufficient = false
		report.ShortfallBytes = report.NeedBytes - available
		return report, &ShortageError{Report: report}
	}
	return report, nil
}

// validateCopyRelative 校验并返回规范化后的核心相对路径。
func validateCopyRelative(rel string) (string, error) {
	normalized, err := artifact.ValidateRelativePath(rel)
	if err != nil || normalized == "" {
		return "", errors.New("核心文件路径无效")
	}
	return normalized, nil
}

// CopyFile 把一个核心文件从 sourceRoot 复制到 targetRoot 的同一相对路径。
//
// 用于：物化实例 core、修复时把下载缓存中的文件同步进实例 core、重建暂存。
// 写入采用「目标目录内临时文件 → fsync → 原子改名」，中途失败不会留下
// 可被误认为完整的数据文件；绝不跟随或覆盖符号链接目标。
func CopyFile(sourceRoot, targetRoot, relative string) error {
	normalized, relErr := validateCopyRelative(relative)
	if relErr != nil {
		return relErr
	}
	source, sourceErr := artifact.ResolveInsideRoot(sourceRoot, normalized)
	if sourceErr != nil {
		return errors.New("核心文件路径无效")
	}
	target, targetErr := artifact.ResolveInsideRoot(targetRoot, normalized)
	if targetErr != nil {
		return errors.New("目标核心文件路径无效")
	}
	sourceInfo, statErr := os.Lstat(source)
	if statErr != nil {
		return errors.New("核心文件不存在")
	}
	if !sourceInfo.Mode().IsRegular() || sourceInfo.Mode()&os.ModeSymlink != 0 {
		return errors.New("核心文件不是普通文件")
	}
	if filepath.Clean(source) == filepath.Clean(target) {
		return nil
	}
	if targetInfo, err := os.Lstat(target); err == nil {
		if targetInfo.Mode()&os.ModeSymlink != 0 || !targetInfo.Mode().IsRegular() {
			return errors.New("目标核心文件不是普通文件，拒绝覆盖")
		}
	}
	dir := filepath.Dir(target)
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return errors.New("无法创建目标核心目录")
	}
	input, openErr := os.Open(source)
	if openErr != nil {
		return errors.New("无法读取核心文件")
	}
	defer input.Close()
	temp, createErr := os.CreateTemp(dir, copyTempSuffix)
	if createErr != nil {
		return errors.New("无法创建核心复制临时文件")
	}
	tempPath := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempPath)
	}
	if _, copyErr := io.Copy(temp, input); copyErr != nil {
		cleanup()
		return errors.New("无法写入核心文件")
	}
	if syncErr := temp.Sync(); syncErr != nil {
		cleanup()
		return errors.New("无法同步核心文件")
	}
	if closeErr := temp.Close(); closeErr != nil {
		_ = os.Remove(tempPath)
		return errors.New("无法关闭核心文件")
	}
	if chmodErr := os.Chmod(tempPath, 0o644); chmodErr != nil {
		_ = os.Remove(tempPath)
		return errors.New("无法设置核心文件权限")
	}
	if renameErr := os.Rename(tempPath, target); renameErr != nil {
		_ = os.Remove(tempPath)
		return errors.New("无法提交核心文件")
	}
	return nil
}

// CopyIndex 复制版本索引；索引不存在时视为空索引，不报错。
func CopyIndex(sourceRoot, targetRoot string) error {
	relative := IndexPath()
	source, resolveErr := artifact.ResolveInsideRoot(sourceRoot, relative)
	if resolveErr != nil {
		return errors.New("版本索引路径无效")
	}
	if _, statErr := os.Stat(source); statErr != nil {
		if os.IsNotExist(statErr) {
			return nil
		}
		return errors.New("无法读取版本索引")
	}
	return CopyFile(sourceRoot, targetRoot, relative)
}

// MaterializeOptions 是独立 core 物化的参数。
type MaterializeOptions struct {
	// SourceRoot 是下载/构建缓存根（数据根）。
	SourceRoot string
	// TargetRoot 是实例自己的 core 根。
	TargetRoot string
	// VersionID 是要物化的版本。
	VersionID string
	// AllowPartial 为 true 时允许源文件缺失（修复/校验入口），仍会写出清单；
	// 此时清单对应的核心必然无法通过完整校验，不会被判定为可启动。
	// 为 false 时任一文件缺失立即失败且不写清单（安装/迁移正式路径）。
	AllowPartial bool
	// MarginBytes 覆盖默认预留余量（0 使用默认 64 MiB）。
	MarginBytes int64
}

// MaterializeVersion 把缓存中的一个版本按清单复制到独立 core。
//
// 返回本次空间预检报告。流程：
//  1. 读取源清单并计算全部必需文件大小；
//  2. 空间预检（不足直接返回 *ShortageError，不创建任何目标文件）；
//  3. 逐文件复制（临时文件 + 原子改名）；
//  4. 严格模式下用 SHA-256 全量校验目标清单；通过后才写清单与索引。
//
// 清单写入是「完成」的唯一标记：复制中途退出时目标没有清单（或旧清单校验失败），
// 下一次调用会重新复制并再次校验，不会把半份 core 当作完整。
func MaterializeVersion(opts MaterializeOptions) (SpaceReport, error) {
	report := SpaceReport{}
	if opts.SourceRoot == "" || opts.TargetRoot == "" || opts.VersionID == "" {
		return report, errors.New("核心物化参数缺失")
	}
	manifest, found, readErr := ReadManifest(opts.SourceRoot, opts.VersionID)
	if readErr != nil {
		return report, errors.New("无法读取安装清单，无法生成实例核心")
	}
	if !found {
		return report, errors.New("安装清单缺失，无法生成实例核心")
	}
	var needBytes int64
	for _, file := range manifest.RequiredFiles() {
		needBytes += file.Size
	}
	margin := opts.MarginBytes
	if margin == 0 {
		margin = defaultMaterializeMarginBytes
	}
	// 独立 core 会在下载缓存之外额外占用一份副本空间；报告用于说明额外缓存开销。
	report, spaceErr := CheckSpace(opts.TargetRoot, needBytes, margin, needBytes)
	if spaceErr != nil {
		return report, spaceErr
	}
	if mkErr := os.MkdirAll(opts.TargetRoot, 0o755); mkErr != nil {
		return report, errors.New("无法创建实例核心目录")
	}
	var firstCopyErr error
	for _, file := range manifest.RequiredFiles() {
		if copyErr := CopyFile(opts.SourceRoot, opts.TargetRoot, file.Path); copyErr != nil {
			if firstCopyErr == nil {
				firstCopyErr = copyErr
			}
			if !opts.AllowPartial {
				return report, fmt.Errorf("复制核心文件 %s 失败：%w", file.Path, copyErr)
			}
		}
	}
	if !opts.AllowPartial {
		if firstCopyErr != nil {
			return report, firstCopyErr
		}
		verify, verifyErr := VerifyManifest(opts.TargetRoot, manifest, VerifyFull)
		if verifyErr != nil {
			return report, fmt.Errorf("无法校验实例核心：%w", verifyErr)
		}
		if !verify.Complete() {
			return report, fmt.Errorf("实例核心校验未通过：%d 个文件异常", len(verify.ProblemFiles()))
		}
	}
	if writeErr := WriteManifest(opts.TargetRoot, manifest); writeErr != nil {
		return report, errors.New("无法写入实例核心安装清单")
	}
	if indexErr := CopyIndex(opts.SourceRoot, opts.TargetRoot); indexErr != nil {
		return report, indexErr
	}
	return report, nil
}

// FormatSpaceMB 把字节数格式化为面向用户的 MB 文本。
func FormatSpaceMB(bytes int64) string {
	if bytes <= 0 {
		return "0 MB"
	}
	mib := int64(1 << 20)
	return fmt.Sprintf("%d MB", (bytes+mib-1)/mib)
}

// SpacePercentUsed 是辅助函数：返回已用百分比（仅诊断，避免 math 包未使用警告时可移除）。
func SpacePercentUsed(available, required int64) int {
	if required <= 0 || available <= 0 {
		return 0
	}
	if available >= required {
		return 0
	}
	shortfall := required - available
	value := math.Ceil(float64(shortfall) * 100 / float64(required))
	if value > 100 {
		return 100
	}
	return int(value)
}
