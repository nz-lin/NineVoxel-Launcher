// 本文件在 Quilt 官方没有提供成品 profile JSON 时，用官方加载器元数据组装
// 等价的客户端安装配置。
//
// 背景：Quilt Meta 的 /v3/versions/loader/{mc}/{loader} 会返回 loader 坐标与
// launcherMeta（v2：客户端主类、client/common 依赖库、最低 Java 版本）；而
// /profile/json 是另一个预生成产物，新版本组合可能暂时 404（例如实测
// Minecraft 26.4.1 + Quilt 0.30.2）。只要上述官方元数据完整，就可以按官方
// profile 的同一结构组装启动配置，不应把组合宣告为不可用。
//
// 安全边界：只接收本文件解析出的字段，库下载地址仍由 normalizeProfileLibraries
// 逐项校验允许的 HTTPS 主机并补齐 SHA-1/大小；不信任元数据里的任意额外字段。
package loader

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"example.com/ninevoxel/launcher/internal/source"
)

const (
	// quiltLoaderMavenBase 是官方加载器 jar 的 Maven 仓库根地址。
	quiltLoaderMavenBase = "https://maven.quiltmc.org/repository/release/"
	// quiltLoaderMavenPrefix 用于确认元数据给出的仓库坐标确实是 Quilt Loader。
	quiltLoaderMavenPrefix = "org.quiltmc:quilt-loader:"
)

type quiltLoaderMetadataDocument struct {
	Loader struct {
		Maven   string `json:"maven"`
		Version string `json:"version"`
	} `json:"loader"`
	LauncherMeta struct {
		Version   int `json:"version"`
		Libraries struct {
			Client []quiltProfileLibrary `json:"client"`
			Common []quiltProfileLibrary `json:"common"`
		} `json:"libraries"`
		MainClass struct {
			Client string `json:"client"`
		} `json:"mainClass"`
		MinJavaVersion int `json:"min_java_version"`
	} `json:"launcherMeta"`
}

type quiltProfileLibrary struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type quiltAssembledProfile struct {
	ID           string                `json:"id"`
	InheritsFrom string                `json:"inheritsFrom"`
	Type         string                `json:"type"`
	MainClass    string                `json:"mainClass"`
	Arguments    quiltProfileArguments `json:"arguments"`
	Libraries    []quiltProfileLibrary `json:"libraries"`
}

type quiltProfileArguments struct {
	Game []json.RawMessage `json:"game"`
	JVM  []string          `json:"jvm"`
}

// quiltLoaderMetadataEndpoint 返回加载器元数据地址（与版本目录使用的是同一资源）。
func quiltLoaderMetadataEndpoint(minecraftVersion, loaderVersion string) string {
	return quiltLoaderBase +
		url.PathEscape(minecraftVersion) + "/" + url.PathEscape(loaderVersion)
}

// assembleQuiltProfileFromLoaderMetadata 把官方加载器元数据转换为客户端 profile。
//
// 只接受 launcherMeta 版本 2（当前官方发布的格式）。任何字段缺失都返回错误，
// 由调用方转成可读提示，绝不拼出半份配置。
func assembleQuiltProfileFromLoaderMetadata(minecraftVersion, loaderVersion string, body []byte) ([]byte, error) {
	var metadata quiltLoaderMetadataDocument
	if err := json.Unmarshal(body, &metadata); err != nil {
		return nil, errors.New("Quilt 加载器元数据格式不正确")
	}
	expectedMaven := quiltLoaderMavenPrefix + loaderVersion
	if strings.TrimSpace(metadata.Loader.Maven) != expectedMaven ||
		(strings.TrimSpace(metadata.Loader.Version) != "" && strings.TrimSpace(metadata.Loader.Version) != loaderVersion) {
		return nil, errors.New("Quilt 加载器元数据与所选版本不匹配")
	}
	if metadata.LauncherMeta.Version != 2 {
		return nil, errors.New("Quilt 加载器元数据版本不受支持")
	}
	mainClass := strings.TrimSpace(metadata.LauncherMeta.MainClass.Client)
	if mainClass == "" {
		return nil, errors.New("Quilt 加载器元数据缺少客户端主类")
	}
	common := metadata.LauncherMeta.Libraries.Common
	client := metadata.LauncherMeta.Libraries.Client
	if len(common) == 0 && len(client) == 0 {
		return nil, errors.New("Quilt 加载器元数据缺少依赖库")
	}

	seen := make(map[string]bool, len(common)+len(client)+1)
	libraries := make([]quiltProfileLibrary, 0, len(common)+len(client)+1)
	for _, library := range append(append([]quiltProfileLibrary{}, common...), client...) {
		name := strings.TrimSpace(library.Name)
		libraryURL := strings.TrimSpace(library.URL)
		if name == "" || libraryURL == "" || seen[name] {
			continue
		}
		seen[name] = true
		libraries = append(libraries, quiltProfileLibrary{Name: name, URL: libraryURL})
	}
	// 官方生成的 profile 会把加载器 jar 本身列为最后一个库。
	if !seen[expectedMaven] {
		libraries = append(libraries, quiltProfileLibrary{Name: expectedMaven, URL: quiltLoaderMavenBase})
	}
	if len(libraries) == 0 {
		return nil, errors.New("Quilt 加载器元数据缺少有效依赖库")
	}

	profile := quiltAssembledProfile{
		ID:           "quilt-loader-" + loaderVersion + "-" + minecraftVersion,
		InheritsFrom: minecraftVersion,
		Type:         "release",
		MainClass:    mainClass,
		Arguments: quiltProfileArguments{
			Game: []json.RawMessage{},
			// 与 Quilt Meta 为可用版本生成的 profile 保持一致；其中
			// -XX:-UseBASE64Intrinsics 是官方针对 Base64 解码问题的缓解参数。
			JVM: []string{"-XX:+UnlockDiagnosticVMOptions", "-XX:-UseBASE64Intrinsics"},
		},
		Libraries: libraries,
	}
	encoded, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return nil, errors.New("Quilt 加载器安装配置无法生成")
	}
	return encoded, nil
}

// fetchQuiltProfileFromLoaderMetadata 下载官方加载器元数据并组装 profile。
func fetchQuiltProfileFromLoaderMetadata(ctx context.Context, root, minecraftVersion, loaderVersion string, selector *source.Selector) ([]byte, *Error) {
	endpoint := quiltLoaderMetadataEndpoint(minecraftVersion, loaderVersion)
	body, _, _, err := fetchRuntimeMetadataDocument(ctx, root, KindQuilt, minecraftVersion,
		"loader-meta-"+loaderVersion, endpoint, metadataMaxSmallBytes, source.CategoryMetadata, acceptAnyJSON, selector)
	if err != nil {
		var statusErr *metadataHTTPStatusError
		if errors.As(err, &statusErr) && statusErr.status == 404 {
			return nil, profileError(fmt.Sprintf(
				"Quilt 官方元数据中没有找到 Minecraft %s 与 Quilt %s 的可用安装配置，请改用其他 Quilt 版本。",
				minecraftVersion, loaderVersion), false)
		}
		return nil, profileError("无法读取 Quilt 官方加载器元数据，请检查网络后重试。", true)
	}
	assembled, assembleErr := assembleQuiltProfileFromLoaderMetadata(minecraftVersion, loaderVersion, body)
	if assembleErr == nil {
		return assembled, nil
	}
	return nil, profileError("Quilt 官方加载器元数据不完整，无法组装客户端安装配置，请改用其他 Quilt 版本。", false)
}
