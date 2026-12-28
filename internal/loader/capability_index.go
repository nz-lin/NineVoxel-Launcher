package loader

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"strings"

	"example.com/ninevoxel/launcher/internal/loadercap"
)

const (
	fabricGameVersionsURL     = "https://meta.fabricmc.net/v2/versions/game"
	quiltGameVersionsURL      = "https://meta.quiltmc.org/v3/versions/game"
	neoForgeMetadataURL       = "https://maven.neoforged.net/releases/net/neoforged/neoforge/maven-metadata.xml"
	neoForgeLegacyMetadataURL = "https://maven.neoforged.net/releases/net/neoforged/forge/maven-metadata.xml"
)

// BuildLoaderCapabilityIndex 用官方目录生成本构建的“Minecraft 版本→加载器类型”
// 快照。它不保存加载器版本列表；快照只用于同步展示可选项和产品能力边界。
//
// Fabric/Quilt 的“games”接口一次返回兼容游戏版本集合；Forge/NeoForge 使用
// 全局 Maven 元数据按坐标分组。生成失败会返回错误，由构建命令决定回退旧快照。
func BuildLoaderCapabilityIndex(ctx context.Context, minecraftVersions []string) (loadercap.Snapshot, error) {
	cacheRoot, cacheErr := os.MkdirTemp("", "ninevoxel-loader-capabilities-")
	if cacheErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("创建构建期加载器缓存目录失败: %w", cacheErr)
	}
	defer os.RemoveAll(cacheRoot)

	fabricGame, err := fetchBulkLoaderGameVersions(ctx, cacheRoot, KindFabric, fabricGameVersionsURL)
	if err != nil {
		return loadercap.Snapshot{}, fmt.Errorf("读取 Fabric 游戏版本目录失败: %w", err)
	}
	quiltGame, err := fetchBulkLoaderGameVersions(ctx, cacheRoot, KindQuilt, quiltGameVersionsURL)
	if err != nil {
		return loadercap.Snapshot{}, fmt.Errorf("读取 Quilt 游戏版本目录失败: %w", err)
	}

	forgeBody, _, fetchErr := fetchMetadataDocument(ctx, cacheRoot, KindForge, "", "capability-maven-metadata",
		forgeMavenMetadataURL, metadataMaxListBytes)
	if fetchErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("读取 Forge 官方版本目录失败: %w", fetchErr)
	}
	forgeCoordinates, parseErr := parseForgeMavenMetadata(forgeBody)
	if parseErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("解析 Forge 官方版本目录失败: %w", parseErr)
	}

	neoBody, _, neoFetchErr := fetchMetadataDocument(ctx, cacheRoot, KindNeoForge, "", "capability-maven-metadata",
		neoForgeMetadataURL, metadataMaxListBytes)
	if neoFetchErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("读取 NeoForge 官方版本目录失败: %w", neoFetchErr)
	}
	var neoMetadata mavenMetadata
	if xmlErr := xml.Unmarshal(neoBody, &neoMetadata); xmlErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("解析 NeoForge 官方版本目录失败: %w", xmlErr)
	}
	legacyNeoBody, _, legacyNeoErr := fetchMetadataDocument(ctx, cacheRoot, KindNeoForge, "", "capability-legacy-maven-metadata",
		neoForgeLegacyMetadataURL, metadataMaxListBytes)
	if legacyNeoErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("读取 NeoForge 1.20.1 官方版本目录失败: %w", legacyNeoErr)
	}
	var legacyNeoMetadata mavenMetadata
	if xmlErr := xml.Unmarshal(legacyNeoBody, &legacyNeoMetadata); xmlErr != nil {
		return loadercap.Snapshot{}, fmt.Errorf("解析 NeoForge 1.20.1 官方版本目录失败: %w", xmlErr)
	}

	snapshot := loadercap.Snapshot{
		SchemaVersion: 1,
		Versions:      make(map[string]loadercap.VersionCapability, len(minecraftVersions)),
	}
	for _, minecraftVersion := range minecraftVersions {
		capability := loadercap.VersionCapability{
			Loaders: make([]string, 0, 4),
			Blocked: make(map[string]string, 4),
		}
		add := func(loader string, available bool, reason string) {
			if available {
				capability.Loaders = append(capability.Loaders, loader)
			} else {
				capability.Blocked[loader] = reason
			}
		}
		add("fabric", fabricGame[minecraftVersion], loadercap.BlockNoOfficialBuild)
		add("quilt", quiltGame[minecraftVersion], loadercap.BlockNoOfficialBuild)

		if _, unsupported := forgeInstallUnsupported(minecraftVersion); unsupported {
			add("forge", false, loadercap.BlockForgeLegacyUnsupported)
		} else {
			add("forge", forgeMetadataSupports(forgeCoordinates, minecraftVersion), loadercap.BlockNoOfficialBuild)
		}
		neoCoordinates := neoMetadata.Versions
		if minecraftVersion == "1.20.1" {
			neoCoordinates = legacyNeoMetadata.Versions
		}
		add("neoforge", neoForgeMetadataSupports(neoCoordinates, minecraftVersion), loadercap.BlockNoOfficialBuild)
		snapshot.Versions[minecraftVersion] = capability
	}
	return snapshot, nil
}

func fetchBulkLoaderGameVersions(ctx context.Context, cacheRoot string, kind Kind, endpoint string) (map[string]bool, error) {
	body, _, fetchErr := fetchMetadataDocument(ctx, cacheRoot, kind, "", "capability-game-versions",
		endpoint, metadataMaxListBytes)
	if fetchErr != nil {
		return nil, fetchErr
	}
	var entries []struct {
		Version string `json:"version"`
	}
	if jsonErr := json.Unmarshal(body, &entries); jsonErr != nil {
		return nil, jsonErr
	}
	result := make(map[string]bool, len(entries))
	for _, entry := range entries {
		if version := strings.TrimSpace(entry.Version); version != "" {
			result[version] = true
		}
	}
	return result, nil
}

func forgeMetadataSupports(coordinates []string, minecraftVersion string) bool {
	prefix := minecraftVersion + "-"
	for _, coordinate := range coordinates {
		if !strings.HasPrefix(coordinate, prefix) {
			continue
		}
		version := strings.TrimPrefix(coordinate, prefix)
		if version == "" {
			continue
		}
		if _, err := validateLoaderVersion(version); err == nil {
			return true
		}
	}
	return false
}

func neoForgeMetadataSupports(coordinates []string, minecraftVersion string) bool {
	_, prefix, _, supported := neoForgeCatalog(minecraftVersion)
	if !supported {
		return false
	}
	for _, coordinate := range coordinates {
		if !strings.HasPrefix(coordinate, prefix) {
			continue
		}
		suffix := strings.TrimPrefix(coordinate, prefix)
		if suffix == "" || strings.Contains(suffix, ".") {
			continue
		}
		if _, err := validateLoaderVersion(suffix); err == nil {
			return true
		}
	}
	return false
}
