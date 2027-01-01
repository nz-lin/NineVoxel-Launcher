package loader

// CheckInstallTarget 在创建实例、切换加载器或开始安装前检查目标的静态能力。
//
// 只做不依赖网络的确定性判定；需要官方元数据才能判断的条件仍由 prepare/plan
// 阶段返回具体错误。提供者可通过 TargetChecker 追加自己的静态限制。
func CheckInstallTarget(kind Kind, minecraftVersion, loaderVersion string) *Error {
	if _, err := VersionID(kind, minecraftVersion, loaderVersion); err != nil {
		return inputError(err.Error())
	}
	if checkErr := checkTargetWithProvider(kind, minecraftVersion, loaderVersion); checkErr != nil {
		return checkErr
	}
	return nil
}
