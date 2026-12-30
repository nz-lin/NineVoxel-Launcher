package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// normalizeKind 把前端别名收敛为三类内容之一，空值按模组处理。
func normalizeKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "mod", "mods":
		return KindMod, true
	case KindShader, "shaders", "shaderpack", "shaderpacks":
		return KindShader, true
	case KindResourcePack, "resourcepacks", "resource_pack":
		return KindResourcePack, true
	default:
		return "", false
	}
}

func isModLoader(loader string) bool {
	switch strings.ToLower(strings.TrimSpace(loader)) {
	case "fabric", "quilt", "forge", "neoforge":
		return true
	default:
		return false
	}
}

func loaderCandidates(loader string) []string {
	switch strings.ToLower(strings.TrimSpace(loader)) {
	case "quilt":
		// Quilt 运行时兼容 Fabric 模组；Prism 同样把 Fabric 作为可用来源。
		return []string{"quilt", "fabric"}
	default:
		return []string{strings.ToLower(strings.TrimSpace(loader))}
	}
}

func validModrinthID(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 100 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return false
	}
	return true
}

func validCategory(value string) bool {
	if value == "" || len(value) > 60 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return false
	}
	return true
}

// apiGet 调用 Modrinth v2 JSON 接口；API 请求使用独立超时。
//
// 失败时返回带完整归因的可读错误（实际 URL、状态码、Content-Type、响应前 2KB、
// JSON 解码错误、代理、协议、TLS 错误与超时阶段），并把完整诊断写到
// <dataRoot>/logs。默认传输固定 HTTP/1.1；若注入的客户端仍可能协商 HTTP/2
// 且在传输阶段失败，会克隆一个 HTTP/1.1 客户端自动重试一次。
func (s *Service) apiGet(ctx context.Context, endpoint string, query url.Values, out any) error {
	full := s.apiBaseURL() + endpoint
	if len(query) > 0 {
		full += "?" + query.Encode()
	}
	const maxAttempts = 3
	backoff := 100 * time.Millisecond
	fallbackTried := false
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return errors.New("请求已取消")
		}
		client := s.httpClient()
		diagnostic, rawErr, retryable, canceled := s.executeModrinthRequest(ctx, client, full, query, attempt, false, out)
		if rawErr == nil {
			return nil
		}
		if canceled {
			return errors.New("请求已取消")
		}
		diagnostic.DiagnosticFile = s.writeModrinthDiagnostic(diagnostic)
		logModrinthDiagnostic(diagnostic, retryable)
		lastErr = &modrinthAPIError{message: modrinthDiagnosticMessage(diagnostic), diag: diagnostic}

		// HTTP/2 异常（或客户端仍允许 HTTP/2 且传输阶段失败）：自动降级到 HTTP/1.1 重试一次。
		if !fallbackTried && (isHTTP2Anomaly(rawErr) || (clientAllowsHTTP2(client) && isTransportErrorStage(diagnostic.ErrorStage))) {
			fallbackTried = true
			fallback, ok := buildHTTP11FallbackClient(client)
			if ok {
				fallbackDiagnostic, fallbackErr, fallbackRetryable, fallbackCanceled := s.executeModrinthRequest(ctx, fallback, full, query, attempt, true, out)
				if fallbackErr == nil {
					// 记录降级成功的事实，便于诊断「为什么默认客户端不行」。
					successDiagnostic := fallbackDiagnostic
					successDiagnostic.ErrorStage = "HTTP/2 异常后已自动切换 HTTP/1.1 成功"
					successDiagnostic.Error = rawErr.Error()
					successDiagnostic.Timeout = diagnostic.Timeout
					successDiagnostic.ErrorStage = "fallback-ok"
					successDiagnostic.DiagnosticFile = s.writeModrinthDiagnostic(successDiagnostic)
					logModrinthDiagnostic(successDiagnostic, false)
					return nil
				}
				if fallbackCanceled {
					return errors.New("请求已取消")
				}
				fallbackDiagnostic.DiagnosticFile = s.writeModrinthDiagnostic(fallbackDiagnostic)
				logModrinthDiagnostic(fallbackDiagnostic, fallbackRetryable)
				lastErr = &modrinthAPIError{
					message: "HTTP/2 请求失败，已自动切换 HTTP/1.1 重试但仍失败：" + modrinthDiagnosticMessage(fallbackDiagnostic),
					diag:    fallbackDiagnostic,
				}
				diagnostic = fallbackDiagnostic
				retryable = fallbackRetryable
			} else if isHTTP2Anomaly(rawErr) {
				// 自定义 RoundTripper 无法安全克隆：给出明确的 HTTP/2 错误，不假装是网络断开。
				http2Diag := diagnostic
				http2Diag.ErrorStage = "HTTP/2 异常（无法自动降级：" + emptyAs(http2Diag.ErrorStage, "自定义传输") + "）"
				lastErr = &modrinthAPIError{message: modrinthDiagnosticMessage(http2Diag), diag: http2Diag}
				return lastErr
			}
		}
		if !retryable || attempt == maxAttempts {
			return lastErr
		}
		if waitErr := waitForRetry(ctx, backoff, diagnostic.RetryAfter); waitErr != nil {
			return waitErr
		}
		backoff *= 2
	}
	return lastErr
}

// executeModrinthRequest 执行一次带超时的 GET 请求并返回诊断。
//
// 返回的 error 仅用于判断是否成功/重试；展示文案由诊断统一生成。
func (s *Service) executeModrinthRequest(parent context.Context, client *http.Client, full string, query url.Values, attempt int, fallback bool, out any) (modrinthRequestDiagnostic, error, bool, bool) {
	diagnostic := newModrinthDiagnostic(full, query, attempt)
	diagnostic.FallbackToHTTP11 = fallback
	diagnostic.Transport = transportDescription(client)

	requestCtx, cancel := context.WithTimeout(parent, s.apiRequestTimeout())
	defer cancel()
	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, full, nil)
	if err != nil {
		diagnostic.ErrorStage = "构造请求"
		diagnostic.Error = err.Error()
		return diagnostic, err, false, false
	}
	request.Header.Set("User-Agent", s.requestUserAgent())
	request.Header.Set("Accept", "application/json")
	diagnostic.Proxy = resolveRequestProxy(client, request)
	viaProxy := diagnostic.Proxy != "direct" && !strings.HasPrefix(diagnostic.Proxy, "proxy-resolve-error")

	response, err := client.Do(request)
	if err != nil {
		if parent.Err() != nil {
			return diagnostic, err, false, true
		}
		diagnostic.Error = err.Error()
		stage, tlsText, timedOut := classifyAPIRequestError(err, requestCtx, viaProxy)
		diagnostic.ErrorStage = stage
		diagnostic.TLSError = tlsText
		diagnostic.Timeout = timedOut
		if timedOut {
			diagnostic.TimeoutStage = stage
		}
		// 证书校验类错误重试不会变好；其余网络/代理/TLS 握手错误允许有限重试。
		retryable := true
		if strings.Contains(strings.ToLower(tlsText), "certificate") || strings.Contains(strings.ToLower(tlsText), "x509") {
			retryable = false
		}
		return diagnostic, err, retryable, false
	}
	defer response.Body.Close()
	diagnostic.Protocol = response.Proto
	diagnostic.Status = response.StatusCode
	diagnostic.ContentType = response.Header.Get("Content-Type")
	diagnostic.RetryAfter = response.Header.Get("Retry-After")

	if diagnostic.Status != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
		prefix, truncated := truncateBodyPrefix(raw)
		diagnostic.BodyPrefix = prefix
		diagnostic.BodyTruncated = truncated
		diagnostic.ErrorStage = "HTTP 状态码"
		diagnostic.Error = fmt.Sprintf("HTTP %d %s", diagnostic.Status, http.StatusText(diagnostic.Status))
		retryable := diagnostic.Status == http.StatusTooManyRequests || diagnostic.Status >= 500
		return diagnostic, fmt.Errorf("HTTP %d", diagnostic.Status), retryable, false
	}

	body, prefix, truncated, readErr := readLimitedBody(response.Body, 16<<20)
	diagnostic.BodyPrefix = prefix
	diagnostic.BodyTruncated = truncated
	if readErr != nil {
		if parent.Err() != nil {
			return diagnostic, readErr, false, true
		}
		diagnostic.Error = readErr.Error()
		stage, tlsText, timedOut := classifyAPIRequestError(readErr, requestCtx, viaProxy)
		diagnostic.ErrorStage = "读取响应体：" + stage
		diagnostic.TLSError = tlsText
		diagnostic.Timeout = timedOut
		if timedOut {
			diagnostic.TimeoutStage = diagnostic.ErrorStage
		}
		return diagnostic, readErr, true, false
	}
	if decodeErr := json.Unmarshal(body, out); decodeErr != nil {
		diagnostic.DecodeError = decodeErr.Error()
		diagnostic.Error = decodeErr.Error()
		diagnostic.ErrorStage = "JSON 解码"
		return diagnostic, decodeErr, false, false
	}
	return diagnostic, nil, false, false
}

// waitForRetry 等待重试退避；429 的 Retry-After 若给出则采用（上限 2 秒，
// 避免一次搜索长时间卡住界面）。
func waitForRetry(ctx context.Context, backoff time.Duration, retryAfter string) error {
	delay := backoff
	if seconds, err := time.ParseDuration(strings.TrimSpace(retryAfter) + "s"); err == nil && seconds > 0 {
		delay = seconds
	}
	if delay > 2*time.Second {
		delay = 2 * time.Second
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return errors.New("请求已取消")
	case <-timer.C:
		return nil
	}
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}

func encodeJSONParam(value any) string {
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func extractHitLoaders(kind string, categories []string) []string {
	recognized := map[string]struct{}{
		"fabric": {}, "quilt": {}, "forge": {}, "neoforge": {}, "iris": {}, "optifine": {}, "minecraft": {}, "canvas": {},
	}
	loaders := make([]string, 0, 3)
	for _, category := range categories {
		if _, ok := recognized[category]; ok {
			loaders = append(loaders, category)
		}
	}
	if len(loaders) == 0 && kind == KindResourcePack {
		loaders = append(loaders, "minecraft")
	}
	return loaders
}

func hitSupportsLoader(categories []string, loader string) bool {
	for _, category := range categories {
		for _, candidate := range loaderCandidates(loader) {
			if category == candidate {
				return true
			}
		}
	}
	return false
}

// SearchProjects 通过 Modrinth 官方搜索接口查询与当前实例版本/加载器匹配的项目。
func (s *Service) SearchProjects(req SearchRequest) (SearchResult, error) {
	paths, err := s.resolveInstance(req.InstanceID)
	if err != nil {
		return SearchResult{}, err
	}
	kind, ok := normalizeKind(req.Kind)
	if !ok {
		return SearchResult{}, errors.New("不支持的内容类别")
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > 50 {
		limit = 50
	}
	offset := req.Offset
	if offset < 0 {
		offset = 0
	}
	if offset > 10000 {
		return SearchResult{}, errors.New("搜索分页过深，请缩小搜索范围")
	}
	allowedSorts := map[string]struct{}{"relevance": {}, "downloads": {}, "follows": {}, "newest": {}, "updated": {}}
	index := strings.ToLower(strings.TrimSpace(req.Sort))
	if _, ok := allowedSorts[index]; !ok {
		index = "relevance"
		if strings.TrimSpace(req.Query) == "" {
			index = "downloads"
		}
	}

	facets := [][]string{
		{"project_type:" + kind},
		{"versions:" + paths.Ref.MCVersion},
	}
	if kind == KindMod && isModLoader(paths.Ref.Loader) {
		loaderFacet := make([]string, 0, 2)
		for _, candidate := range loaderCandidates(paths.Ref.Loader) {
			loaderFacet = append(loaderFacet, "categories:"+candidate)
		}
		facets = append(facets, loaderFacet)
	}
	category := strings.ToLower(strings.TrimSpace(req.Category))
	if category != "" && category != "all" {
		if !validCategory(category) {
			return SearchResult{}, errors.New("分类筛选无效")
		}
		facets = append(facets, []string{"categories:" + category})
	}

	query := url.Values{}
	query.Set("query", strings.TrimSpace(req.Query))
	query.Set("facets", encodeJSONParam(facets))
	query.Set("index", index)
	query.Set("limit", fmt.Sprintf("%d", limit))
	query.Set("offset", fmt.Sprintf("%d", offset))

	// ===== 搜索缓存、旧请求取消与离线回退 =====
	cacheKey := strings.Join([]string{
		req.InstanceID, kind, strings.TrimSpace(req.Query), category, index,
		fmt.Sprintf("%d", limit), fmt.Sprintf("%d", offset),
	}, "|")
	const searchCacheTTL = 45 * time.Second
	s.mu.Lock()
	s.ensureRuntimeStateLocked()
	searchCache := s.searchCache
	s.mu.Unlock()
	s.searchMu.Lock()
	s.searchCache = searchCache
	cached, hasCached := s.searchCache[cacheKey]
	if hasCached && s.currentTime().Sub(cached.CachedAt) < searchCacheTTL {
		cachedResult := cached.Result
		cachedResult.Cached = true
		cachedResult.CachedAtMs = cached.CachedAt.UnixMilli()
		s.applyInstalledState(paths, kind, cachedResult.Hits)
		s.searchMu.Unlock()
		return cachedResult, nil
	}
	if previous := s.searchCancel[req.InstanceID]; previous != nil {
		previous()
	}
	requestCtx, cancel := context.WithCancel(context.Background())
	s.searchCancel[req.InstanceID] = cancel
	s.searchMu.Unlock()

	var response modrinthSearchResponse
	searchErr := s.apiGet(requestCtx, "/search", query, &response)
	s.searchMu.Lock()
	if requestCtx.Err() == nil {
		if current, ok := s.searchCancel[req.InstanceID]; ok {
			_ = current
			delete(s.searchCancel, req.InstanceID)
		}
	}
	s.searchMu.Unlock()
	cancel()
	if searchErr != nil {
		if hasCached {
			// 离线/失败时回退最近一次成功缓存，并标记缓存时间。
			cachedResult := cached.Result
			cachedResult.Cached = true
			cachedResult.CachedAtMs = cached.CachedAt.UnixMilli()
			s.applyInstalledState(paths, kind, cachedResult.Hits)
			return cachedResult, nil
		}
		return SearchResult{}, searchErr
	}
	indexed, _ := readContentIndex(paths.IndexFile)
	installedProjects := map[string]bool{}
	for _, record := range indexed.Files {
		if record.ProjectID != "" {
			if _, onDisk := actualContentPath(paths.GameDir, record.Kind, record.FileName); onDisk {
				installedProjects[record.Kind+":"+record.ProjectID] = true
			}
		}
	}

	hits := make([]ProjectHit, 0, len(response.Hits))
	for _, raw := range response.Hits {
		categories := append([]string{}, raw.Categories...)
		loaders := extractHitLoaders(kind, raw.Categories)
		versions := append([]string{}, raw.Versions...)
		hit := ProjectHit{
			ProjectID:   raw.ProjectID,
			Slug:        raw.Slug,
			Title:       raw.Title,
			Description: raw.Description,
			Author:      raw.Author,
			ProjectType: raw.ProjectType,
			IconURL:     raw.IconURL,
			Downloads:   raw.Downloads,
			Follows:     raw.Follows,
			Categories:  categories,
			Loaders:     loaders,
			Versions:    versions,
			Installed:   installedProjects[kind+":"+raw.ProjectID],
			Compatible:  true,
		}
		if kind == KindMod {
			if !isModLoader(paths.Ref.Loader) {
				hit.Compatible = false
				hit.CompatibilityNote = "当前实例是原版，请先安装 Fabric、Quilt、Forge 或 NeoForge 加载器"
			} else if !hitSupportsLoader(raw.Categories, paths.Ref.Loader) {
				hit.Compatible = false
				hit.CompatibilityNote = fmt.Sprintf("该模组未声明支持 %s 加载器", strings.ToUpper(paths.Ref.Loader))
			}
		}
		hits = append(hits, hit)
	}
	result := SearchResult{Hits: hits, TotalHits: response.TotalHits, Offset: offset, Limit: limit, CachedAtMs: s.currentTime().UnixMilli()}
	s.searchMu.Lock()
	if s.searchCache == nil {
		s.searchCache = map[string]searchCacheEntry{}
	}
	s.searchCache[cacheKey] = searchCacheEntry{Result: result, CachedAt: s.currentTime()}
	s.searchMu.Unlock()
	return result, nil
}

// applyInstalledState 根据当前索引与磁盘文件刷新搜索结果的已安装标记。
func (s *Service) applyInstalledState(paths instancePaths, kind string, hits []ProjectHit) {
	indexed, _ := readContentIndex(paths.IndexFile)
	installed := map[string]bool{}
	for _, record := range indexed.Files {
		if record.Kind == kind && record.ProjectID != "" {
			if _, onDisk := actualContentPath(paths.GameDir, kind, record.FileName); onDisk {
				installed[record.ProjectID] = true
			}
		}
	}
	for index := range hits {
		hits[index].Installed = installed[hits[index].ProjectID]
	}
}

// listCompatibleVersions 获取项目版本并按当前实例的游戏版本/加载器筛选，最新优先。
func (s *Service) listCompatibleVersions(kind string, ref InstanceRef, projectID string) ([]modrinthVersion, error) {
	if !validModrinthID(projectID) {
		return nil, errors.New("Modrinth 项目标识无效")
	}
	query := url.Values{}
	query.Set("game_versions", encodeJSONParam([]string{ref.MCVersion}))
	if kind == KindMod {
		query.Set("loaders", encodeJSONParam(loaderCandidates(ref.Loader)))
	}
	var versions []modrinthVersion
	endpoint := "/project/" + url.PathEscape(projectID) + "/version"
	if err := s.apiGet(context.Background(), endpoint, query, &versions); err != nil {
		return nil, err
	}
	compatible := make([]modrinthVersion, 0, len(versions))
	for _, version := range versions {
		if len(version.Files) == 0 {
			continue
		}
		if !containsString(version.GameVersions, ref.MCVersion) {
			continue
		}
		if kind == KindMod && !intersectsStrings(version.Loaders, loaderCandidates(ref.Loader)) {
			continue
		}
		compatible = append(compatible, version)
	}
	sort.SliceStable(compatible, func(i, j int) bool {
		return compatible[i].DatePublished.After(compatible[j].DatePublished)
	})
	return compatible, nil
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}

func intersectsStrings(left, right []string) bool {
	for _, a := range left {
		for _, b := range right {
			if strings.EqualFold(a, b) {
				return true
			}
		}
	}
	return false
}

func primaryFile(version modrinthVersion) (modrinthFile, bool) {
	for _, file := range version.Files {
		if file.Primary {
			return file, true
		}
	}
	if len(version.Files) > 0 {
		return version.Files[0], true
	}
	return modrinthFile{}, false
}

func chooseCompatibleVersion(versions []modrinthVersion) (modrinthVersion, bool) {
	// versions 已按发布时间降序排列。优先取正式发布（release）构建，避免最新上传的
	// beta/alpha 静默覆盖稳定版；项目完全没有正式版构建时才回退到最新预览构建。
	for _, pass := range []bool{true, false} {
		for _, version := range versions {
			if pass && version.VersionType != "release" {
				continue
			}
			if _, ok := primaryFile(version); ok {
				return version, true
			}
		}
	}
	return modrinthVersion{}, false
}

func kindTargetDir(gameDir, kind string) string {
	switch kind {
	case KindMod:
		return filepath.Join(gameDir, "mods")
	case KindShader:
		return filepath.Join(gameDir, "shaderpacks")
	default:
		return filepath.Join(gameDir, "resourcepacks")
	}
}

func actualContentPath(gameDir, kind, fileName string) (string, bool) {
	switch kind {
	case KindMod:
		path, _, found := locateMod(filepath.Join(gameDir, "mods"), fileName)
		return path, found
	case KindShader:
		return locateShader(filepath.Join(gameDir, "shaderpacks"), fileName)
	case KindResourcePack:
		return locateResourcePack(filepath.Join(gameDir, "resourcepacks"), fileName)
	default:
		return "", false
	}
}
