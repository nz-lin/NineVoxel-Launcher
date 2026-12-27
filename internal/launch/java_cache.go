// 本文件缓存 `java -version` 的三层校验结果。
//
// 为什么需要缓存：每次启动都会在构建启动计划前校验 Java 可执行文件，其中
// `java -version` 是一次真实的子进程冷启动（本机实测约 1.3 秒）。同一路径的
// Java 文件在大小与修改时间都没变时，可执行性与主版本结论不会变化，可以安全
// 复用；文件被替换或更新会改变 stat 指纹并自动失效。
//
// 边界：只缓存校验通过的结果；缓存驻留进程内、最多 64 项，不写盘、不记录
// 完整路径到日志或界面。调用方拿到的 Warnings 是副本，避免被外部修改污染缓存。

package launch

import (
	"os"
	"runtime"
	"strings"
	"sync"
)

const maxJavaProbeCacheEntries = 64

type javaProbeCacheEntry struct {
	size   int64
	modNs  int64
	result JavaValidationResult
}

var javaProbeCache = struct {
	mu      sync.Mutex
	entries map[string]javaProbeCacheEntry
}{entries: make(map[string]javaProbeCacheEntry)}

func javaProbeCacheKey(absPath string) string {
	cleaned := absPath
	if runtime.GOOS == "windows" {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned
}

func cloneJavaProbeResult(result JavaValidationResult) JavaValidationResult {
	cloned := result
	cloned.Warnings = append([]string(nil), result.Warnings...)
	return cloned
}

// lookupCachedJavaProbe 在文件 stat 指纹未变化时返回缓存副本。
func lookupCachedJavaProbe(absPath string) (JavaValidationResult, bool) {
	info, err := os.Stat(absPath)
	if err != nil || !info.Mode().IsRegular() {
		return JavaValidationResult{}, false
	}
	key := javaProbeCacheKey(absPath)
	javaProbeCache.mu.Lock()
	defer javaProbeCache.mu.Unlock()
	entry, ok := javaProbeCache.entries[key]
	if !ok {
		return JavaValidationResult{}, false
	}
	if entry.size != info.Size() || entry.modNs != info.ModTime().UnixNano() {
		delete(javaProbeCache.entries, key)
		return JavaValidationResult{}, false
	}
	return cloneJavaProbeResult(entry.result), true
}

// storeCachedJavaProbe 只缓存通过的校验结果，并以当前文件指纹作为版本。
func storeCachedJavaProbe(absPath string, result JavaValidationResult) {
	if !result.Valid {
		return
	}
	info, err := os.Stat(absPath)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	key := javaProbeCacheKey(absPath)
	javaProbeCache.mu.Lock()
	defer javaProbeCache.mu.Unlock()
	if javaProbeCache.entries == nil {
		javaProbeCache.entries = make(map[string]javaProbeCacheEntry)
	}
	if _, exists := javaProbeCache.entries[key]; !exists && len(javaProbeCache.entries) >= maxJavaProbeCacheEntries {
		// 简单的容量上限：路径数量极少超过上限，满了整体清空即可。
		javaProbeCache.entries = make(map[string]javaProbeCacheEntry)
	}
	javaProbeCache.entries[key] = javaProbeCacheEntry{
		size:   info.Size(),
		modNs:  info.ModTime().UnixNano(),
		result: cloneJavaProbeResult(result),
	}
}
