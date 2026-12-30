// Package source 集中描述官方源与 BMCLAPI 的地址映射、下载源模式与自动选源状态。
//
// 本包不依赖 download、loader、version 或 settings：
//   - Locate 是纯函数，只负责把官方 URL 映射成有序的候选位置；
//   - Selector 持有进程内的下载源模式读取函数与短期健康状态；
//   - 具体的 HTTP 请求、校验与落盘由各调用方负责。

package source

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProviderID 标识一个下载来源。
type ProviderID string

const (
	// ProviderOfficial 是官方来源。
	ProviderOfficial ProviderID = "official"
	// ProviderBMCLAPI 是 BMCLAPI 镜像来源。
	ProviderBMCLAPI ProviderID = "bmclapi"
)

// Mode 是用户选择的下载源模式。
type Mode string

const (
	// ModeAuto 表示自动选择：官方优先，官方慢/失败时切到 BMCLAPI。
	ModeAuto Mode = "auto"
	// ModeOfficial 表示只使用官方源。
	ModeOfficial Mode = "official"
	// ModeBMCLAPI 表示优先使用 BMCLAPI。
	ModeBMCLAPI Mode = "bmclapi"
)

// ParseMode 解析并校验持久化的模式字符串。
func ParseMode(raw string) (Mode, bool) {
	switch Mode(strings.ToLower(strings.TrimSpace(raw))) {
	case ModeAuto:
		return ModeAuto, true
	case ModeOfficial:
		return ModeOfficial, true
	case ModeBMCLAPI:
		return ModeBMCLAPI, true
	default:
		return "", false
	}
}

// Category 区分不同请求类别的健康状态，避免一个端点的慢速影响全部下载。
type Category string

const (
	// CategoryFile 是文件传输（下载队列）。
	CategoryFile Category = "file"
	// CategoryMetadata 是版本清单、版本 JSON、目录与 profile 等元数据。
	CategoryMetadata Category = "metadata"
	// CategoryChecksum 是 .sha1 与大小探测等校验请求。
	CategoryChecksum Category = "checksum"
)

// Location 是一个候选下载位置及其来源。
type Location struct {
	URL      string
	Provider ProviderID
}

const (
	bmclapiScheme       = "https"
	bmclapiHost         = "bmclapi2.bangbang93.com"
	bmclapiBase         = "https://" + bmclapiHost
	defaultCooldown     = 2 * time.Minute
	defaultBMCLInterval = 100 * time.Millisecond
)

// mirrorRule 描述一个 host 下的路径前缀映射规则。
type mirrorRule struct {
	host         string
	pathPrefix   string
	mirrorPrefix string
}

// mirrorRules 是唯一的官方 URL → BMCLAPI 路径映射表。
//
// 规则按路径前缀匹配；更长的前缀必须排在更短的前缀之前（目前同一 host
// 只有一条规则）。新增 host/仓库必须在这里显式登记并补映射测试。
var mirrorRules = []mirrorRule{
	{host: "piston-meta.mojang.com", pathPrefix: "/", mirrorPrefix: "/"},
	{host: "piston-data.mojang.com", pathPrefix: "/", mirrorPrefix: "/"},
	{host: "launcher.mojang.com", pathPrefix: "/", mirrorPrefix: "/"},
	{host: "launchermeta.mojang.com", pathPrefix: "/", mirrorPrefix: "/"},
	{host: "libraries.minecraft.net", pathPrefix: "/", mirrorPrefix: "/maven/"},
	{host: "maven.minecraftforge.net", pathPrefix: "/", mirrorPrefix: "/maven/"},
	{host: "files.minecraftforge.net", pathPrefix: "/maven/", mirrorPrefix: "/maven/"},
	{host: "maven.fabricmc.net", pathPrefix: "/", mirrorPrefix: "/maven/"},
	{host: "maven.neoforged.net", pathPrefix: "/releases/", mirrorPrefix: "/maven/"},
	{host: "maven.quiltmc.org", pathPrefix: "/repository/release/", mirrorPrefix: "/maven/"},
	{host: "meta.fabricmc.net", pathPrefix: "/", mirrorPrefix: "/fabric-meta/"},
	{host: "meta.quiltmc.org", pathPrefix: "/", mirrorPrefix: "/quilt-meta/"},
}

// Locate 返回官方地址在指定模式下的候选位置。
//
// 次序只由模式决定：official 仅官方；bmclapi 镜像在前、官方在后；auto
// 官方在前、镜像在后。自动模式的运行时健康状态由 Selector.Order 调整，
// 不改变这里返回的候选集合。未知 host/路径、带查询串/片段、非 HTTPS 或
// 含 userinfo 的地址不会生成镜像候选，只保留官方位置。
func Locate(officialURL string, mode Mode) []Location {
	trimmed := strings.TrimSpace(officialURL)
	if trimmed == "" {
		return nil
	}
	official := Location{URL: trimmed, Provider: ProviderOfficial}
	if mode == ModeOfficial {
		return []Location{official}
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, "https") ||
		parsed.Hostname() == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return []Location{official}
	}
	mirrorPath, mapped := bmclapiPath(strings.ToLower(parsed.Hostname()), parsed.EscapedPath())
	if !mapped {
		return []Location{official}
	}
	mirror := buildMirrorURL(mirrorPath)
	if mirror == "" {
		return []Location{official}
	}
	if mode == ModeBMCLAPI {
		return []Location{{URL: mirror, Provider: ProviderBMCLAPI}, official}
	}
	return []Location{official, {URL: mirror, Provider: ProviderBMCLAPI}}
}

func buildMirrorURL(mirrorPath string) string {
	if !strings.HasPrefix(mirrorPath, "/") {
		return ""
	}
	candidate := bmclapiBase + mirrorPath
	parsed, err := url.Parse(candidate)
	if err != nil || parsed == nil || !strings.EqualFold(parsed.Scheme, bmclapiScheme) ||
		!strings.EqualFold(parsed.Hostname(), bmclapiHost) || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.EscapedPath() != mirrorPath {
		return ""
	}
	return candidate
}

// bmclapiPath 把官方 host+转义路径转换为 BMCLAPI 路径。
func bmclapiPath(host, escapedPath string) (string, bool) {
	if host == "resources.download.minecraft.net" {
		clean := strings.TrimPrefix(escapedPath, "/")
		parts := strings.Split(clean, "/")
		if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 40 || parts[0] != parts[1][:2] {
			return "", false
		}
		for _, char := range parts[0] + parts[1] {
			if !strings.ContainsRune("0123456789abcdef", char) {
				return "", false
			}
		}
		return "/assets/" + clean, true
	}
	for _, rule := range mirrorRules {
		if rule.host != host {
			continue
		}
		if !strings.HasPrefix(escapedPath, rule.pathPrefix) {
			continue
		}
		remainder := strings.TrimPrefix(escapedPath, rule.pathPrefix)
		if remainder == "" || !safeEscapedPath(remainder) {
			return "", false
		}
		return rule.mirrorPrefix + remainder, true
	}
	return "", false
}

// safeEscapedPath 拒绝空路径段之外的路径穿越与明显异常片段。
func safeEscapedPath(path string) bool {
	if strings.Contains(path, "\\") || strings.HasPrefix(path, "/") {
		return false
	}
	for _, segment := range strings.Split(path, "/") {
		decoded, err := url.PathUnescape(segment)
		if err != nil {
			return false
		}
		if decoded == "." || decoded == ".." || strings.Contains(decoded, "\\") {
			return false
		}
	}
	return true
}

// ParseRetryAfter 解析 429/503 响应里的 Retry-After。
func ParseRetryAfter(raw string, now time.Time) time.Duration {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		if seconds <= 0 {
			return 0
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		if delay := when.Sub(now); delay > 0 {
			return delay
		}
	}
	return 0
}

// SelectorOptions 是 Selector 的构造参数。
type SelectorOptions struct {
	// ModeProvider 读取当前模式；nil 表示始终 auto。
	ModeProvider func() Mode
	// Now 为时钟；nil 表示 time.Now。
	Now func() time.Time
	// Cooldown 为失败/慢速冷却；<=0 时使用 2 分钟。
	Cooldown time.Duration
	// BMCLAPIInterval 是 BMCLAPI 相邻请求启动的最小间隔；<0 表示禁用。
	// 0 表示使用默认 100ms。
	BMCLAPIInterval time.Duration
}

type healthKey struct {
	provider ProviderID
	category Category
}

// Selector 持有进程内的模式读取与健康/慢速状态。
//
// 它被文件传输与元数据客户端共享：自动模式下官方在某个类别里失败/变慢
// 后，后续同类请求会暂时先走 BMCLAPI；官方恢复后重新回到官方优先。
type Selector struct {
	mu           sync.Mutex
	modeProvider func() Mode
	now          func() time.Time
	cooldown     time.Duration
	interval     time.Duration
	slowUntil    map[healthKey]time.Time
	nextBMCL     time.Time
}

// NewSelector 构造一个选择器。
func NewSelector(options SelectorOptions) *Selector {
	modeProvider := options.ModeProvider
	if modeProvider == nil {
		modeProvider = func() Mode { return ModeAuto }
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	cooldown := options.Cooldown
	if cooldown <= 0 {
		cooldown = defaultCooldown
	}
	interval := options.BMCLAPIInterval
	if interval == 0 {
		interval = defaultBMCLInterval
	}
	if interval < 0 {
		interval = 0
	}
	return &Selector{
		modeProvider: modeProvider,
		now:          now,
		cooldown:     cooldown,
		interval:     interval,
		slowUntil:    make(map[healthKey]time.Time),
	}
}

var (
	defaultSelectorMu sync.RWMutex
	// 默认在未装配设置服务时保持最保守的仅官方行为；生产装配层会注入
	// settings 中的 auto/official/bmclapi，新用户默认得到 auto。
	defaultSelector = NewSelector(SelectorOptions{ModeProvider: func() Mode { return ModeOfficial }})
)

// DefaultSelector 返回进程共享的默认选择器。
func DefaultSelector() *Selector {
	defaultSelectorMu.RLock()
	defer defaultSelectorMu.RUnlock()
	return defaultSelector
}

// SetDefaultSelector 替换进程共享选择器（装配/测试使用）。
func SetDefaultSelector(selector *Selector) {
	if selector == nil {
		return
	}
	defaultSelectorMu.Lock()
	defaultSelector = selector
	defaultSelectorMu.Unlock()
}

// SetDefaultModeProvider 注入读取当前模式的函数。
func SetDefaultModeProvider(provider func() Mode) {
	DefaultSelector().SetModeProvider(provider)
}

// SetModeProvider 更新选择器的模式读取函数。
func (s *Selector) SetModeProvider(provider func() Mode) {
	if s == nil {
		return
	}
	if provider == nil {
		provider = func() Mode { return ModeAuto }
	}
	s.mu.Lock()
	s.modeProvider = provider
	s.mu.Unlock()
}

// Mode 返回当前模式；未知值按 auto 处理。
func (s *Selector) Mode() Mode {
	if s == nil {
		return ModeAuto
	}
	s.mu.Lock()
	provider := s.modeProvider
	s.mu.Unlock()
	if provider == nil {
		return ModeAuto
	}
	switch provider() {
	case ModeOfficial:
		return ModeOfficial
	case ModeBMCLAPI:
		return ModeBMCLAPI
	default:
		return ModeAuto
	}
}

// Order 按当前模式与短期健康状态对候选做稳定排序。
//
// 冷却中的 provider 会被排到同组候选中未冷却的 provider 之后；同组内部
// 保持 Locate 的基础顺序。official 模式只有一个官方候选。
func (s *Selector) Order(locations []Location, category Category) []Location {
	if len(locations) <= 1 {
		return append([]Location(nil), locations...)
	}
	if s.Mode() == ModeOfficial {
		officialOnly := make([]Location, 0, 1)
		for _, location := range locations {
			if location.Provider == ProviderOfficial {
				officialOnly = append(officialOnly, location)
			}
		}
		return officialOnly
	}
	now := s.now()
	ready := make([]Location, 0, len(locations))
	deferred := make([]Location, 0, len(locations))
	s.mu.Lock()
	for _, location := range locations {
		if until, exists := s.slowUntil[healthKey{provider: location.Provider, category: category}]; exists {
			if now.Before(until) {
				deferred = append(deferred, location)
				continue
			}
			delete(s.slowUntil, healthKey{provider: location.Provider, category: category})
		}
		ready = append(ready, location)
	}
	s.mu.Unlock()
	return append(ready, deferred...)
}

// MarkFailure 记录某个 provider 在某个类别上的短期失败/慢速。
func (s *Selector) MarkFailure(provider ProviderID, category Category, cooldown time.Duration) {
	if s == nil || provider == "" {
		return
	}
	if cooldown <= 0 {
		cooldown = s.cooldown
	}
	until := s.now().Add(cooldown)
	s.mu.Lock()
	s.slowUntil[healthKey{provider: provider, category: category}] = until
	s.mu.Unlock()
}

// MarkSuccess 清除某个 provider 在某个类别上的失败/慢速记录。
func (s *Selector) MarkSuccess(provider ProviderID, category Category) {
	if s == nil {
		return
	}
	s.mu.Lock()
	delete(s.slowUntil, healthKey{provider: provider, category: category})
	s.mu.Unlock()
}

// Reset 清空全部健康/慢速状态。
func (s *Selector) Reset() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.slowUntil = make(map[healthKey]time.Time)
	s.nextBMCL = time.Time{}
	s.mu.Unlock()
}

// Wait 在 BMCLAPI 请求开始前执行 provider 级的最小启动间隔节流。
func (s *Selector) Wait(ctx context.Context, provider ProviderID) error {
	if s == nil || provider != ProviderBMCLAPI || s.interval <= 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	now := time.Now()
	start := s.nextBMCL
	if start.Before(now) {
		start = now
	}
	s.nextBMCL = start.Add(s.interval)
	s.mu.Unlock()
	delay := time.Until(start)
	if delay <= 0 {
		return nil
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
