package loader

import (
	"os"
	"strings"
)

// legacyFMLBaseURL 是旧版 FML 运行库地址。
// Forge 1.5.2 的 FML 会从游戏目录 lib/ 加载这些固定文件，而不是从核心 classpath 的
// libraries/ 查找；清单按通用启动器使用的文件名与 SHA-1 固定。
//
// 启动器不随仓库或安装包分发这些第三方运行库，只在安装或修复 Forge 1.5.2 时下载到
// 核心缓存，并校验大小与 SHA-1 后复制到实例 .minecraft/lib/。
// 可通过环境变量 NINEVOXEL_LEGACY_FML_BASE_URL 切换到其他镜像。
const legacyFMLBaseURL = "https://file.ninevoxel.ninezhou.com/fmllibs/"

// LegacyFMLFile 是旧版 Forge 需要落到实例 .minecraft/lib/ 的兼容运行库。
//
// 目标路径放在核心的 legacy-fml 子目录中以便进入核心清单、校验、修复和重建；
// 实例启动前再从核心复制到游戏目录 lib/。缓存与核心目标使用同一个相对路径。
type LegacyFMLFile struct {
	Name          string
	URL           string
	SHA1          string
	Size          int64
	TargetRelPath string
}

var forge152LegacyFML = []LegacyFMLFile{
	{
		Name: "argo-small-3.2.jar", SHA1: "58912ea2858d168c50781f956fa5b59f0f7c6b51", Size: 91333,
	},
	{
		Name: "guava-14.0-rc3.jar", SHA1: "931ae21fa8014c3ce686aaa621eae565fefb1a6a", Size: 2189140,
	},
	{
		Name: "asm-all-4.1.jar", SHA1: "054986e962b88d8660ae4566475658469595ef58", Size: 214592,
	},
	{
		Name: "bcprov-jdk15on-148.jar", SHA1: "960dea7c9181ba0b17e8bab0c06a43f0a5f04e65", Size: 2318161,
	},
	{
		Name: "deobfuscation_data_1.5.2.zip", SHA1: "446e55cd986582c70fcf12cb27bc00114c5adfd9", Size: 201404,
	},
	{
		Name: "scala-library.jar", SHA1: "458d046151ad179c85429ed7420ffb1eaf6ddf85", Size: 7114640,
	},
}

// LegacyFMLGameLibraries 返回某版本的旧版 FML 兼容文件。目前只支持 1.5.2；
// 其它版本返回 nil，调用方不应据此改变普通 Forge 流程。
func LegacyFMLGameLibraries(minecraftVersion string) []LegacyFMLFile {
	if strings.TrimSpace(minecraftVersion) != "1.5.2" {
		return nil
	}
	baseURL := strings.TrimSpace(os.Getenv("NINEVOXEL_LEGACY_FML_BASE_URL"))
	if baseURL == "" {
		baseURL = legacyFMLBaseURL
	}
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	result := make([]LegacyFMLFile, len(forge152LegacyFML))
	for index, item := range forge152LegacyFML {
		item.URL = baseURL + item.Name
		item.TargetRelPath = "libraries/legacy-fml/1.5.2/" + item.Name
		result[index] = item
	}
	return result
}
