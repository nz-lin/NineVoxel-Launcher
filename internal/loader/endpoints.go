package loader

// 加载器官方元数据与 Maven 仓库的根地址集中定义。
//
// 同一地址此前在 metadata.go / profile.go / capability_index.go /
// quilt_profile.go / installer.go / forge_install.go / forge_legacy.go /
// metadata_source.go 各写一份，改地址需要多点同步；统一收口到本文件。
const (
	// Fabric 元数据根（v2 API）。
	fabricMetaBase = "https://meta.fabricmc.net/v2"
	// Quilt 元数据根（v3 API）。
	quiltMetaBase = "https://meta.quiltmc.org/v3"

	// 原版与加载器 profile 端点（Fabric/Quilt 共用结构）。
	fabricLoaderBase  = fabricMetaBase + "/versions/loader/"
	quiltLoaderBase   = quiltMetaBase + "/versions/loader/"
	fabricGameListURL = fabricMetaBase + "/versions/game"
	quiltGameListURL  = quiltMetaBase + "/versions/game"

	// Forge / NeoForge Maven 仓库基址（以 / 结尾，便于直接拼接相对路径）。
	forgeMavenBase    = "https://maven.minecraftforge.net/"
	neoForgeMavenBase = "https://maven.neoforged.net/releases/"

	forgeMavenMetadataURL     = forgeMavenBase + "net/minecraftforge/forge/maven-metadata.xml"
	neoForgeMetadataURL       = neoForgeMavenBase + "net/neoforged/neoforge/maven-metadata.xml"
	neoForgeLegacyMetadataURL = neoForgeMavenBase + "net/neoforged/forge/maven-metadata.xml"
	forgePromotionsURL        = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	minecraftLibrariesBase    = "https://libraries.minecraft.net/"
	bmclForgePromotionsURL    = "https://bmclapi2.bangbang93.com/forge/promos"
)

// processor maven 仓库候选：Forge 与 NeoForge 互为 fork，按优先级回退。
var (
	forgeProcessorMavenBases = []string{
		forgeMavenBase,
		neoForgeMavenBase,
	}
	neoforgeProcessorMavenBases = []string{
		neoForgeMavenBase,
		forgeMavenBase,
	}
)
