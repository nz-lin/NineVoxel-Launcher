package runtime

// supportedRuntimeVersions 是 Java 管理器手动下载列表使用的版本集合。
//
// 对齐 Mojang `java-runtime` 实际使用的五个大版本：8（jre-legacy）、
// 16（alpha）、17（beta/gamma）、21（delta）、25（epsilon）。Java 11 虽然
// 是 Zulu 的 LTS，但 Minecraft 版本元数据不会要求它，因此不出现在手动列表里。
var supportedRuntimeVersions = []int{25, 21, 17, 16, 8}

// GetSupportedRuntimeVersions 返回 Java 管理器可手动安装的大版本列表。
//
// 返回副本，避免调用方修改包级状态。
func GetSupportedRuntimeVersions() []int {
	return append([]int(nil), supportedRuntimeVersions...)
}
