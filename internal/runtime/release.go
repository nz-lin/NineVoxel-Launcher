package runtime

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// runtimeSourceDialTimeout 是第三方 Java 来源建立连接的超时。
	runtimeSourceDialTimeout = 10 * time.Second

	// runtimeSourceOverallTimeout 是单次第三方来源 API 请求的整体超时。
	runtimeSourceOverallTimeout = 30 * time.Second

	// runtimeSourceMaxRedirects 是允许的最大重定向跳数。
	runtimeSourceMaxRedirects = 3

	// runtimeSourceInstallTimeout 是第三方 Java 安装流程的整体超时。
	//
	// 归档约 200 MiB，慢速网络下需要数分钟；30 分钟与官方安装保持同一量级。
	runtimeSourceInstallTimeout = 30 * time.Minute

	// runtimeSourceCopyBufferSize 是下载归档时的拷贝缓冲区大小。
	runtimeSourceCopyBufferSize = 64 * 1024
)

// JavaRelease 描述某个 Java 大版本可从第三方来源获取的最新构建。
//
// 目前唯一来源是 Azul Zulu；保留中性类型名，避免共享的下载/校验/安装流程
// 与某个厂商耦合。
type JavaRelease struct {
	// Major 是主版本号。
	Major int
	// Semver 是语义化版本（用于展示）。
	Semver string
	// FullVersion 是 OpenJDK 版本串（落库的 `full_version`）。
	FullVersion string
	// OS 是 Azul API 返回的操作系统标识（windows / macos / linux）。
	OS string
	// Arch 是实际下载产物对应的架构段（x64 / aarch64）。
	//
	// Windows ARM64 上的旧版本 Java 会通过 x64 仿真运行，因此该字段不一定
	// 等于当前进程架构；安装记录与 runtimeId 都必须使用它。
	Arch string
	// OfficialURL 是官方归档地址。
	OfficialURL string
	// FileName 是归档文件名。
	FileName string
	// SizeBytes 是归档字节数。
	SizeBytes int64
	// SHA256 是归档的 SHA-256（小写十六进制）。
	SHA256 string
	// ExecutableRel 是解压后必须存在的 java 可执行文件相对路径。
	ExecutableRel string
}

// sourceRedirectError 表示一次被拒绝的重定向。
type sourceRedirectError struct {
	// message 是中文原因。
	message string
}

// Error 实现 error 接口。
func (e *sourceRedirectError) Error() string {
	return e.message
}

// sourceVersionToken 把完整版本串归一化成 runtimeId 里可用的版本段。
//
// 例：`21.0.13+9-LTS` → `21.0.13`。规则：先丢掉 `+` 之后的构建号，
// 再去掉尾部的 `-LTS` 标记，最后交给 sanitizeIDPart 收紧字符集。
func sourceVersionToken(fullVersion string) string {
	trimmed := strings.TrimSpace(fullVersion)
	if index := strings.Index(trimmed, "+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	lower := strings.ToLower(trimmed)
	lower = strings.TrimSuffix(lower, "-lts")
	return sanitizeIDPart(lower)
}

// sourceArchiveFileName 从归档地址里取出文件名。
//
// 最后一段是文件名；这里要求它不含路径分隔符与 `..`，避免把地址里的内容
// 当成路径用。
func sourceArchiveFileName(officialURL string) (string, *AppError) {
	parsed, parseErr := url.Parse(strings.TrimSpace(officialURL))
	if parseErr != nil || parsed == nil {
		return "", newInputError(ErrorCodeRuntimeSource, messageRuntimeSourceRequestFailed)
	}
	escaped := parsed.EscapedPath()
	index := strings.LastIndex(escaped, "/")
	if index < 0 || index == len(escaped)-1 {
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourcePackageMissing, false)
	}
	name, unescapeErr := url.PathUnescape(escaped[index+1:])
	if unescapeErr != nil {
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourcePackageMissing, false)
	}
	name = strings.TrimSpace(name)
	if name == "" || strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return "", newExternalError(ErrorCodeRuntimeSource, messageRuntimeSourcePackageMissing, false)
	}
	return name, nil
}

// isSHA256Hex 判断字符串是否为 64 位小写十六进制。
func isSHA256Hex(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, char := range value {
		switch {
		case char >= '0' && char <= '9':
		case char >= 'a' && char <= 'f':
		default:
			return false
		}
	}
	return true
}

// flattenSingleTopDirectory 剥掉归档解压后唯一的顶层目录。
//
// JDK 归档固定带一层顶层目录，安装目录里不应再套这一层。顶层不是
// 「恰好一个目录」时直接失败：多条目可能是打包方式变了，猜一个「看起来
// 像根」的目录会让用户拿到结构不可预期的运行时。
func flattenSingleTopDirectory(directory string) (string, *AppError) {
	entries, readErr := os.ReadDir(directory)
	if readErr != nil {
		return "", newSystemError(ErrorCodeRuntimeUnpack, messageRuntimeArchiveUnreadable, false)
	}
	if len(entries) != 1 || !entries[0].IsDir() {
		return "", newInputError(ErrorCodeRuntimeUnpack, messageRuntimeArchiveTopLevelInvalid)
	}
	return filepath.Join(directory, entries[0].Name()), nil
}
