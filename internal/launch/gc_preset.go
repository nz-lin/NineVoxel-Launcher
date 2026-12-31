// JVM 垃圾回收预设的参数映射与兼容性裁决。
//
// 这个文件只做纯计算：输入预设名、Java 主版本和堆上限，输出要追加的 JVM 参数，
// 或者在「当前 Java 版本无法承载该预设」时返回面向用户的问题说明。
// 把兼容性判断放在启动请求解析阶段（启动进程之前），是为了让不兼容组合
// 以明确的输入错误中止启动，而不是等 JVM 因无法识别参数退出后才暴露。
package launch

import (
	"fmt"
	"strings"
)

// jvmPresetArguments 把持久化的全局 JVM 预设映射为参数列表。
//
// javaMajor 为 0 表示版本未知（探测缓存未命中且版本元数据未声明要求）；
// 此时只输出最保守、各发行版通用的参数形态，不做拒绝判断。
// memoryMB 仅用于 Aikar's Flags 的大堆区间选择（>12GB 使用 16M Region 与
// 更宽的 Young Gen），<=0 时按小堆参数处理。
//
// 返回值第二项非空表示兼容性问题描述，调用方应拒绝本次启动并提示用户。
func jvmPresetArguments(preset string, javaMajor, memoryMB int) ([]string, string) {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "", "standard":
		// 标准预设即 JVM 默认回收策略：不追加任何 GC 参数。
		return nil, ""
	case "aikar":
		if javaMajor > 0 && javaMajor < 8 {
			return nil, fmt.Sprintf(
				"当前 Java 版本（Java %d）不满足 Aikar's Flags 的最低要求（Java 8）。请改用 JVM 默认预设，或为该实例选择 Java 8 及以上运行时。",
				javaMajor)
		}
		return aikarArguments(memoryMB), ""
	case "zgc":
		// ZGC 需要 Java 11+；更低版本不阻断启动，按 JVM 默认回收策略运行，
		// 与设置页弹窗对用户的说明保持一致。
		if args, ok := zgcArguments(javaMajor); ok {
			return args, ""
		}
		return nil, ""
	case "shenandoah":
		// Shenandoah 需要 Java 12+；更低版本同样回退到 JVM 默认回收策略。
		if args, ok := shenandoahArguments(javaMajor); ok {
			return args, ""
		}
		return nil, ""
	default:
		return nil, ""
	}
}

// aikarArguments 返回 Aikar's Flags 参数集。
//
// 12GB 以上堆使用 Aikar 推荐的 16M Region 与 40%~50% Young Gen 区间；
// 其余保持默认的 8M / 30%~40%。
func aikarArguments(memoryMB int) []string {
	regionSize := "8M"
	newSizePercent := "30"
	maxNewSizePercent := "40"
	reservePercent := "20"
	ihop := "15"
	mixedLiveThreshold := "90"
	if memoryMB > 12*1024 {
		regionSize = "16M"
		newSizePercent = "40"
		maxNewSizePercent = "50"
		reservePercent = "15"
		ihop = "20"
		mixedLiveThreshold = "85"
	}
	return []string{
		"-XX:+UseG1GC", "-XX:+ParallelRefProcEnabled", "-XX:MaxGCPauseMillis=200",
		"-XX:+UnlockExperimentalVMOptions", "-XX:+DisableExplicitGC", "-XX:+AlwaysPreTouch",
		"-XX:G1NewSizePercent=" + newSizePercent, "-XX:G1MaxNewSizePercent=" + maxNewSizePercent,
		"-XX:G1HeapRegionSize=" + regionSize, "-XX:G1ReservePercent=" + reservePercent,
		"-XX:G1HeapWastePercent=5", "-XX:G1MixedGCCountTarget=4",
		"-XX:InitiatingHeapOccupancyPercent=" + ihop,
		"-XX:G1MixedGCLiveThresholdPercent=" + mixedLiveThreshold,
		"-XX:G1RSetUpdatingPauseTimePercent=5", "-XX:SurvivorRatio=32",
		"-XX:+PerfDisableSharedMem", "-XX:MaxTenuringThreshold=1",
	}
}

// zgcArguments 按 Java 主版本给出可用的 ZGC 参数：
//   - Java 11~14：ZGC 仍是实验特性，需要 UnlockExperimentalVMOptions；
//   - Java 15~20：ZGC 正式可用，但只有单代；
//   - Java 21~22：默认仍非分代，需要 ZGenerational 才启用分代 ZGC；
//   - Java 23+：分代 ZGC 已默认启用，不再追加开关；
//   - Java 11 以下：不支持 ZGC，返回 ok=false 由调用方回退到 JVM 默认。
func zgcArguments(javaMajor int) ([]string, bool) {
	switch {
	case javaMajor > 0 && javaMajor < 11:
		return nil, false
	case javaMajor >= 11 && javaMajor <= 14:
		return []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+UseZGC"}, true
	case javaMajor >= 21 && javaMajor <= 22:
		return []string{"-XX:+UseZGC", "-XX:+ZGenerational"}, true
	default:
		return []string{"-XX:+UseZGC"}, true
	}
}

// shenandoahArguments 按 Java 主版本给出 Shenandoah 参数：
//   - Java 12~14：实验特性，需要 UnlockExperimentalVMOptions；
//   - Java 15+：正式特性，直接追加开关；
//   - Java 12 以下：不支持，返回 ok=false 由调用方回退到 JVM 默认。
//
// Shenandoah 并非所有 JDK 发行版都包含（如 Oracle JDK 不含），
// 这里只能做版本判断，发行版差异留给 JVM 启动阶段的报错。
func shenandoahArguments(javaMajor int) ([]string, bool) {
	switch {
	case javaMajor > 0 && javaMajor < 12:
		return nil, false
	case javaMajor >= 12 && javaMajor <= 14:
		return []string{"-XX:+UnlockExperimentalVMOptions", "-XX:+UseShenandoahGC"}, true
	default:
		return []string{"-XX:+UseShenandoahGC"}, true
	}
}

// resolvePresetJavaMajor 估算本次启动实际使用的 Java 主版本，用于 GC 预设兼容性判断。
//
// 优先级：
//  1. 探测缓存（用户刚在设置页或实例页校验过该 Java 可执行文件，结果含真实主版本）；
//  2. 版本元数据声明的 Java 要求（实例有独立 core 时只读实例 core）。
//
// 两者都拿不到时返回 0，由 jvmPresetArguments 按「版本未知」的保守策略处理。
func resolvePresetJavaMajor(javaPath string, hasInstance bool, config InstanceLaunchConfig, versionID string) int {
	if strings.TrimSpace(javaPath) != "" {
		if cached, ok := lookupCachedJavaProbe(javaPath); ok && cached.MajorVersion > 0 {
			return cached.MajorVersion
		}
	}
	if hasInstance {
		return requiredJavaMajorForConfig(config, versionID)
	}
	return requiredJavaMajorFor(versionID)
}
