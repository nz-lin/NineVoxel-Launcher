package version

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"example.com/ninevoxel/launcher/internal/httpclient"
	"example.com/ninevoxel/launcher/internal/platform"
	"example.com/ninevoxel/launcher/internal/source"
)

// bmclSnapshot 是 BMCLAPI 清单的内存快照；currentSnapshot 继续作为官方槽。
var bmclSnapshot *manifestSnapshot

func manifestProviderOrder() []source.ProviderID {
	selector := source.DefaultSelector()
	locations := selector.Order(source.Locate(manifestURL, selector.Mode()), source.CategoryMetadata)
	result := make([]source.ProviderID, 0, len(locations))
	seen := make(map[source.ProviderID]bool, len(locations))
	for _, location := range locations {
		if seen[location.Provider] {
			continue
		}
		seen[location.Provider] = true
		result = append(result, location.Provider)
	}
	if len(result) == 0 {
		result = append(result, source.ProviderOfficial)
	}
	return result
}

func hostOfURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil {
		return ""
	}
	return strings.ToLower(parsed.Hostname())
}

func manifestLocationFor(provider source.ProviderID) (source.Location, bool) {
	for _, location := range source.Locate(manifestURL, source.ModeAuto) {
		if location.Provider == provider {
			return location, true
		}
	}
	return source.Location{}, false
}

func snapshotForProvider(provider source.ProviderID) *manifestSnapshot {
	if provider == source.ProviderBMCLAPI {
		return bmclSnapshot
	}
	return currentSnapshot
}

func setSnapshotForProvider(provider source.ProviderID, snapshot *manifestSnapshot) {
	if provider == source.ProviderBMCLAPI {
		bmclSnapshot = snapshot
		return
	}
	currentSnapshot = snapshot
}

// cachedSnapshotLocked 返回 provider 的内存/磁盘缓存快照，不发起网络请求。
// 调用方必须持有 stateMu。
func cachedSnapshotLocked(root string, provider source.ProviderID) *manifestSnapshot {
	if snapshot := snapshotForProvider(provider); snapshot != nil {
		return snapshot
	}
	cached, _ := loadCacheForProvider(root, provider)
	if cached != nil {
		setSnapshotForProvider(provider, cached)
	}
	return cached
}

func markMetadataSuccess(provider source.ProviderID) {
	source.DefaultSelector().MarkSuccess(provider, source.CategoryMetadata)
}

func markMetadataFailure(provider source.ProviderID, status int, retryAfter time.Duration) {
	selector := source.DefaultSelector()
	switch {
	case status == 0 || status >= 500:
		selector.MarkFailure(provider, source.CategoryMetadata, 0)
	case status == 429 || status == 403:
		if retryAfter > 0 {
			if retryAfter > 5*time.Minute {
				retryAfter = 5 * time.Minute
			}
			selector.MarkFailure(provider, source.CategoryMetadata, retryAfter)
		}
	}
}

func newManifestMirrorHTTPClient() *http.Client {
	return &http.Client{
		Timeout: manifestHTTPTimeout,
		Transport: httpclient.UseHTTP11(&http.Transport{
			Proxy:               platform.ProxyFunc(),
			TLSHandshakeTimeout: manifestHTTPTimeout,
		}),
		CheckRedirect: checkCandidateRedirect,
	}
}

var manifestMirrorClientFactory = newManifestMirrorHTTPClient

// checkCandidateRedirect 只约束候选请求的重定向：初始候选由 source 生成；
// 这里允许镜像跳到 CDN/高校节点，但仍限制 HTTPS、userinfo 与跳数。
func checkCandidateRedirect(request *http.Request, via []*http.Request) error {
	if request == nil || request.URL == nil {
		return &redirectRejectedError{appErr: newInputError(ErrorCodeURLInvalid, messageURLNotHTTPS)}
	}
	if len(via) > manifestMaxRedirects {
		return &redirectRejectedError{appErr: newInputError(ErrorCodeURLInvalid, messageURLTooManyRedirects)}
	}
	parsed := request.URL
	if !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil {
		return &redirectRejectedError{appErr: newInputError(ErrorCodeURLInvalid, messageURLNotHTTPS)}
	}
	return nil
}

func validateCandidateURL(raw string) *AppError {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, "https") ||
		parsed.Hostname() == "" || parsed.User != nil {
		return newInputError(ErrorCodeURLInvalid, messageURLNotHTTPS)
	}
	return nil
}

func cachePathForProvider(root string, provider source.ProviderID) string {
	if provider == source.ProviderBMCLAPI {
		return filepath.Join(cacheDir(root), "bmclapi", manifestCacheFileName)
	}
	return cachePath(root)
}

func metaPathForProvider(root string, provider source.ProviderID) string {
	if provider == source.ProviderBMCLAPI {
		return filepath.Join(cacheDir(root), "bmclapi", manifestMetaFileName)
	}
	return metaPath(root)
}

func writeCacheForProvider(root string, provider source.ProviderID, raw []byte, meta manifestMeta) error {
	if provider == source.ProviderBMCLAPI {
		if err := writeFileAtomic(cachePathForProvider(root, provider), raw); err != nil {
			return err
		}
		return writeMetaCacheForProvider(root, provider, meta)
	}
	return writeCache(root, raw, meta)
}

func writeMetaCacheForProvider(root string, provider source.ProviderID, meta manifestMeta) error {
	if provider == source.ProviderBMCLAPI {
		encoded, err := json.MarshalIndent(meta, "", "  ")
		if err != nil {
			return err
		}
		return writeFileAtomic(metaPathForProvider(root, provider), encoded)
	}
	return writeMetaCache(root, meta)
}

func readCacheMetaForProvider(root string, provider source.ProviderID) (manifestMeta, error) {
	if provider == source.ProviderBMCLAPI {
		raw, err := os.ReadFile(metaPathForProvider(root, provider))
		if err != nil {
			return manifestMeta{}, err
		}
		var meta manifestMeta
		if err := json.Unmarshal(raw, &meta); err != nil {
			return manifestMeta{}, err
		}
		return meta, nil
	}
	return readCacheMeta(root)
}

func loadCacheForProvider(root string, provider source.ProviderID) (*manifestSnapshot, *AppError) {
	if provider != source.ProviderBMCLAPI {
		return loadCache(root)
	}
	path := cachePathForProvider(root, provider)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil
	}
	snapshot, appErr := parseManifest(raw)
	if appErr != nil {
		lastManifestErrorCode = appErr.Code
		return nil, nil
	}
	if location, found := manifestLocationFor(provider); found {
		snapshot.sourceHost = hostOfURL(location.URL)
	}
	snapshot.sourceProvider = string(source.ProviderBMCLAPI)
	meta, metaErr := readCacheMetaForProvider(root, provider)
	if metaErr != nil {
		info, statErr := os.Stat(path)
		if statErr != nil {
			return nil, nil
		}
		snapshot.fetchedAtMs = info.ModTime().UnixMilli()
		snapshot.stale = true
		snapshot.warningCode = WarningManifestStale
		return snapshot, nil
	}
	snapshot.fetchedAtMs = meta.FetchedAtMs
	snapshot.etag = meta.ETag
	if meta.SourceHost != "" {
		snapshot.sourceHost = meta.SourceHost
	}
	if meta.SourceProvider != "" {
		snapshot.sourceProvider = meta.SourceProvider
	}
	snapshot.stale = expiredAt(snapshot, nowFunc())
	if snapshot.stale {
		snapshot.warningCode = WarningManifestStale
	}
	return snapshot, nil
}
