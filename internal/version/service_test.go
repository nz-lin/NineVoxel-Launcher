package version

// svc 是版本包单测共享的模块实例。
//
// 测试串行执行：各用例在 setupTestDataRoot 里重置数据根与内存快照，
// 与生产路径「组合根构造一份实例」的语义一致。
var svc = New(Deps{})

// setTestDataRoot 注入/清除单测的数据根提供者。
func setTestDataRoot(provider DataRootProvider) {
	svc.stateMu.Lock()
	svc.dataRoot = provider
	svc.stateMu.Unlock()
}
