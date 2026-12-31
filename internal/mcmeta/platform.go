// Package mcmeta 提供 Minecraft 版本元数据的共享纯规则。
//
// 本包只做无副作用的计算：平台事实映射、规则条件判定、Maven 坐标到路径的
// 推导，以及继承链上库条目的变体裁决。它不读写文件、不访问网络，供
// internal/launch（启动参数构建）与 internal/version（安装计划与元数据）
// 共同依赖，避免同一份 Mojang 元数据在两处各写一套规则而产生行为漂移。
package mcmeta

import (
	"runtime"
	"strings"
)

// Platform 描述当前运行平台的规则判定事实。
type Platform struct {
	// OSName 为 Mojang 口径的系统名：windows / osx / linux。
	OSName string

	// ArchNames 为架构别名集合（x86_64 / x64 / amd64、arm64 / aarch64 等）。
	ArchNames []string

	// ArchToken 为 natives classifier 占位符 ${arch} 的替换值："64" 或 "32"。
	ArchToken string
}

// CurrentPlatform 返回当前进程所在平台的规则判定事实。
//
// 映射口径与 Mojang 版本元数据一致：darwin→osx，其余非 windows 按 linux；
// 架构同时收录官方写法与常见别名，避免同一份元数据判定不一致。
func CurrentPlatform() Platform {
	platform := Platform{OSName: "linux", ArchToken: "64"}
	switch runtime.GOOS {
	case "windows":
		platform.OSName = "windows"
	case "darwin":
		platform.OSName = "osx"
	}
	switch runtime.GOARCH {
	case "amd64":
		platform.ArchNames = []string{"x86_64", "x64", "amd64"}
	case "386":
		platform.ArchNames = []string{"x86", "i386"}
		platform.ArchToken = "32"
	case "arm64":
		platform.ArchNames = []string{"arm64", "aarch64"}
	default:
		platform.ArchNames = []string{runtime.GOARCH}
	}
	return platform
}

// CurrentOSName 返回 Mojang 口径的当前系统名。
func CurrentOSName() string { return CurrentPlatform().OSName }

// CurrentArchName 返回 Mojang 口径的当前主架构名。
func CurrentArchName() string {
	platform := CurrentPlatform()
	if len(platform.ArchNames) == 0 {
		return ""
	}
	return platform.ArchNames[0]
}

// MatchesArch 报告 arch 是否与当前平台架构匹配（忽略大小写，接受别名）。
func (p Platform) MatchesArch(arch string) bool {
	arch = strings.TrimSpace(arch)
	if arch == "" {
		return true
	}
	for _, candidate := range p.ArchNames {
		if strings.EqualFold(candidate, arch) {
			return true
		}
	}
	return false
}

// MatchCondition 判定一条规则条件是否命中当前平台。
//
// 参数 osName/osArch/osVersion 为空表示未声明该条件；features 中每个声明的
// 特性都要求 featureEnabled(name) 与期望值一致。
//
// 返回值 unsupported 为 true 表示规则含当前无法判定的条件（如 os.version）：
// 此时 matched 恒为 false，由调用方决定是否记警告。
func (p Platform) MatchCondition(
	osName, osArch, osVersion string,
	features map[string]bool,
	featureEnabled func(string) bool,
) (matched bool, unsupported bool) {
	if strings.TrimSpace(osVersion) != "" {
		return false, true
	}
	if osName != "" && !strings.EqualFold(strings.TrimSpace(osName), p.OSName) {
		return false, false
	}
	if osArch != "" && !p.MatchesArch(osArch) {
		return false, false
	}
	for name, wanted := range features {
		enabled := false
		if featureEnabled != nil {
			enabled = featureEnabled(name)
		}
		if enabled != wanted {
			return false, false
		}
	}
	return true, false
}
