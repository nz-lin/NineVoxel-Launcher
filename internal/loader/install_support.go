package loader

// CheckInstallTarget 在创建实例、切换加载器或开始安装前检查目标的静态能力。
//
// 只做不依赖网络的确定性判定；需要官方元数据才能判断的条件仍由 prepare/plan
// 阶段返回具体错误。当前明确不可安装的是官方 Maven 不提供 installer 的
// Forge 1.1–1.5.1，提前拦截可避免创建后必然失败并反复重试。
func CheckInstallTarget(kind Kind, minecraftVersion, loaderVersion string) *Error {
	if _, err := VersionID(kind, minecraftVersion, loaderVersion); err != nil {
		return inputError(err.Error())
	}
	if kind == KindForge {
		if message, unsupported := forgeInstallUnsupported(minecraftVersion); unsupported {
			return unavailableError(message)
		}
	}
	return nil
}
