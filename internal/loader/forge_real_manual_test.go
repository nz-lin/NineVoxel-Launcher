package loader

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"example.com/ninevoxel/launcher/internal/source"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
)

// TestManualRealForgeProcessors 是可选的真实环境验证：使用真实 Forge 47.4.32
// 安装器、缓存中的 processor JAR 与 Java 17 在隔离副本上执行完整 processor 链。
//
// 默认跳过；只有显式设置 NV_REAL_FORGE_ROOT（隔离数据根）与
// NV_REAL_FORGE_JAVA（Java 17 java.exe 绝对路径）时才执行。它不访问网络：
// 处理器依赖从隔离根的 cache/processors 读取并现场计算 SHA-1。
func TestManualRealForgeProcessors(t *testing.T) {
	root := strings.TrimSpace(os.Getenv("NV_REAL_FORGE_ROOT"))
	javaPath := strings.TrimSpace(os.Getenv("NV_REAL_FORGE_JAVA"))
	if root == "" || javaPath == "" {
		t.Skip("NV_REAL_FORGE_ROOT / NV_REAL_FORGE_JAVA 未设置")
	}
	original := resolveProcessorJarDep
	t.Cleanup(func() { resolveProcessorJarDep = original })
	resolveProcessorJarDep = func(_ context.Context, root string, _ Kind, _, coordinate string, _ []string, _ *source.Selector) (ProcessorJar, *Error) {
		relative, err := mavenArtifactPath(coordinate)
		if err != nil {
			return ProcessorJar{}, installerError("bad coordinate", false)
		}
		rel := "cache/processors/" + relative
		abs, resolveErr := artifact.ResolveInsideRoot(root, rel)
		if resolveErr != nil {
			return ProcessorJar{}, installerError("missing cached processor jar: "+coordinate, false)
		}
		body, readErr := os.ReadFile(abs)
		if readErr != nil {
			return ProcessorJar{}, installerError("read processor jar failed: "+coordinate, true)
		}
		sum := sha1.Sum(body)
		return ProcessorJar{
			Coordinate:    coordinate,
			MavenBase:     "https://maven.minecraftforge.net/",
			URL:           "https://maven.minecraftforge.net/" + relative,
			SHA1:          hex.EncodeToString(sum[:]),
			Size:          int64(len(body)),
			TargetRelPath: rel,
		}, nil
	}

	installer := filepath.Join(root, "artifacts", "objects", "f0", "f0cc7ca229a7df939e17357ebf8078401879bd29")
	minecraftJar := filepath.Join(root, "versions", "1.20.1", "1.20.1.jar")
	plan, planErr := PlanForgeInstall(context.Background(), KindForge, root, installer, minecraftJar, testSelector)
	if planErr != nil {
		t.Fatalf("plan failed: %v", planErr)
	}
	defer CleanupTempDir(plan)
	t.Logf("plan: processors=%d jars=%d libraries=%d", len(plan.Processors), len(plan.ProcessorJars), len(plan.Libraries))
	jarPaths, pathsErr := ProcessorJarPaths(root, plan)
	if pathsErr != nil {
		t.Fatalf("jar paths: %v", pathsErr)
	}
	for coordinate, path := range jarPaths {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("missing cached processor jar %s: %v", coordinate, err)
		}
	}
	if writeErr := WriteVersionJSON(root, plan); writeErr != nil {
		t.Fatalf("write version json: %v", writeErr)
	}
	started := time.Now()
	runErr := RunForgeProcessors(context.Background(), javaPath, plan, jarPaths, func(index, total int, description string) {
		t.Logf("processor %d/%d: %s", index+1, total, description)
	})
	elapsed := time.Since(started)
	if runErr != nil {
		if appErr, ok := runErr.(*Error); ok && appErr.Processor != nil {
			t.Fatalf("processor chain failed after %s: %v\nstdout tail:\n%s\nstderr tail:\n%s", elapsed, runErr, appErr.Processor.StdoutTail, appErr.Processor.StderrTail)
		}
		t.Fatalf("processor chain failed after %s: %v", elapsed, runErr)
	}
	t.Logf("all processors completed in %s", elapsed)

	patched := filepath.Join(root, "libraries", "net", "minecraftforge", "forge", "1.20.1-47.4.32", "forge-1.20.1-47.4.32-client.jar")
	info, err := os.Stat(patched)
	if err != nil || info.Size() == 0 {
		t.Fatalf("patched client jar missing: %v", err)
	}
	body, err := os.ReadFile(patched)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha1.Sum(body)
	if got := hex.EncodeToString(sum[:]); got != "6b7afd53defb7b518a53a39f4ac8bffe6545fa0b" {
		t.Fatalf("patched client sha1 = %s, expected official PATCHED_SHA", got)
	}
	for _, step := range plan.Processors {
		for _, output := range step.Outputs {
			if _, err := os.Stat(output.AbsolutePath); err != nil {
				t.Fatalf("expected output missing: %s (%v)", output.AbsolutePath, err)
			}
		}
	}
	versionJSON := filepath.Join(root, "loaders", plan.VersionID, plan.VersionID+".json")
	if _, err := os.Stat(versionJSON); err != nil {
		t.Fatalf("version json missing: %v", err)
	}
}
