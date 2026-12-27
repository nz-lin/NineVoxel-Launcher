package runtime

import (
	"fmt"
	"net/url"
	"strings"
)

// 本文件维护 Adoptium/Temurin 归档的镜像注册表。
//
// 安全边界：
//   - 镜像只影响「归档字节从哪里取」，版本、文件名、大小与 SHA-256 始终来自
//     api.adoptium.net 的官方元数据；
//   - 每个镜像都是代码内置的固定 HTTPS host 与路径模板，不接受用户传入任意 URL；
//   - 镜像可能滞后或提供坏文件，因此它永远只是候选，官方地址始终作为最后兜底；
//   - 实际下载前后还要经过探测、逐候选校验，不能因为「来自镜像」就跳过校验。

const (
	// adoptiumMirrorNJUHost 是南京大学镜像的 host。
	adoptiumMirrorNJUHost = "mirrors.nju.edu.cn"
	// adoptiumMirrorUSTCHost 是中科大镜像的 host。
	adoptiumMirrorUSTCHost = "mirrors.ustc.edu.cn"
	// adoptiumMirrorNJUBase 是南京大学 Adoptium 镜像根地址。
	adoptiumMirrorNJUBase = "https://" + adoptiumMirrorNJUHost + "/adoptium"
	// adoptiumMirrorUSTCBase 是中科大镜像根地址。
	adoptiumMirrorUSTCBase = "https://" + adoptiumMirrorUSTCHost
)

// adoptiumMirror 描述一个受信任的镜像来源。
type adoptiumMirror struct {
	// ID 是稳定、简短的镜像标识（日志与测试使用）。
	ID string
	// Name 是展示用名称。
	Name string
	// Host 是该镜像唯一允许请求的 host（同时会并入下载白名单）。
	Host string
	// BuildURL 根据 release 元数据生成该镜像的归档地址。
	BuildURL func(release *AdoptiumRelease) (string, *AppError)
}

// adoptiumMirrorRegistry 是启用的镜像注册表，顺序即未探测时的默认优先级。
//
// 首批只接入实测可用的三家：
//   - TUNA、南京大学使用 `/<major>/jdk/<arch>/<os>/<filename>`；
//   - 中科大目录结构不同，且可能滞后（21 的新版本曾返回 404），因此使用独立模板，
//     由下载前探测剔除 404/大小不符后再决定是否采用。
//
// 阿里云、腾讯云实测没有该镜像；华为云 Adoptium 路径返回的是 HTML 门户页
// 而不是归档文件（Range 探测无法确认大小，会稳定失败）。这些站点都不接入；
// 不要因为「看起来像镜像」就追加。
var adoptiumMirrorRegistry = []adoptiumMirror{
	{
		ID:       "tuna",
		Name:     "清华 TUNA",
		Host:     adoptiumMirrorHost,
		BuildURL: adoptiumPathMirrorURL(adoptiumMirrorBase),
	},
	{
		ID:       "nju",
		Name:     "南京大学",
		Host:     adoptiumMirrorNJUHost,
		BuildURL: adoptiumPathMirrorURL(adoptiumMirrorNJUBase),
	},
	{
		ID:       "ustc",
		Name:     "中科大",
		Host:     adoptiumMirrorUSTCHost,
		BuildURL: adoptiumUSTCMirrorURL,
	},
}

// adoptiumPathMirrorURL 返回按 `<base>/<major>/jdk/<arch>/<os>/<filename>` 约定
// 生成地址的模板函数（TUNA / 南京大学共用）。
//
// 这里复用导出的 BuildMirrorURL：它已经做了大版本、https 与路径段注入校验，
// 保持对外行为不变。
func adoptiumPathMirrorURL(base string) func(release *AdoptiumRelease) (string, *AppError) {
	return func(release *AdoptiumRelease) (string, *AppError) {
		if release == nil {
			return "", newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceMirrorInvalid)
		}
		return BuildMirrorURL(base, release.Major, release.Arch, release.OS, release.FileName)
	}
}

// adoptiumUSTCMirrorURL 按中科大的特殊目录拼接归档地址。
//
// 中科大使用 `adoptium/releases/temurin<major>-binaries/LatestRelease/<filename>`，
// 不按架构/系统分目录。它只作为候选：LatestRelease 可能仍停留在旧版本，
// 新文件名会 404，由探测阶段剔除并回退到其它镜像或官方源。
func adoptiumUSTCMirrorURL(release *AdoptiumRelease) (string, *AppError) {
	if release == nil || release.Major <= 0 || !isSafePathSegment(release.FileName) {
		return "", newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceMirrorInvalid)
	}
	// 文件名是路径段；PathEscape 防止未来出现需要转义的字符，同时不假设它只有 ASCII。
	escapedName := url.PathEscape(release.FileName)
	if escapedName == "" {
		return "", newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceMirrorInvalid)
	}
	return fmt.Sprintf("%s/adoptium/releases/temurin%d-binaries/LatestRelease/%s", adoptiumMirrorUSTCBase, release.Major, escapedName), nil
}

// adoptiumMirrorCandidate 是一个「镜像 + 具体候选地址」组合。
type adoptiumMirrorCandidate struct {
	// Mirror 是来源镜像的描述。
	Mirror adoptiumMirror
	// URL 是按 release 生成的归档地址。
	URL string
}

// adoptiumMirrorCandidatesFor 生成 release 在全部已启用镜像上的候选地址。
//
// 任何模板生成失败、或生成结果未通过 https + 固定 host 白名单校验的候选都会被
// 跳过，绝不把未校验的字符串交给 HTTP 客户端。
func adoptiumMirrorCandidatesFor(release *AdoptiumRelease) []adoptiumMirrorCandidate {
	if release == nil {
		return nil
	}
	candidates := make([]adoptiumMirrorCandidate, 0, len(adoptiumMirrorRegistry))
	for _, mirror := range adoptiumMirrorRegistry {
		if mirror.BuildURL == nil {
			continue
		}
		rawURL, buildErr := mirror.BuildURL(release)
		if buildErr != nil || rawURL == "" {
			continue
		}
		if validateAdoptiumDownloadURL(rawURL) != nil {
			continue
		}
		// 再确认一次 host 与注册表声明一致，防止模板写错 host。
		if downloadHostOfURL(rawURL) != strings.ToLower(mirror.Host) {
			continue
		}
		candidates = append(candidates, adoptiumMirrorCandidate{Mirror: mirror, URL: rawURL})
	}
	return candidates
}

// downloadHostOfURL 返回地址的小写 host；解析失败返回空串。
//
// 这里只用标准库，避免为了一个 host 把 download 包拖进镜像注册表的依赖链。
func downloadHostOfURL(rawURL string) string {
	parsed, parseErr := url.Parse(strings.TrimSpace(rawURL))
	if parseErr != nil || parsed == nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

// buildAdoptiumDownloadHostSet 返回归档下载与重定向允许的 host 集合。
//
// 由官方 host、两代 GitHub 资产 host 与镜像注册表共同生成，追加新镜像时
// 只需登记注册表，白名单自动同步。
func buildAdoptiumDownloadHostSet() map[string]bool {
	hosts := map[string]bool{
		adoptiumOfficialHost:      true,
		adoptiumRedirectHost:      true,
		adoptiumReleaseAssetsHost: true,
	}
	for _, mirror := range adoptiumMirrorRegistry {
		host := strings.ToLower(strings.TrimSpace(mirror.Host))
		if host != "" {
			hosts[host] = true
		}
	}
	return hosts
}
