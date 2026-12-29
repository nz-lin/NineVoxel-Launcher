package loader

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/source"
)

type metadataAccept func(body []byte, provider source.ProviderID) error

// fetchRuntimeMetadataDocument 按当前下载源模式获取加载器元数据/校验文件。
//
// 官方 provider 保持旧缓存路径以兼容既有缓存；BMCLAPI 使用自己的 provider
// 缓存槽与语义 key（不含 host）。解析/校验失败也会尝试下一个候选。
func fetchRuntimeMetadataDocument(
	ctx context.Context,
	root string,
	kind Kind,
	minecraftVersion, name, endpoint string,
	maxBytes int64,
	category source.Category,
	accept metadataAccept,
) ([]byte, source.ProviderID, bool, error) {
	if err := validateMetadataURL(endpoint); err != nil {
		return nil, "", false, errors.New("加载器元数据地址不受信任。")
	}
	selector := source.DefaultSelector()
	candidates := selector.Order(source.Locate(endpoint, selector.Mode()), category)
	return fetchRuntimeMetadataCandidates(ctx, root, kind, minecraftVersion, name, endpoint, maxBytes, category, candidates, accept)
}

func fetchRuntimeMetadataCandidates(
	ctx context.Context,
	root string,
	kind Kind,
	minecraftVersion, name, endpoint string,
	maxBytes int64,
	category source.Category,
	candidates []source.Location,
	accept metadataAccept,
) ([]byte, source.ProviderID, bool, error) {
	selector := source.DefaultSelector()
	type cacheCandidate struct {
		abs      string
		provider source.ProviderID
		body     []byte
		modTime  int64
	}
	var staleCandidates []cacheCandidate
	var lastErr error
	for _, location := range candidates {
		if err := selector.Wait(ctx, location.Provider); err != nil {
			if ctx.Err() != nil {
				return nil, "", false, ctx.Err()
			}
			lastErr = err
			continue
		}
		cacheAbs := runtimeMetadataCachePath(root, kind, minecraftVersion, name, endpoint, location.Provider)
		if cacheAbs != "" {
			if info, statErr := os.Stat(cacheAbs); statErr == nil && info.Size() > 0 && metadataNow().Sub(info.ModTime()) <= metadataTTL {
				if body, readErr := os.ReadFile(cacheAbs); readErr == nil && int64(len(body)) <= maxBytes {
					if location.Provider == source.ProviderOfficial || accept == nil {
						return body, location.Provider, false, nil
					}
					if validateErr := accept(body, location.Provider); validateErr == nil {
						return body, location.Provider, false, nil
					}
				}
			}
			if body, readErr := os.ReadFile(cacheAbs); readErr == nil && len(body) > 0 && int64(len(body)) <= maxBytes {
				if location.Provider == source.ProviderOfficial || accept == nil || accept(body, location.Provider) == nil {
					staleCandidates = append(staleCandidates, cacheCandidate{abs: cacheAbs, provider: location.Provider, body: body, modTime: fileModTime(cacheAbs)})
				}
			}
		}

		var (
			body []byte
			err  error
		)
		if location.Provider == source.ProviderOfficial {
			body, err = fetchMetadataBytes(ctx, location.URL, maxBytes)
		} else {
			body, err = fetchMetadataBytesAt(ctx, location.URL, maxBytes, metadataCandidateClient(location.Provider))
		}
		if err == nil && accept != nil {
			err = accept(body, location.Provider)
		}
		if err != nil {
			lastErr = err
			markLoaderMetadataFailure(location.Provider, category, err)
			continue
		}
		selector.MarkSuccess(location.Provider, category)
		if cacheAbs != "" {
			// 缓存失败不影响本次成功返回。
			_ = writeMetadataCache(cacheAbs, body)
		}
		return body, location.Provider, false, nil
	}
	if len(staleCandidates) > 0 {
		best := staleCandidates[0]
		for _, candidate := range staleCandidates[1:] {
			if candidate.modTime > best.modTime {
				best = candidate
			}
		}
		return best.body, best.provider, true, nil
	}
	if lastErr == nil {
		lastErr = errors.New("无法获取加载器元数据，请检查网络后重试。")
	}
	return nil, "", false, lastErr
}

func fileModTime(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.ModTime().UnixNano()
}

func runtimeMetadataCachePath(root string, kind Kind, minecraftVersion, name, endpoint string, provider source.ProviderID) string {
	if strings.TrimSpace(root) == "" {
		return ""
	}
	rel, err := metadataCacheRelForProvider(kind, minecraftVersion, name, endpoint, provider)
	if err != nil {
		return ""
	}
	resolved, resolveErr := artifact.ResolveInsideRoot(root, rel)
	if resolveErr != nil {
		return ""
	}
	return resolved
}

func metadataCacheRelForProvider(kind Kind, minecraftVersion, name, endpoint string, provider source.ProviderID) (string, error) {
	if provider == source.ProviderOfficial {
		return metadataCacheRel(kind, minecraftVersion, endpoint)
	}
	parsed, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || parsed == nil {
		return "", errors.New("加载器元数据缓存路径无效。")
	}
	resource := parsed.EscapedPath()
	sum := sha256.Sum256([]byte(string(kind) + "\x00" + minecraftVersion + "\x00" + name + "\x00" + resource))
	relative := filepath.ToSlash(filepath.Join("artifacts", "metadata", "loaders", string(kind), string(provider), hex.EncodeToString(sum[:])+".data"))
	normalized, err := artifact.ValidateRelativePath(relative)
	if err != nil {
		return "", errors.New("加载器元数据缓存路径无效。")
	}
	return normalized, nil
}

func metadataCandidateClient(provider source.ProviderID) *http.Client {
	base := metadataHTTPClientFactory()
	if base == nil {
		return metadataHTTPClientFactory()
	}
	clone := *base
	clone.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) > metadataMaxRedirects {
			return errors.New("too many redirects")
		}
		if req == nil || req.URL == nil || !strings.EqualFold(req.URL.Scheme, "https") ||
			req.URL.Hostname() == "" || req.URL.User != nil {
			return errors.New("invalid metadata URL")
		}
		return nil
	}
	return &clone
}

// fetchMetadataBytesAt 与 fetchMetadataBytes 相同，但不做官方 host 白名单校验；
// 调用方必须先校验过官方入口并由 source.Locate 生成镜像候选。
func fetchMetadataBytesAt(ctx context.Context, endpoint string, maxBytes int64, client *http.Client) ([]byte, error) {
	requestCtx, cancel := context.WithTimeout(ctx, metadataRequestTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("加载器元数据请求无法创建。")
	}
	request.Header.Set("Accept", "application/json, application/xml, text/plain")
	request.Header.Set("User-Agent", "NineVoxel-Launcher")
	response, err := client.Do(request)
	if err != nil {
		return nil, errors.New("无法连接加载器官方服务，请检查网络后重试。")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, &metadataHTTPStatusError{status: response.StatusCode}
	}
	if response.ContentLength > maxBytes {
		return nil, errors.New("加载器官方响应超出允许大小。")
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, errors.New("读取加载器官方响应失败。")
	}
	if int64(len(body)) > maxBytes {
		return nil, errors.New("加载器官方响应超出允许大小。")
	}
	if len(body) == 0 {
		return nil, errors.New("加载器官方响应为空。")
	}
	return body, nil
}

func markLoaderMetadataFailure(provider source.ProviderID, category source.Category, err error) {
	if provider == "" || err == nil {
		return
	}
	var statusErr *metadataHTTPStatusError
	if errors.As(err, &statusErr) {
		switch {
		case statusErr.status >= 500:
			source.DefaultSelector().MarkFailure(provider, category, 0)
		case statusErr.status == 429 || statusErr.status == 403:
			// metadataHTTPStatusError 不携带 Retry-After；不触发长冷却。
		}
		return
	}
	// 连接失败、超时或响应解析失败：按网络/超时类失败冷却。
	if !strings.Contains(err.Error(), "格式") && !strings.Contains(err.Error(), "无效") &&
		!strings.Contains(err.Error(), "超出允许大小") && !strings.Contains(err.Error(), "为空") {
		source.DefaultSelector().MarkFailure(provider, category, 0)
	}
}

// acceptJSONArray 验证响应是合法 JSON 数组。
func acceptJSONArray(body []byte, _ source.ProviderID) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return errors.New("加载器版本列表格式不正确。")
	}
	return nil
}

// acceptForgeMetadata 验证 Forge Maven metadata 并返回坐标列表。
func acceptForgeMetadata(body []byte, _ source.ProviderID) error {
	coordinates, err := parseForgeMavenMetadata(body)
	if err != nil {
		return err
	}
	if len(coordinates) == 0 {
		return errors.New("Forge 官方版本列表为空。")
	}
	return nil
}

// acceptNeoForgeMetadata 验证 NeoForge Maven metadata。
func acceptNeoForgeMetadata(body []byte, _ source.ProviderID) error {
	var metadata mavenMetadata
	if err := xml.Unmarshal(body, &metadata); err != nil || len(metadata.Versions) == 0 {
		return errors.New("NeoForge 官方版本列表格式不正确。")
	}
	return nil
}

// acceptProfileDocument 至少保证 profile 是合法 JSON 对象。
func acceptProfileDocument(body []byte, _ source.ProviderID) error {
	var document profileDocument
	if err := json.Unmarshal(body, &document); err != nil {
		return errors.New("加载器官方安装配置格式不正确。")
	}
	return nil
}

// acceptAnyJSON 验证 JSON 语法。
func acceptAnyJSON(body []byte, _ source.ProviderID) error {
	if !json.Valid(body) {
		return errors.New("加载器元数据格式不正确。")
	}
	return nil
}

// acceptSHA1Body 验证 .sha1 响应可解析出 40 位十六进制摘要。
func acceptSHA1Body(body []byte, _ source.ProviderID) error {
	if _, err := parseSHA1(body); err != nil {
		return errors.New("官方 SHA-1 格式不正确。")
	}
	return nil
}

// fetchForgePromotions 按模式获取 Forge 推荐标记。
//
// BMCLAPI 使用 /forge/promos 的 {name, build.version} 数组适配器，官方使用
// promotions_slim.json；只用于推荐/排序，不信任其中的任何 hash。
func fetchForgePromotions(ctx context.Context, root string, kind Kind, minecraftVersion string) (forgePromotions, source.ProviderID, bool, error) {
	const officialPromotionsURL = "https://files.minecraftforge.net/net/minecraftforge/forge/promotions_slim.json"
	selector := source.DefaultSelector()
	mode := selector.Mode()
	locations := make([]source.Location, 0, 2)
	official := source.Location{URL: officialPromotionsURL, Provider: source.ProviderOfficial}
	bmcl := source.Location{URL: "https://bmclapi2.bangbang93.com/forge/promos", Provider: source.ProviderBMCLAPI}
	switch mode {
	case source.ModeOfficial:
		locations = append(locations, official)
	case source.ModeBMCLAPI:
		locations = append(locations, bmcl, official)
	default:
		locations = append(locations, official, bmcl)
	}
	locations = selector.Order(locations, source.CategoryMetadata)
	accept := func(body []byte, provider source.ProviderID) error {
		if provider == source.ProviderBMCLAPI {
			_, err := parseBMCLForgePromotions(body)
			return err
		}
		_, err := parseForgePromotions(body)
		return err
	}
	body, provider, stale, err := fetchRuntimeMetadataCandidates(
		ctx, root, kind, minecraftVersion, "promotions", officialPromotionsURL,
		metadataMaxSmallBytes, source.CategoryMetadata, locations, accept,
	)
	if err != nil {
		return nil, "", stale, err
	}
	if provider == source.ProviderBMCLAPI {
		promotions, parseErr := parseBMCLForgePromotions(body)
		return promotions, provider, stale, parseErr
	}
	promotions, parseErr := parseForgePromotions(body)
	return promotions, provider, stale, parseErr
}

type bmclForgePromotion struct {
	Name  string `json:"name"`
	Build *struct {
		Version string `json:"version"`
	} `json:"build"`
}

func parseBMCLForgePromotions(body []byte) (forgePromotions, error) {
	var entries []bmclForgePromotion
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, errors.New("Forge 推荐版本信息格式不正确。")
	}
	promotions := make(forgePromotions, len(entries))
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name)
		if name == "" || entry.Build == nil {
			continue
		}
		if version := strings.TrimSpace(entry.Build.Version); version != "" {
			promotions[name] = version
		}
	}
	return promotions, nil
}
