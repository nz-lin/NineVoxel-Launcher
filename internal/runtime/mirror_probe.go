package runtime

import (
	"context"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/logging"
)

// 本文件实现 Adoptium 镜像的下载前探测、测速排序与短期缓存。
//
// 为什么需要探测：镜像可能滞后（新版本文件 404）、限流、不可达，甚至返回与
// 官方大小一致但内容损坏的文件。因此镜像只能作为候选：先用短超时并发探测
// 剔除不可用项，再按实测吞吐排序；实际下载后还要逐个候选校验 SHA-256，
// 全部失败时始终保留官方兜底。
//
// 探测只读归档开头至多 256 KiB：不下载完整归档、不写盘、不进入安装进度。

const (
	// adoptiumMirrorProbeTimeout 是单个镜像探测请求的超时。
	adoptiumMirrorProbeTimeout = 3 * time.Second
	// adoptiumMirrorProbeBudget 是一轮并发探测的总预算；正常情况下并发探测约 3 秒封顶。
	adoptiumMirrorProbeBudget = 4 * time.Second
	// adoptiumMirrorProbeSampleBytes 是 Range 采样上限（256 KiB）。
	adoptiumMirrorProbeSampleBytes = int64(256 << 10)
	// adoptiumMirrorProbeCacheTTL 是测速结果的短期内存缓存时长（不持久化）。
	adoptiumMirrorProbeCacheTTL = 12 * time.Minute

	// 探测失败原因（只用于日志与测试断言，不是对外错误码）。
	adoptiumMirrorProbeReasonSizeMismatch   = "size_mismatch"
	adoptiumMirrorProbeReasonSizeUnknown    = "size_unknown"
	adoptiumMirrorProbeReasonRangeInvalid   = "content_range_invalid"
	adoptiumMirrorProbeReasonShortRead      = "short_read"
	adoptiumMirrorProbeReasonReadFailed     = "read_failed"
	adoptiumMirrorProbeReasonTimeout        = "timeout"
	adoptiumMirrorProbeReasonRequestFailed  = "request_failed"
	adoptiumMirrorProbeReasonURLNotAllowed  = "url_not_allowed"
	adoptiumMirrorProbeReasonInvalidMeasure = "invalid_measurement"
)

// adoptiumMirrorProbeResult 是一个镜像的探测结果。
type adoptiumMirrorProbeResult struct {
	// MirrorID / MirrorName / Host 用于日志与排序稳定性。
	MirrorID   string
	MirrorName string
	Host       string
	// URL 是该镜像对应的归档候选地址。
	URL string
	// OK 表示 HTTP 状态、大小与采样读取都通过。
	OK bool
	// Reason 是失败原因（仅日志/测试使用）。
	Reason string
	// HeaderLatency 是发出请求到收到响应头的耗时。
	HeaderLatency time.Duration
	// SampleBytes 是实际读取的采样字节数。
	SampleBytes int64
	// ThroughputBytesPerSecond 是按采样总耗时（含响应头等待）估算的吞吐。
	ThroughputBytesPerSecond float64
	// EstimatedDuration 是按吞吐估算的完整归档下载耗时，用于排序（越小越好）。
	EstimatedDuration time.Duration
}

// adoptiumMirrorProbeFunc 是单镜像探测函数的类型。
type adoptiumMirrorProbeFunc func(ctx context.Context, client *http.Client, mirror adoptiumMirror, rawURL string, release *AdoptiumRelease) adoptiumMirrorProbeResult

// adoptiumProbeMirror 是单镜像探测接缝；测试替换为确定性假实现，避免真实网络与等待。
var adoptiumProbeMirror adoptiumMirrorProbeFunc = probeAdoptiumMirrorHTTP

// probeAdoptiumMirrorHTTP 用一次 Range GET 采样镜像并测量耗时。
//
// 接受 206（解析 Content-Range 总大小）与 200（忽略 Range 时用 Content-Length）；
// 总大小必须等于 release.SizeBytes，否则视为滞后/异常镜像剔除。请求与读取都受
// 3 秒超时约束，采样最多 256 KiB；出错时不会留下任何文件。
func probeAdoptiumMirrorHTTP(
	ctx context.Context,
	client *http.Client,
	mirror adoptiumMirror,
	rawURL string,
	release *AdoptiumRelease,
) adoptiumMirrorProbeResult {
	result := adoptiumMirrorProbeResult{
		MirrorID:   mirror.ID,
		MirrorName: mirror.Name,
		Host:       mirror.Host,
		URL:        rawURL,
	}
	fail := func(reason string) adoptiumMirrorProbeResult {
		result.OK = false
		result.Reason = reason
		return result
	}
	if release == nil || release.SizeBytes <= 0 {
		return fail(adoptiumMirrorProbeReasonSizeUnknown)
	}
	if validateAdoptiumDownloadURL(rawURL) != nil {
		return fail(adoptiumMirrorProbeReasonURLNotAllowed)
	}
	if client == nil {
		client = adoptiumHTTPClientFactory()
	}
	probeCtx, cancel := context.WithTimeout(ctx, adoptiumMirrorProbeTimeout)
	defer cancel()

	request, buildErr := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
	if buildErr != nil {
		return fail(adoptiumMirrorProbeReasonURLNotAllowed)
	}
	request.Header.Set("Range", fmt.Sprintf("bytes=0-%d", adoptiumMirrorProbeSampleBytes-1))
	request.Header.Set("Accept-Encoding", "identity")
	// 与真实归档下载保持同一 User-Agent，镜像对默认 Go 客户端会返回 403/429/418。
	request.Header.Set("User-Agent", runtimeHTTPUserAgent)

	started := time.Now()
	response, doErr := client.Do(request)
	if doErr != nil {
		return fail(adoptiumMirrorProbeReasonRequestFailed)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	result.HeaderLatency = time.Since(started)

	var expectedRead int64
	switch response.StatusCode {
	case http.StatusPartialContent:
		rangeStart, rangeEnd, total, ok := parseAdoptiumContentRange(response.Header.Get("Content-Range"))
		if !ok || rangeStart != 0 || rangeEnd < rangeStart || rangeEnd >= total {
			return fail(adoptiumMirrorProbeReasonRangeInvalid)
		}
		if total != release.SizeBytes {
			return fail(adoptiumMirrorProbeReasonSizeMismatch)
		}
		expectedRead = rangeEnd - rangeStart + 1
		if expectedRead > adoptiumMirrorProbeSampleBytes {
			expectedRead = adoptiumMirrorProbeSampleBytes
		}
	case http.StatusOK:
		// 服务器忽略 Range 时只能依赖 Content-Length；未知大小时无法核对，剔除。
		if response.ContentLength < 0 {
			return fail(adoptiumMirrorProbeReasonSizeUnknown)
		}
		if response.ContentLength != release.SizeBytes {
			return fail(adoptiumMirrorProbeReasonSizeMismatch)
		}
		expectedRead = release.SizeBytes
		if expectedRead > adoptiumMirrorProbeSampleBytes {
			expectedRead = adoptiumMirrorProbeSampleBytes
		}
	default:
		return fail(fmt.Sprintf("http_%d", response.StatusCode))
	}
	if expectedRead <= 0 {
		return fail(adoptiumMirrorProbeReasonRangeInvalid)
	}

	written, copyErr := io.CopyN(io.Discard, response.Body, expectedRead)
	if copyErr != nil {
		if probeCtx.Err() != nil {
			return fail(adoptiumMirrorProbeReasonTimeout)
		}
		return fail(adoptiumMirrorProbeReasonReadFailed)
	}
	if written != expectedRead {
		return fail(adoptiumMirrorProbeReasonShortRead)
	}
	elapsed := time.Since(started)
	if elapsed <= 0 {
		elapsed = time.Nanosecond
	}
	result.SampleBytes = written
	result.ThroughputBytesPerSecond = float64(written) / elapsed.Seconds()
	if result.ThroughputBytesPerSecond <= 0 || math.IsNaN(result.ThroughputBytesPerSecond) || math.IsInf(result.ThroughputBytesPerSecond, 0) {
		return fail(adoptiumMirrorProbeReasonInvalidMeasure)
	}
	// 估算完整归档下载耗时 = 响应头等待 + 按采样吞吐传输整个归档。
	estimateSeconds := result.HeaderLatency.Seconds() + float64(release.SizeBytes)/result.ThroughputBytesPerSecond
	maxSeconds := float64(math.MaxInt64) / float64(time.Second)
	if estimateSeconds <= 0 || math.IsNaN(estimateSeconds) || math.IsInf(estimateSeconds, 0) || estimateSeconds >= maxSeconds {
		return fail(adoptiumMirrorProbeReasonInvalidMeasure)
	}
	result.EstimatedDuration = time.Duration(estimateSeconds * float64(time.Second))
	result.OK = true
	result.Reason = ""
	return result
}

// parseAdoptiumContentRange 解析 `bytes <start>-<end>/<total>`。
//
// total 为 `*` 或缺失时返回 false：无法确定总大小时不能确认镜像文件与官方一致。
func parseAdoptiumContentRange(value string) (int64, int64, int64, bool) {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < len("bytes ") || !strings.EqualFold(trimmed[:len("bytes ")], "bytes ") {
		return 0, 0, 0, false
	}
	rest := strings.TrimSpace(trimmed[len("bytes "):])
	slash := strings.Index(rest, "/")
	if slash < 0 {
		return 0, 0, 0, false
	}
	rangePart := strings.TrimSpace(rest[:slash])
	totalPart := strings.TrimSpace(rest[slash+1:])
	if rangePart == "" || totalPart == "" || totalPart == "*" {
		return 0, 0, 0, false
	}
	dash := strings.Index(rangePart, "-")
	if dash <= 0 || dash >= len(rangePart)-1 {
		return 0, 0, 0, false
	}
	start, startErr := strconv.ParseInt(strings.TrimSpace(rangePart[:dash]), 10, 64)
	end, endErr := strconv.ParseInt(strings.TrimSpace(rangePart[dash+1:]), 10, 64)
	total, totalErr := strconv.ParseInt(totalPart, 10, 64)
	if startErr != nil || endErr != nil || totalErr != nil || start < 0 || end < start || total <= 0 {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

// probeAdoptiumMirrors 并发探测全部候选镜像，结果顺序与输入候选一致。
//
// 每个请求受 3 秒超时约束，整轮受 4 秒预算约束；goroutine 只写各自下标，避免竞争。
func probeAdoptiumMirrors(
	ctx context.Context,
	client *http.Client,
	release *AdoptiumRelease,
	candidates []adoptiumMirrorCandidate,
) []adoptiumMirrorProbeResult {
	results := make([]adoptiumMirrorProbeResult, len(candidates))
	if release == nil || len(candidates) == 0 {
		return results
	}
	if client == nil {
		client = adoptiumHTTPClientFactory()
	}
	probeFn := adoptiumProbeMirror
	probeCtx, cancel := context.WithTimeout(ctx, adoptiumMirrorProbeBudget)
	defer cancel()
	var wait sync.WaitGroup
	for index := range candidates {
		wait.Add(1)
		go func(i int) {
			defer wait.Done()
			candidate := candidates[i]
			result := probeFn(probeCtx, client, candidate.Mirror, candidate.URL, release)
			if result.MirrorID == "" {
				result.MirrorID = candidate.Mirror.ID
			}
			if result.MirrorName == "" {
				result.MirrorName = candidate.Mirror.Name
			}
			if result.Host == "" {
				result.Host = candidate.Mirror.Host
			}
			if result.URL == "" {
				result.URL = candidate.URL
			}
			results[i] = result
		}(index)
	}
	wait.Wait()
	return results
}

// rankAdoptiumMirrorProbes 过滤失败项并按预计完整下载耗时升序排序。
//
// 耗时相同则比较响应头延迟，再相同则保持注册表顺序，保证结果可复现。
func rankAdoptiumMirrorProbes(results []adoptiumMirrorProbeResult) []adoptiumMirrorProbeResult {
	type rankedProbe struct {
		result adoptiumMirrorProbeResult
		index  int
	}
	ranked := make([]rankedProbe, 0, len(results))
	for index, result := range results {
		if result.OK && result.URL != "" {
			ranked = append(ranked, rankedProbe{result: result, index: index})
		}
	}
	sort.SliceStable(ranked, func(left, right int) bool {
		a, b := ranked[left], ranked[right]
		if a.result.EstimatedDuration != b.result.EstimatedDuration {
			return a.result.EstimatedDuration < b.result.EstimatedDuration
		}
		if a.result.HeaderLatency != b.result.HeaderLatency {
			return a.result.HeaderLatency < b.result.HeaderLatency
		}
		return a.index < b.index
	})
	ordered := make([]adoptiumMirrorProbeResult, 0, len(ranked))
	for _, item := range ranked {
		ordered = append(ordered, item.result)
	}
	return ordered
}

// adoptiumMirrorProbeCacheEntry 是一次测速排序结果的缓存项。
type adoptiumMirrorProbeCacheEntry struct {
	// rankedURLs 是探测通过的镜像地址，已按预计下载耗时排序（不含官方地址）。
	rankedURLs []string
	// expiresAt 是过期时间。
	expiresAt time.Time
}

var (
	adoptiumMirrorProbeCacheMu sync.Mutex
	adoptiumMirrorProbeCache   = make(map[string]adoptiumMirrorProbeCacheEntry)
	// adoptiumMirrorProbeNow 是缓存时钟接缝，测试可替换为假时间验证 TTL。
	adoptiumMirrorProbeNow = time.Now
)

// adoptiumMirrorProbeCacheKey 按 release 文件名与大小生成缓存键。
func adoptiumMirrorProbeCacheKey(release *AdoptiumRelease) string {
	return release.FileName + "|" + strconv.FormatInt(release.SizeBytes, 10)
}

// lookupAdoptiumMirrorProbeCache 读取未过期的镜像排序结果，返回副本。
func lookupAdoptiumMirrorProbeCache(key string) ([]string, bool) {
	now := adoptiumMirrorProbeNow()
	adoptiumMirrorProbeCacheMu.Lock()
	defer adoptiumMirrorProbeCacheMu.Unlock()
	entry, ok := adoptiumMirrorProbeCache[key]
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		delete(adoptiumMirrorProbeCache, key)
		return nil, false
	}
	return append([]string(nil), entry.rankedURLs...), true
}

// storeAdoptiumMirrorProbeCache 写入测速排序结果（不持久化），并顺手清过期项。
func storeAdoptiumMirrorProbeCache(key string, rankedURLs []string) {
	now := adoptiumMirrorProbeNow()
	adoptiumMirrorProbeCacheMu.Lock()
	defer adoptiumMirrorProbeCacheMu.Unlock()
	for existingKey, entry := range adoptiumMirrorProbeCache {
		if !now.Before(entry.expiresAt) {
			delete(adoptiumMirrorProbeCache, existingKey)
		}
	}
	adoptiumMirrorProbeCache[key] = adoptiumMirrorProbeCacheEntry{
		rankedURLs: append([]string(nil), rankedURLs...),
		expiresAt:  now.Add(adoptiumMirrorProbeCacheTTL),
	}
}

// resetAdoptiumMirrorProbeCacheForTest 清空测速缓存（测试隔离用，不持久化）。
func resetAdoptiumMirrorProbeCacheForTest() {
	adoptiumMirrorProbeCacheMu.Lock()
	adoptiumMirrorProbeCache = make(map[string]adoptiumMirrorProbeCacheEntry)
	adoptiumMirrorProbeCacheMu.Unlock()
}

// adoptiumRankedDownloadCandidates 返回实际下载应尝试的候选顺序：
// 探测通过且按预计下载耗时排序的镜像短名单，最后是官方地址兜底。
//
// 镜像关闭时只返回官方地址。镜像全部探测失败时也只返回官方地址。
// 探测结果按文件名+大小缓存 12 分钟；父 context 已取消时不写缓存，
// 避免把一次用户取消造成的探测失败固化下来。
func adoptiumRankedDownloadCandidates(
	ctx context.Context,
	client *http.Client,
	release *AdoptiumRelease,
	mirrorEnabled bool,
) []string {
	if release == nil {
		return nil
	}
	official := strings.TrimSpace(release.OfficialURL)
	candidates := make([]string, 0, len(adoptiumMirrorRegistry)+1)
	if mirrorEnabled {
		mirrorCandidates := adoptiumMirrorCandidatesFor(release)
		if len(mirrorCandidates) > 0 {
			key := adoptiumMirrorProbeCacheKey(release)
			rankedURLs, cached := lookupAdoptiumMirrorProbeCache(key)
			if !cached {
				probeResults := probeAdoptiumMirrors(ctx, client, release, mirrorCandidates)
				ranked := rankAdoptiumMirrorProbes(probeResults)
				rankedURLs = make([]string, 0, len(ranked))
				for _, result := range ranked {
					rankedURLs = append(rankedURLs, result.URL)
				}
				if ctx.Err() == nil {
					storeAdoptiumMirrorProbeCache(key, rankedURLs)
				}
				logAdoptiumMirrorProbeResults(probeResults, ranked)
			}
			for _, rawURL := range rankedURLs {
				if validateAdoptiumDownloadURL(rawURL) == nil {
					candidates = append(candidates, rawURL)
				}
			}
		}
	}
	if official != "" {
		candidates = append(candidates, official)
	}
	return candidates
}

// logAdoptiumMirrorProbeResults 记录镜像探测结果（只记 host/原因，不记完整地址）。
func logAdoptiumMirrorProbeResults(probeResults []adoptiumMirrorProbeResult, ranked []adoptiumMirrorProbeResult) {
	for _, result := range probeResults {
		if result.OK {
			continue
		}
		runtimeLog().Warn("Java 归档镜像探测未通过", logging.Fields{
			Event: "runtime.source.mirror_probe",
			Attributes: map[string]string{
				"mirror": result.MirrorID,
				"host":   result.Host,
				"reason": result.Reason,
			},
		})
	}
	if len(ranked) == 0 {
		return
	}
	mirrorIDs := make([]string, 0, len(ranked))
	hosts := make([]string, 0, len(ranked))
	for _, result := range ranked {
		mirrorIDs = append(mirrorIDs, result.MirrorID)
		hosts = append(hosts, result.Host)
	}
	runtimeLog().Info("Java 归档镜像测速完成，按预计下载耗时排序", logging.Fields{
		Event: "runtime.source.mirror_probe",
		Attributes: map[string]string{
			"order": strings.Join(mirrorIDs, ","),
			"hosts": strings.Join(hosts, ","),
		},
	})
}
