package launch

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"example.com/ninevoxel/launcher/internal/lwjgl2arm64"
	"example.com/ninevoxel/launcher/internal/settings"
)

// fakeMachOBytes 构造带指定 CPU 类型的最小薄 Mach-O 头（足够 MachOArchitectures 解析）。
func fakeMachOBytes(cpu uint32) []byte {
	buf := make([]byte, 64)
	copy(buf, []byte{0xcf, 0xfa, 0xed, 0xfe})
	binary.LittleEndian.PutUint32(buf[4:8], cpu)
	for i := 8; i < len(buf); i++ {
		buf[i] = 0x41
	}
	return buf
}

func buildFakeZip(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(entries[name]); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// installFakeOverlayDownloader 用内存合成的 jar/zip 替换下载器，并记录下载次数。
func installFakeOverlayDownloader(t *testing.T) *int {
	t.Helper()
	calls := new(int)
	arm64Dylib := fakeMachOBytes(0x0100000C)
	lwjglZip := buildFakeZip(t, map[string][]byte{
		"liblwjgl-macos-aarch64.dylib": arm64Dylib,
		"libopenal-aarch64.dylib":      fakeMachOBytes(0x0100000C),
		// 以下噪音文件不应进入 Overlay natives 目录：
		"liblwjgl-macos-amd64.dylib": []byte("x86-only-dylib"),
	})
	jinputZip := buildFakeZip(t, map[string][]byte{
		"libjinput-osx.jnilib":       fakeMachOBytes(0x0100000C),
		"jinput-windows64.dll":       []byte("windows-pe"),
		"libjinput-linux64.so":       []byte("linux-elf"),
		"libjinput-osx-amd64.jnilib": nil,
	})

	original := testSvc.fetchOverlayArtifact
	t.Cleanup(func() { testSvc.fetchOverlayArtifact = original })
	testSvc.fetchOverlayArtifact = func(_ context.Context, item *lwjgl2arm64.Download, target string) error {
		*calls++
		var payload []byte
		switch {
		case strings.HasSuffix(item.URL, "-natives-osx.jar"):
			payload = lwjglZip
		case strings.HasSuffix(item.URL, "-natives-all.jar"):
			payload = jinputZip
		default:
			payload = []byte("fake-jar:" + item.Path)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, payload, 0o644)
	}
	return calls
}

func overrideOverlayDataRoot(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	orig := testSvc.lwjgl2OverlayDataRoot
	t.Cleanup(func() { testSvc.lwjgl2OverlayDataRoot = orig })
	testSvc.lwjgl2OverlayDataRoot = func() (string, *Error) { return dir, nil }
	return dir
}

func overrideGlobalModeSetting(t *testing.T, value string) {
	t.Helper()
	orig := testSvc.launchSettingString
	t.Cleanup(func() { testSvc.launchSettingString = orig })
	testSvc.launchSettingString = func(key, fallback string) string {
		if key == settings.KeyLaunchLWJGL2Arm64Mode {
			if value == "" {
				return fallback
			}
			return value
		}
		return fallback
	}
}

// snapshotDirectoryHashes 计算目录下所有子目录与文件的相对路径 -> SHA-256/目录标记。
func snapshotDirectoryHashes(t *testing.T, root string) map[string]string {
	t.Helper()
	result := make(map[string]string)
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			result[rel+"/"] = "dir"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		result[rel] = hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func buildLWJGL2Fixture(t *testing.T) (gameRoot, coreRoot string, merged *mergedVersion, libraries []libraryJSON) {
	t.Helper()
	base := t.TempDir()
	gameRoot = filepath.Join(base, ".minecraft")
	coreRoot = filepath.Join(base, "core")
	versionDir := filepath.Join(coreRoot, "versions", "1.7.10")
	if err := os.MkdirAll(filepath.Join(gameRoot, "natives"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(versionDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// 官方原版库：只有官方坐标 jar，且全部在 core 内。
	officialJars := map[string]string{
		"org/lwjgl/lwjgl/lwjgl/2.9.1/lwjgl-2.9.1.jar":                   "official-lwjgl",
		"org/lwjgl/lwjgl/lwjgl_util/2.9.1/lwjgl_util-2.9.1.jar":         "official-lwjgl-util",
		"org/lwjgl/lwjgl/lwjgl-platform/2.9.1/lwjgl-platform-2.9.1.jar": "official-lwjgl-platform",
		"net/java/jinput/jinput/2.0.5/jinput-2.0.5.jar":                 "official-jinput",
		"org/apache/commons/commons-lang3/3.1/commons-lang3-3.1.jar":    "official-commons",
	}
	for rel, content := range officialJars {
		abs := filepath.Join(coreRoot, "libraries", filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(gameRoot, "natives", "liblwjgl.jnilib"), []byte("official-x86-liblwjgl"), 0o644); err != nil {
		t.Fatal(err)
	}

	doc := `{
  "id": "1.7.10",
  "type": "release",
  "mainClass": "net.minecraft.client.main.Main",
  "assets": "1.7.10",
  "minecraftArguments": "--username ${auth_player_name}",
  "libraries": [
    {"name": "org.lwjgl.lwjgl:lwjgl:2.9.1"},
    {"name": "org.lwjgl.lwjgl:lwjgl_util:2.9.1"},
    {"name": "org.lwjgl.lwjgl:lwjgl-platform:2.9.1", "natives": {"osx": "natives-osx"}},
    {"name": "net.java.jinput:jinput:2.0.5"},
    {"name": "net.java.jinput:jinput-platform:2.0.5", "natives": {"osx": "natives-osx"}},
    {"name": "org.apache.commons:commons-lang3:3.1"}
  ]
}`
	if err := os.WriteFile(filepath.Join(versionDir, "1.7.10.json"), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(versionDir, "1.7.10.jar"), []byte("client"), 0o644); err != nil {
		t.Fatal(err)
	}

	outcome := loadMergedVersion(coreRoot, "1.7.10")
	if outcome.merged == nil {
		t.Fatalf("合并版本加载失败: %s", outcome.reason)
	}
	return gameRoot, coreRoot, outcome.merged, outcome.merged.Libraries
}

func TestLWJGL2Arm64OverlayModesAndCoreImmutability(t *testing.T) {
	// 叠加层仅在 darwin 上启用（lwjgl2arm64.Enabled 按宿主 GOOS 门控）。
	// 注入 darwin 让本用例在 Windows/Linux CI 上也走真实分支：
	// Mach-O 解析是纯文件字节解析，下载已有 mock，行为与 macOS 一致。
	restoreHostOS := lwjgl2arm64.SetHostGOOSForTest("darwin")
	t.Cleanup(restoreHostOS)
	gameRoot, coreRoot, merged, libraries := buildLWJGL2Fixture(t)
	dataRoot := overrideOverlayDataRoot(t)
	fetchCalls := installFakeOverlayDownloader(t)
	ctx := context.Background()

	beforeCore := snapshotDirectoryHashes(t, coreRoot)
	beforeGame := snapshotDirectoryHashes(t, gameRoot)

	// 目标 Java：arm64 与 x86_64 两个模拟二进制。
	javaDir := filepath.Join(t.TempDir(), "jre", "bin")
	for _, dir := range []string{javaDir, filepath.Join(filepath.Dir(javaDir), "lib", "server"), filepath.Join(filepath.Dir(javaDir), "lib")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	arm64Java := filepath.Join(javaDir, "java-arm64")
	if err := os.WriteFile(arm64Java, fakeMachOBytes(0x0100000C), 0o755); err != nil {
		t.Fatal(err)
	}
	x64Java := filepath.Join(javaDir, "java-x64")
	if err := os.WriteFile(x64Java, fakeMachOBytes(0x01000007), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. off：返回 nil，不下载，计划与官方原版一致。
	overrideGlobalModeSetting(t, "off")
	offOverlay, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", arm64Java, libraries)
	if err != nil || offOverlay != nil {
		t.Fatalf("off 不应启用叠加层: overlay=%v err=%v", offOverlay, err)
	}
	if _, ok := os.Stat(dataRoot); !os.IsNotExist(ok) {
		if entries, readErr := os.ReadDir(dataRoot); readErr == nil && len(entries) != 0 {
			t.Fatalf("off 不应在数据根创建任何文件，实际: %v", entries)
		}
	}
	offPlan, planErr := buildLaunchPlanInternal(gameRoot, coreRoot, "1.7.10", merged, nil, nil, AccountIdentity{}, nil)
	if planErr != nil {
		t.Fatalf("off 构建计划失败: %s", planErr.Message)
	}
	offArgs := strings.Join(offPlan.ClassPathEntries, "|")
	if !strings.Contains(offArgs, filepath.Join(coreRoot, "libraries", "org", "lwjgl", "lwjgl", "lwjgl", "2.9.1", "lwjgl-2.9.1.jar")) {
		t.Fatalf("off 计划应使用 core 内的官方 lwjgl-2.9.1.jar: %s", offArgs)
	}

	// 2. auto + x86_64 Java：不注入（即使本机是 Apple Silicon）。
	overrideGlobalModeSetting(t, "auto")
	autoX64Overlay, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", x64Java, libraries)
	if err != nil || autoX64Overlay != nil {
		t.Fatalf("auto + x64 Java 不应注入: overlay=%v err=%v", autoX64Overlay, err)
	}
	if *fetchCalls != 0 {
		t.Fatalf("未启用叠加层时不应下载，实际下载 %d 次", *fetchCalls)
	}

	// 3. on + x86_64 Java：明确报错且不下载、不崩 JVM。
	onX64Overlay, onErr := testSvc.prepareLWJGL2Arm64Overlay(ctx, "on", x64Java, libraries)
	if onErr == nil || onX64Overlay != nil || !strings.Contains(onErr.Message, "x86_64") {
		t.Fatalf("on + x64 Java 应返回可读架构错误: overlay=%v err=%+v", onX64Overlay, onErr)
	}

	// 4. auto + arm64 Java：从 Overlay 注入 3 个 jar 与 natives 目录，core 无感。
	overrideGlobalModeSetting(t, "auto")
	overlay, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", arm64Java, libraries)
	if err != nil || overlay == nil {
		t.Fatalf("auto + arm64 Java 应启用叠加层: overlay=%v err=%+v", overlay, err)
	}
	if *fetchCalls != 5 {
		t.Fatalf("首次准备应下载 5 个制品，实际 %d", *fetchCalls)
	}

	// natives 目录白名单验证：5 个文件齐全、无 windows/linux/amd64 混入。
	entries, readErr := os.ReadDir(overlay.NativesDir)
	if readErr != nil {
		t.Fatal(readErr)
	}
	gotNames := make([]string, 0, len(entries))
	for _, entry := range entries {
		gotNames = append(gotNames, entry.Name())
	}
	sort.Strings(gotNames)
	wantNames := []string{"libjinput-osx.jnilib", "liblwjgl-macos-aarch64.dylib", "liblwjgl.jnilib", "libopenal-aarch64.dylib", "libopenal.dylib"}
	sort.Strings(wantNames)
	if !reflect.DeepEqual(gotNames, wantNames) {
		t.Fatalf("Overlay natives 文件集合不符: 得到 %v，期望 %v", gotNames, wantNames)
	}

	plan, planErr := buildLaunchPlanInternal(gameRoot, coreRoot, "1.7.10", merged, nil, nil, AccountIdentity{}, overlay)
	if planErr != nil {
		t.Fatalf("Overlay 构建计划失败: %s", planErr.Message)
	}
	cpText := strings.Join(plan.ClassPathEntries, string(os.PathListSeparator))
	for _, spec := range lwjgl2arm64.Specs() {
		if spec.Artifact == nil {
			continue
		}
		wantJar := filepath.Join(overlay.RootDir, "libraries", filepath.FromSlash(spec.Artifact.Path))
		if !strings.Contains(cpText, wantJar) {
			t.Errorf("classpath 缺少 Overlay 主 jar: %s\n实际: %s", wantJar, cpText)
		}
	}
	for _, bad := range []string{"lwjgl-2.9.1.jar", "lwjgl_util-2.9.1.jar", "jinput-2.0.5.jar"} {
		if strings.Contains(cpText, bad) {
			t.Errorf("Overlay 计划不应再引用官方 x86 jar %s", bad)
		}
	}
	// 非替换库仍指向实例 core。
	if !strings.Contains(cpText, filepath.Join(coreRoot, "libraries", "org", "apache", "commons", "commons-lang3", "3.1", "commons-lang3-3.1.jar")) {
		t.Errorf("commons-lang3 应仍从实例 core 解析: %s", cpText)
	}
	if plan.NativesDirectory != overlay.NativesDir {
		t.Errorf("plan.NativesDirectory = %q，期望 %q", plan.NativesDirectory, overlay.NativesDir)
	}
	wantNativesArg := "-Djava.library.path=" + overlay.NativesDir
	foundNativesArg := false
	for _, arg := range plan.JVMMajorArgs {
		if arg.Value == wantNativesArg {
			foundNativesArg = true
		}
	}
	if !foundNativesArg {
		t.Errorf("JVM 参数缺少 %s: %+v", wantNativesArg, plan.JVMMajorArgs)
	}
	// 原官方 natives 目录里的旧 x86 liblwjgl.jnilib 未被覆盖。
	rawOfficialNative, _ := os.ReadFile(filepath.Join(gameRoot, "natives", "liblwjgl.jnilib"))
	if string(rawOfficialNative) != "official-x86-liblwjgl" {
		t.Fatalf("原 .minecraft/natives/liblwjgl.jnilib 被改写！")
	}
	// DYLD 注入自动跟随 plan.NativesDirectory（Overlay natives）。
	dyldEnv := legacyLWJGL2Arm64DYLDEnv([]string{"PATH=/usr/bin"}, arm64Java, plan.NativesDirectory)
	foundDYLD := false
	for _, kv := range dyldEnv {
		if strings.HasPrefix(kv, "DYLD_LIBRARY_PATH=") && strings.Contains(kv, overlay.NativesDir) {
			foundDYLD = true
		}
	}
	if !foundDYLD {
		t.Errorf("DYLD_LIBRARY_PATH 未包含 Overlay natives: %v", dyldEnv)
	}

	// 第二次准备走就绪标记，不再重复下载。
	overlayAgain, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", arm64Java, libraries)
	if err != nil || overlayAgain == nil || *fetchCalls != 5 {
		t.Fatalf("就绪后二次调用不应重复下载: calls=%d err=%v", *fetchCalls, err)
	}

	// 5. 切回 off，再次构建计划应与第一次 off 完全一致（内存无残留）。
	overrideGlobalModeSetting(t, "off")
	backToOffOverlay, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", arm64Java, libraries)
	if err != nil || backToOffOverlay != nil {
		t.Fatalf("切回 off 仍返回了叠加层")
	}
	offPlan2, planErr := buildLaunchPlanInternal(gameRoot, coreRoot, "1.7.10", merged, nil, nil, AccountIdentity{}, backToOffOverlay)
	if planErr != nil || !reflect.DeepEqual(offPlan, offPlan2) {
		t.Fatalf("off -> on -> off 后启动计划未完全恢复原始形态")
	}

	// 核心断言：整个过程中实例 core 与 .minecraft 目录逐文件哈希完全不变。
	if !reflect.DeepEqual(beforeCore, snapshotDirectoryHashes(t, coreRoot)) {
		t.Fatal("实例 core 目录在 Overlay 开关切换过程中被修改！")
	}
	if !reflect.DeepEqual(beforeGame, snapshotDirectoryHashes(t, gameRoot)) {
		t.Fatal("实例 .minecraft（含 natives）目录在 Overlay 开关切换过程中被修改！")
	}
}

func TestLWJGL2Arm64OverlayIgnoresLWJGL3AndSHA1Mismatch(t *testing.T) {
	// 与 ModesAndCoreImmutability 同理：注入 darwin，避免非 macOS 平台因
	// Enabled() 恒 false 而空转通过（LWJGL3 排除与 SHA1 校验分支不被执行）。
	restoreHostOS := lwjgl2arm64.SetHostGOOSForTest("darwin")
	t.Cleanup(restoreHostOS)
	dataRoot := overrideOverlayDataRoot(t)
	installFakeOverlayDownloader(t)
	overrideGlobalModeSetting(t, "auto")
	ctx := context.Background()

	javaPath := filepath.Join(t.TempDir(), "java")
	if err := os.WriteFile(javaPath, fakeMachOBytes(0x0100000C), 0o755); err != nil {
		t.Fatal(err)
	}
	lwjgl3Libs := []libraryJSON{{Name: "org.lwjgl:lwjgl:3.3.3"}, {Name: "org.lwjgl:lwjgl-platform:3.3.3"}}
	overlay, err := testSvc.prepareLWJGL2Arm64Overlay(ctx, "global", javaPath, lwjgl3Libs)
	if err != nil || overlay != nil {
		t.Fatalf("LWJGL3 版本不应注入 Overlay: overlay=%v err=%v", overlay, err)
	}
	if entries, _ := os.ReadDir(dataRoot); len(entries) != 0 {
		t.Fatalf("LWJGL3 未启用时不应写 Overlay 目录: %v", entries)
	}
}

func TestWriteAndVerifyDownloadRejectsBadSHA1AndCleansPart(t *testing.T) {
	target := filepath.Join(t.TempDir(), "nested", "artifact.jar")
	err := writeAndVerifyDownload(target, strings.NewReader("corrupted payload"), strings.Repeat("0", 40), 16)
	if err == nil {
		t.Fatal("SHA1 不匹配时必须报错")
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatal("SHA1 不匹配时不应生成目标文件")
	}
	if _, statErr := os.Stat(target + ".part"); !os.IsNotExist(statErr) {
		t.Fatal("SHA1 不匹配后必须清理 .part 临时文件")
	}
}
