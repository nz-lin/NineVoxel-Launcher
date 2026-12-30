package launch

import (
	"archive/zip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/httpclient"
	"example.com/ninevoxel/launcher/internal/lwjgl2arm64"
	"example.com/ninevoxel/launcher/internal/settings"
)

const (
	lwjgl2Arm64OverlayDirName   = "runtime-overlays"
	lwjgl2Arm64OverlayRevision  = "lwjgl2-arm64-v1"
	lwjgl2Arm64OverlayReadyFile = ".overlay-ready"
)

// lwjgl2Arm64OverlayContext 描述一次启动使用的独立 arm64 LWJGL2 叠加层位置。
//
// RootDir 下包含 `libraries/` 目录（3 个替换主 jar 按 Maven 布局存放）；
// NativesDir 为独立的 arm64 原生库目录，绝不指向或改写 `.minecraft/natives`。
type lwjgl2Arm64OverlayContext struct {
	RootDir    string
	NativesDir string
}

var (
	// overlayPrepareMu 串行化叠加层准备，避免连续点击启动或多个实例并发首次启动时重复下载/解压。
	overlayPrepareMu sync.Mutex

	overlayHTTPClient = &http.Client{
		Transport: httpclient.UseHTTP11(http.DefaultTransport.(*http.Transport).Clone()),
		Timeout:   180 * time.Second,
	}

	// fetchOverlayArtifact 是可测试接缝：测试替换为本地构造字节流，无需真实外网。
	fetchOverlayArtifact  = downloadOverlayArtifactHTTP
	lwjgl2OverlayDataRoot = resolveResourceRoot
)

// resolveLWJGL2Arm64Mode 解析实例模式与全局模式，返回归一化后的 auto / on / off。
func resolveLWJGL2Arm64Mode(instanceMode string) string {
	switch instanceMode {
	case string(LWJGL2Arm64ForceOn):
		return string(LWJGL2Arm64ForceOn)
	case string(LWJGL2Arm64Off):
		return string(LWJGL2Arm64Off)
	case string(LWJGL2Arm64Auto):
		return string(LWJGL2Arm64Auto)
	}
	switch strings.TrimSpace(launchSettingString(settings.KeyLaunchLWJGL2Arm64Mode, string(LWJGL2Arm64Auto))) {
	case string(LWJGL2Arm64Off):
		return string(LWJGL2Arm64Off)
	case string(LWJGL2Arm64ForceOn):
		return string(LWJGL2Arm64ForceOn)
	default:
		return string(LWJGL2Arm64Auto)
	}
}

// prepareLWJGL2Arm64Overlay 在需要时把 arm64 LWJGL2 制品准备到数据根下的独立目录。
//
// 返回 nil 表示本次启动不启用叠加层（off、非 macOS、非 LWJGL2、auto 且目标 Java 非 arm64）。
// 不修改实例 core、官方清单或 .minecraft/natives；返回 nil 时不写任何文件、不发起网络请求。
func prepareLWJGL2Arm64Overlay(
	ctx context.Context,
	instanceMode, javaPath string,
	libraries []libraryJSON,
) (*lwjgl2Arm64OverlayContext, *Error) {
	mode := resolveLWJGL2Arm64Mode(instanceMode)
	if mode == string(LWJGL2Arm64Off) || !lwjgl2arm64.Enabled() {
		return nil, nil
	}
	coordinates := make([]string, 0, len(libraries))
	for _, library := range libraries {
		coordinates = append(coordinates, library.Name)
	}
	if !lwjgl2arm64.HasLegacyLWJGL2(coordinates) {
		return nil, nil
	}

	trimmedJava := strings.TrimSpace(javaPath)
	if trimmedJava == "" {
		return nil, newInputError(ErrorCodeLaunchRequest, "LWJGL2 ARM 原生适配需要先解析目标 Java 路径。")
	}
	resolvedJava := trimmedJava
	if evaluated, err := filepath.EvalSymlinks(trimmedJava); err == nil {
		resolvedJava = evaluated
	}
	architectures, archErr := lwjgl2arm64.MachOArchitectures(resolvedJava)
	hasARM64 := archErr == nil && lwjgl2arm64.ArchitecturesContainARM64(architectures)
	if !hasARM64 {
		if mode == string(LWJGL2Arm64ForceOn) {
			if archErr != nil {
				return nil, newInputError(ErrorCodeLaunchRequest,
					"已强制开启旧版 LWJGL2 ARM 适配，但无法读取所选 Java 的可执行文件架构。请确认 Java 路径有效，或改为「自动」/「关闭」。")
			}
			return nil, newInputError(ErrorCodeLaunchRequest,
				fmt.Sprintf("已强制开启旧版 LWJGL2 ARM 适配，但当前 Java 架构为 %s（不含 arm64）。请改用 Apple Silicon 原生 Java，或将该选项改为「自动」/「关闭」。",
					strings.Join(architectures, ", ")))
		}
		// auto 模式遇到 x86_64 Java（Rosetta）时保持官方 x86 库与原有 natives 目录，让 JVM 自己加载匹配架构。
		return nil, nil
	}

	dataRoot, rootErr := lwjgl2OverlayDataRoot()
	if rootErr != nil {
		return nil, rootErr
	}
	rootDir := filepath.Join(dataRoot, lwjgl2Arm64OverlayDirName, lwjgl2Arm64OverlayRevision)
	nativesDir := filepath.Join(rootDir, "natives")

	overlayPrepareMu.Lock()
	defer overlayPrepareMu.Unlock()

	if !lwjgl2Arm64OverlayReady(rootDir, nativesDir) {
		if err := ensureLWJGL2Arm64OverlayFiles(ctx, rootDir, nativesDir); err != nil {
			return nil, newInputError(ErrorCodeLaunchRequest, "准备旧版 LWJGL2 ARM 适配库失败："+err.Error())
		}
	}

	return &lwjgl2Arm64OverlayContext{RootDir: rootDir, NativesDir: nativesDir}, nil
}

// lwjgl2Arm64OverlayReady 以就绪标记 + 8 个目标文件非空判定可快速复用，不重新哈希大文件。
func lwjgl2Arm64OverlayReady(rootDir, nativesDir string) bool {
	digestBytes, err := os.ReadFile(filepath.Join(rootDir, lwjgl2Arm64OverlayReadyFile))
	if err != nil || strings.TrimSpace(string(digestBytes)) != lwjgl2Arm64SpecDigest() {
		return false
	}
	for _, rel := range lwjgl2Arm64ExpectedFiles() {
		if !nonEmptyRegularFile(filepath.Join(rootDir, filepath.FromSlash(rel))) {
			return false
		}
	}
	return true
}

func nonEmptyRegularFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() > 0
}

func lwjgl2Arm64SpecDigest() string {
	h := sha1.New()
	for _, spec := range lwjgl2arm64.Specs() {
		for _, item := range []*lwjgl2arm64.Download{spec.Artifact, spec.NativeDownload} {
			if item != nil {
				_, _ = h.Write([]byte(item.URL + ":" + item.SHA1 + "\n"))
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))
}

// lwjgl2Arm64ExpectedFiles 返回相对 RootDir 的 3 个 jar 与 natives/ 下 5 个原生文件路径。
func lwjgl2Arm64ExpectedFiles() []string {
	out := make([]string, 0, 8)
	for _, spec := range lwjgl2arm64.Specs() {
		if spec.Artifact != nil {
			out = append(out, "libraries/"+spec.Artifact.Path)
		}
	}
	for _, name := range []string{
		lwjgl2arm64.Arm64LWJGLNativeArchiveEntry,
		lwjgl2arm64.StandardLWJGLNativesFileName,
		"libopenal-aarch64.dylib",
		"libopenal.dylib",
		lwjgl2arm64.StandardJInputNativesFileName,
	} {
		out = append(out, "natives/"+name)
	}
	return out
}

func ensureLWJGL2Arm64OverlayFiles(ctx context.Context, rootDir, nativesDir string) error {
	specs := lwjgl2arm64.Specs()
	archivePaths := make(map[string]string, 2)

	// 1. 下载 3 个主 jar 与 2 个原生压缩包到 Overlay 自己的目录（不进共享库目录或实例 core）。
	for _, spec := range specs {
		if err := ctx.Err(); err != nil {
			return errors.New("操作已取消")
		}
		if spec.Artifact != nil {
			target := filepath.Join(rootDir, "libraries", filepath.FromSlash(spec.Artifact.Path))
			if err := ensureOverlayArtifactFile(ctx, spec.Artifact, target); err != nil {
				return err
			}
		}
		if spec.NativeDownload != nil {
			target := filepath.Join(rootDir, "archives", filepath.Base(filepath.FromSlash(spec.NativeDownload.Path)))
			if err := ensureOverlayArtifactFile(ctx, spec.NativeDownload, target); err != nil {
				return err
			}
			archivePaths[spec.ClassifierKey] = target
		}
	}

	// 2. 按精确白名单解压原生库，避免把 Windows .dll、Linux .so 或纯 x86_64 切片放进 natives 目录。
	lwjglData, openalData, err := extractLWJGLNativesZip(archivePaths["natives-osx"])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(nativesDir, 0o755); err != nil {
		return err
	}
	if err := writeOverlayFileAtomic(filepath.Join(nativesDir, lwjgl2arm64.Arm64LWJGLNativeArchiveEntry), lwjglData); err != nil {
		return err
	}
	if err := writeOverlayFileAtomic(filepath.Join(nativesDir, lwjgl2arm64.StandardLWJGLNativesFileName), lwjglData); err != nil {
		return err
	}
	if err := writeOverlayFileAtomic(filepath.Join(nativesDir, "libopenal-aarch64.dylib"), openalData); err != nil {
		return err
	}
	if err := writeOverlayFileAtomic(filepath.Join(nativesDir, "libopenal.dylib"), openalData); err != nil {
		return err
	}

	jinputData, err := extractSingleZipEntry(archivePaths["natives-all"], lwjgl2arm64.StandardJInputNativesFileName)
	if err != nil {
		return err
	}
	if err := writeOverlayFileAtomic(filepath.Join(nativesDir, lwjgl2arm64.StandardJInputNativesFileName), jinputData); err != nil {
		return err
	}

	// 3. 验证 3 个关键 dylib/jnilib 确实含 arm64 切片后写就绪标记。
	for _, name := range []string{
		lwjgl2arm64.StandardLWJGLNativesFileName,
		"libopenal-aarch64.dylib",
		lwjgl2arm64.StandardJInputNativesFileName,
	} {
		archs, err := lwjgl2arm64.MachOArchitectures(filepath.Join(nativesDir, name))
		if err != nil || !lwjgl2arm64.ArchitecturesContainARM64(archs) {
			return fmt.Errorf("原生库 %s 不含 arm64 架构切片", name)
		}
	}

	return writeOverlayFileAtomic(filepath.Join(rootDir, lwjgl2Arm64OverlayReadyFile), []byte(lwjgl2Arm64SpecDigest()))
}

func ensureOverlayArtifactFile(ctx context.Context, item *lwjgl2arm64.Download, target string) error {
	if nonEmptyRegularFile(target) && fileSHA1Matches(target, item.SHA1, item.Size) {
		return nil
	}
	return fetchOverlayArtifact(ctx, item, target)
}

func downloadOverlayArtifactHTTP(ctx context.Context, item *lwjgl2arm64.Download, target string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, item.URL, nil)
	if err != nil {
		return err
	}
	resp, err := overlayHTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("下载失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载返回 HTTP %d", resp.StatusCode)
	}
	return writeAndVerifyDownload(target, resp.Body, item.SHA1, item.Size)
}

func writeAndVerifyDownload(target string, body io.Reader, expectedSHA1 string, expectedSize int64) (err error) {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	part := target + ".part"
	defer func() {
		if err != nil {
			_ = os.Remove(part)
		}
	}()

	file, err := os.Create(part)
	if err != nil {
		return err
	}
	hasher := sha1.New()
	written, copyErr := io.Copy(io.MultiWriter(file, hasher), body)
	closeErr := file.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if expectedSize > 0 && written != expectedSize {
		return fmt.Errorf("下载大小不符（期望 %d，实际 %d）", expectedSize, written)
	}
	if got := hex.EncodeToString(hasher.Sum(nil)); !strings.EqualFold(got, expectedSHA1) {
		return errors.New("下载文件 SHA-1 校验失败")
	}
	return os.Rename(part, target)
}

func fileSHA1Matches(path, expectedSHA1 string, expectedSize int64) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() != expectedSize {
		return false
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	hasher := sha1.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return false
	}
	return strings.EqualFold(hex.EncodeToString(hasher.Sum(nil)), expectedSHA1)
}

func extractLWJGLNativesZip(path string) (lwjglLib, openalLib []byte, err error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, errors.New("缺少原生压缩包路径")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, nil, fmt.Errorf("原生压缩包无效：%w", err)
	}
	defer archive.Close()
	wanted := map[string]bool{
		lwjgl2arm64.Arm64LWJGLNativeArchiveEntry: true,
		"libopenal-aarch64.dylib":                true,
	}
	found := make(map[string][]byte, 2)
	for _, file := range archive.File {
		// 只接受根目录直接平铺的普通文件，避免目录穿越或嵌套路径歧义。
		if !wanted[file.Name] || file.FileInfo().IsDir() {
			continue
		}
		data, readErr := readZipEntryBytes(file, file.Name)
		if readErr != nil {
			return nil, nil, readErr
		}
		found[file.Name] = data
	}
	if found[lwjgl2arm64.Arm64LWJGLNativeArchiveEntry] == nil || found["libopenal-aarch64.dylib"] == nil {
		return nil, nil, errors.New("LWJGL 原生压缩包缺少 arm64 库文件")
	}
	return found[lwjgl2arm64.Arm64LWJGLNativeArchiveEntry], found["libopenal-aarch64.dylib"], nil
}

func extractSingleZipEntry(path, entryName string) ([]byte, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("缺少原生压缩包路径")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, fmt.Errorf("原生压缩包无效：%w", err)
	}
	defer archive.Close()
	for _, file := range archive.File {
		if file.Name == entryName && !file.FileInfo().IsDir() {
			return readZipEntryBytes(file, entryName)
		}
	}
	return nil, fmt.Errorf("原生压缩包缺少所需文件 %s", entryName)
}

func readZipEntryBytes(file *zip.File, name string) ([]byte, error) {
	if file == nil {
		return nil, fmt.Errorf("原生压缩包缺少所需文件 %s", name)
	}
	if file.UncompressedSize64 == 0 || file.UncompressedSize64 > 64<<20 {
		return nil, fmt.Errorf("原生库 %s 大小异常", name)
	}
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	data, err := io.ReadAll(io.LimitReader(reader, int64(file.UncompressedSize64)+1))
	if err != nil || uint64(len(data)) != file.UncompressedSize64 {
		return nil, fmt.Errorf("读取原生库 %s 失败", name)
	}
	return data, nil
}

func writeOverlayFileAtomic(target string, data []byte) error {
	if len(data) == 0 {
		return errors.New("拒绝写入空文件")
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	part := target + ".tmp"
	if err := os.WriteFile(part, data, 0o755); err != nil {
		return err
	}
	if err := os.Chmod(part, 0o755); err != nil {
		_ = os.Remove(part)
		return err
	}
	if err := os.Rename(part, target); err != nil {
		_ = os.Remove(part)
		return err
	}
	return nil
}
