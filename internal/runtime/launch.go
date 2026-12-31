package runtime

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
)

// ResolveRuntimeExecutable returns the absolute Java executable path for a
// runtime ID. Callers must keep the result in the backend and must not render
// or persist it in a frontend DTO.
func (s *Service) ResolveRuntimeExecutable(runtimeID string) (string, error) {
	id := strings.TrimSpace(runtimeID)
	if id == "" {
		return "", errors.New("未选择 Java 运行时")
	}

	row, findErr := s.findRuntimeRow(context.Background(), id)
	if findErr != nil {
		return "", errors.New("无法读取 Java 运行时记录")
	}
	if row != nil {
		if row.Kind == SourceDownloaded {
			directory, dirErr := managedRuntimeDir(*row)
			if dirErr != nil {
				return "", errors.New("Java 运行时目录不可用")
			}
			executable := filepath.Join(directory, "bin", javaExecutableName())
			if !isRegularExecutable(executable) && goruntime.GOOS == "darwin" {
				// 兼容修复前安装的 macOS 运行时：旧布局是 <dir>/Contents/Home/bin/java。
				legacy := filepath.Join(directory, "Contents", "Home", "bin", javaExecutableName())
				if isRegularExecutable(legacy) {
					executable = legacy
				}
			}
			if !isRegularExecutable(executable) {
				return "", errors.New("Java 运行时文件已缺失，请重新安装")
			}
			return executable, nil
		}
	}

	if row != nil && row.Kind == SourceLocal {
		// 手动绑定的本机 Java：路径保存在后端私有映射中，可直接按 runtimeId 解析。
		path, ok, pathErr := s.localJavaPath(id)
		if pathErr != nil {
			return "", errors.New("无法读取本机 Java 绑定")
		}
		if !ok {
			return "", errors.New("找不到该 Java 运行时，请重新绑定")
		}
		if !isRegularExecutable(path) {
			return "", errors.New("本机 Java 文件已缺失，请重新绑定")
		}
		return path, nil
	}
	return "", errors.New("找不到该 Java 运行时，请重新选择")
}

// isRegularExecutable 判断路径存在且为非空普通文件。
func isRegularExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// ResolveSelectedRuntimeExecutable resolves the runtime currently selected in
// RuntimeService. It is used only when no explicit instance/global Java path is
// configured.
func (s *Service) ResolveSelectedRuntimeExecutable() (string, error) {
	id, appErr := s.selectedRuntimeID(context.Background())
	if appErr != nil {
		return "", errors.New("无法读取已选 Java 运行时")
	}
	if strings.TrimSpace(id) == "" {
		return "", errors.New("尚未选择 Java 运行时")
	}
	return s.ResolveRuntimeExecutable(id)
}

// runtimeCandidate 是选型时使用的运行时摘要。
//
// 抽成独立类型是为了让选型逻辑可以脱离数据库与文件系统做单元测试：
// 「挑哪个 Java」是纯函数，不该被探测与路径解析拖住。
type runtimeCandidate struct {
	// id 为运行时标识。
	id string
	// major 为大版本号。
	major int
	// full 为完整版本号，用于同大版本内比较。
	full string
}

// ResolveRuntimeExecutableForMajor 按版本要求的 Java 大版本挑选运行时。
//
// 为什么需要它：用户通常不会手动配置全局 Java，而「已选运行时」可能恰好是
// 另一个版本装的那个——用 Java 25 跑要求 Java 8 的 1.7.10 会直接崩。
// 版本 JSON 里的 `javaVersion.majorVersion` 是权威要求，据此匹配最省心。
func (s *Service) ResolveRuntimeExecutableForMajor(major int) (string, error) {
	if major <= 0 {
		return "", errors.New("版本未声明 Java 大版本要求")
	}
	rows, appErr := s.installedRuntimeRows(context.Background())
	if appErr != nil {
		return "", errors.New("无法读取已安装的 Java 运行时")
	}

	selectedID, _ := s.selectedRuntimeID(context.Background())
	candidates := make([]runtimeCandidate, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, runtimeCandidate{
			id:    row.ID,
			major: row.MajorVersion,
			full:  row.FullVersion,
		})
	}

	picked := pickRuntimeForMajor(candidates, strings.TrimSpace(selectedID), major)
	if picked == "" {
		return "", errors.New("未找到满足该版本要求的 Java，请在 Java 管理器中安装")
	}
	return s.ResolveRuntimeExecutable(picked)
}

// ResolveRuntimeExecutableExactMajor 严格按版本声明的大版本选择启动器管理的
// Java 运行时：只接受 major 完全相等的运行时，不会静默用更高版本替代。
//
// 启动/安装链路使用本函数，缺失要求的大版本时返回可操作错误，由前端提示
// 用户下载对应版本（autoDownloadJava=true 时进入该大版本的真实下载流程）。
func (s *Service) ResolveRuntimeExecutableExactMajor(major int) (string, error) {
	if major <= 0 {
		return "", errors.New("版本未声明 Java 大版本要求")
	}
	rows, appErr := s.installedRuntimeRows(context.Background())
	if appErr != nil {
		return "", errors.New("无法读取已安装的 Java 运行时")
	}
	selectedID, _ := s.selectedRuntimeID(context.Background())
	candidates := make([]runtimeCandidate, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, runtimeCandidate{id: row.ID, major: row.MajorVersion, full: row.FullVersion})
	}
	picked := pickExactRuntimeForMajor(candidates, strings.TrimSpace(selectedID), major)
	if picked == "" {
		return "", fmt.Errorf("未找到 Java %d 运行时，请先下载或指定 Java %d", major, major)
	}
	return s.ResolveRuntimeExecutable(picked)
}

// ResolveRuntimeExecutableForInstaller 为加载器安装器选择 Java。
//
// Java 16 不是 LTS，官方下载列表默认不提供且用户常只有 17/21。Java 16 的
// class 文件可由更高版本运行，因此仅对 16 允许“16 优先，否则取不低于 16 的
// 最小兼容版本”。其它大版本保持精确匹配，避免掩盖 processor 的版本要求。
// 该宽松策略只用于安装器，不改变游戏启动的严格 Java 要求。
func (s *Service) ResolveRuntimeExecutableForInstaller(major int) (string, error) {
	if major != 16 {
		return s.ResolveRuntimeExecutableExactMajor(major)
	}
	rows, appErr := s.installedRuntimeRows(context.Background())
	if appErr != nil {
		return "", errors.New("无法读取已安装的 Java 运行时")
	}
	selectedID, _ := s.selectedRuntimeID(context.Background())
	candidates := make([]runtimeCandidate, 0, len(rows))
	for _, row := range rows {
		candidates = append(candidates, runtimeCandidate{
			id: row.ID, major: row.MajorVersion, full: row.FullVersion,
		})
	}
	picked := pickInstallerRuntimeForMajor(candidates, strings.TrimSpace(selectedID), major)
	if picked == "" {
		return "", fmt.Errorf("未找到 Java 16 或更高的兼容运行时，请安装 Java 16 或 Java 17")
	}
	return s.ResolveRuntimeExecutable(picked)
}

// pickInstallerRuntimeForMajor 是安装器 Java 选型的纯函数部分，便于测试。
func pickInstallerRuntimeForMajor(candidates []runtimeCandidate, selectedID string, major int) string {
	if major == 16 {
		return pickRuntimeForMajor(candidates, selectedID, major)
	}
	return pickExactRuntimeForMajor(candidates, selectedID, major)
}

// pickExactRuntimeForMajor 只接受大版本完全相等的候选；没有时返回空串。
// 同大版本多个候选时优先当前已选，其次版本号更高的。
func pickExactRuntimeForMajor(candidates []runtimeCandidate, selectedID string, major int) string {
	if major <= 0 {
		return ""
	}
	picked := ""
	pickedFull := ""
	for _, candidate := range candidates {
		if candidate.major != major {
			continue
		}
		if selectedID != "" && candidate.id == selectedID {
			return candidate.id
		}
		if picked == "" || compareJavaFullVersion(candidate.full, pickedFull) > 0 {
			picked = candidate.id
			pickedFull = candidate.full
		}
	}
	return picked
}

// pickRuntimeForMajor 从候选中挑选最合适的大版本；无合适项时返回空串。
//
// 匹配规则：
//  1. 优先取大版本完全相等的；多个时优先「当前已选」，其次取版本号最高的；
//  2. 没有完全相等时，取「大于要求的最小大版本」——Java 向后兼容，
//     用 21 跑要求 17 的游戏通常可用，但**绝不能用低于要求的版本**；
//  3. 都不满足时返回空串，由调用方给出可操作提示。
//
// 参数 selectedID 为用户当前选中的运行时；空表示未选。
func pickRuntimeForMajor(candidates []runtimeCandidate, selectedID string, major int) string {
	if major <= 0 || len(candidates) == 0 {
		return ""
	}

	// 第一轮：完全相等。
	exact := ""
	exactFull := ""
	for _, candidate := range candidates {
		if candidate.major != major {
			continue
		}
		if candidate.id == selectedID {
			return candidate.id
		}
		if exact == "" || compareJavaFullVersion(candidate.full, exactFull) > 0 {
			exact = candidate.id
			exactFull = candidate.full
		}
	}
	if exact != "" {
		return exact
	}

	// 第二轮：大于要求的最小版本。
	higher := ""
	higherMajor := 0
	higherFull := ""
	for _, candidate := range candidates {
		if candidate.major <= major {
			continue
		}
		if higher == "" || candidate.major < higherMajor ||
			(candidate.major == higherMajor && compareJavaFullVersion(candidate.full, higherFull) > 0) {
			higher = candidate.id
			higherMajor = candidate.major
			higherFull = candidate.full
		}
	}
	return higher
}

// compareJavaFullVersion 比较两段 Java 完整版本号（`21.0.1` 或 `21.0.1+12`）。
//
// 返回负数表示 left 更小，0 表示相等，正数表示更大。
// 只比较开头的连续数字段：`+12` 这类构建号与 `LTS` 后缀不影响选型，
// 直接忽略可以避免为它们引入一套完整的版本解析。
func compareJavaFullVersion(left, right string) int {
	leftParts := javaVersionNumberParts(left)
	rightParts := javaVersionNumberParts(right)
	for index := 0; index < len(leftParts) || index < len(rightParts); index++ {
		leftValue := 0
		if index < len(leftParts) {
			leftValue = leftParts[index]
		}
		rightValue := 0
		if index < len(rightParts) {
			rightValue = rightParts[index]
		}
		if leftValue != rightValue {
			if leftValue < rightValue {
				return -1
			}
			return 1
		}
	}
	return 0
}

// javaVersionNumberParts 提取版本号开头的连续数字段。
//
// `+` 之后是构建号（`21.0.1+12` 的 `12`），不参与选型比较：
// 同一大版本的两个补丁版本不该因为构建号不同而分出高下。
// 遇到第一个非数字段同样停止。
func javaVersionNumberParts(version string) []int {
	trimmed := version
	if index := strings.IndexByte(trimmed, '+'); index >= 0 {
		trimmed = trimmed[:index]
	}
	segments := strings.FieldsFunc(trimmed, func(char rune) bool {
		return char == '.' || char == '-' || char == '_'
	})
	result := make([]int, 0, len(segments))
	for _, segment := range segments {
		value := 0
		for _, char := range segment {
			if char < '0' || char > '9' {
				return result
			}
			value = value*10 + int(char-'0')
		}
		result = append(result, value)
	}
	return result
}
