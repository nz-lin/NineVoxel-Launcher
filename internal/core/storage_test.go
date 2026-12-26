package core

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"example.com/ninevoxel/launcher/internal/platform"
)

// writeMaterializeSource 构造一个带清单的源核心（版本 JSON + 库文件）。
func writeMaterializeSource(t *testing.T, root, versionID string) Manifest {
	t.Helper()
	versionRel := "versions/" + versionID
	jsonRel := versionRel + "/" + versionID + ".json"
	libRel := "libraries/com/example/lib/1.0/lib-1.0.jar"
	writeCoreFixture(t, root, jsonRel, `{"id":"`+versionID+`"}`)
	writeCoreFixture(t, root, libRel, "library-bytes-"+versionID)
	jsonFile, err := NewManifestFile(root, jsonRel, GroupVersionJSON)
	if err != nil {
		t.Fatal(err)
	}
	libFile, err := NewManifestFile(root, libRel, GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: 2,
		Identity:      "test-identity-" + versionID,
		VersionID:     versionID,
		VersionDir:    versionRel,
		LoaderKind:    "vanilla",
		MCVersion:     versionID,
		InstalledAtMs: 1,
		Files:         []ManifestFile{jsonFile, libFile},
	}
	if err := WriteManifest(root, manifest); err != nil {
		t.Fatal(err)
	}
	return manifest
}

// fakeDiskProbe 是可注入的磁盘空间探测实现。
type fakeDiskProbe struct {
	available int64
	err       error
}

func (f fakeDiskProbe) AvailableBytes(string) (int64, error) { return f.available, f.err }

func withDiskProbe(t *testing.T, probe platform.DiskSpaceProbe) {
	t.Helper()
	original := platform.Current.Disk
	platform.Current.Disk = probe
	t.Cleanup(func() { platform.Current.Disk = original })
}

// TestMaterializeVersionCopiesVerifiesAndWritesManifest 验证物化按清单复制、
// 逐文件校验后才写清单，源缓存保持不变。
func TestMaterializeVersionCopiesVerifiesAndWritesManifest(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	manifest := writeMaterializeSource(t, source, "1.21.1")

	report, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: target, VersionID: "1.21.1"})
	if err != nil {
		t.Fatalf("物化失败: %v", err)
	}
	if !report.Sufficient || report.NeedBytes < manifest.RequiredFiles()[0].Size {
		t.Fatalf("空间报告异常: %+v", report)
	}
	if _, statErr := os.Stat(filepath.Join(source, "versions", "1.21.1", "1.21.1.json")); statErr != nil {
		t.Fatalf("物化不得删除源缓存: %v", statErr)
	}
	targetManifest, found, readErr := ReadManifest(target, "1.21.1")
	if readErr != nil || !found {
		t.Fatalf("目标清单未写出: %v found=%v", readErr, found)
	}
	verify, verifyErr := VerifyManifest(target, targetManifest, VerifyFull)
	if verifyErr != nil || !verify.Complete() {
		t.Fatalf("目标 core 校验未通过: %v %+v", verifyErr, verify)
	}
	body, readErr := os.ReadFile(filepath.Join(target, "libraries", "com", "example", "lib", "1.0", "lib-1.0.jar"))
	if readErr != nil || string(body) != "library-bytes-1.21.1" {
		t.Fatalf("目标库内容异常: %q %v", body, readErr)
	}
	// 完成后源缓存损坏，不应影响已物化且已校验的实例 core。
	if err := os.RemoveAll(filepath.Join(source, "libraries")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(target, "libraries", "com", "example", "lib", "1.0", "lib-1.0.jar")); err != nil {
		t.Fatalf("源缓存损坏不应影响实例 core: %v", err)
	}
}

// TestMaterializeVersionMissingManifestAndMissingFileNeverMarksComplete 验证
// 缺少清单或复制失败时不会在目标写出「已完成」清单。
func TestMaterializeVersionMissingManifestAndMissingFileNeverMarksComplete(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	writeCoreFixture(t, source, "versions/1.21.1/1.21.1.json", `{"id":"1.21.1"}`)
	if _, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: target, VersionID: "1.21.1"}); err == nil {
		t.Fatal("没有源清单时不得物化")
	}
	if _, found, _ := ReadManifest(target, "1.21.1"); found {
		t.Fatal("失败物化不得写出目标清单")
	}

	// 构造清单后删除源中的必需文件：严格模式必须失败且不写目标清单。
	source2 := t.TempDir()
	target2 := t.TempDir()
	writeMaterializeSource(t, source2, "1.21.1")
	if err := os.Remove(filepath.Join(source2, "libraries", "com", "example", "lib", "1.0", "lib-1.0.jar")); err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeVersion(MaterializeOptions{SourceRoot: source2, TargetRoot: target2, VersionID: "1.21.1"}); err == nil {
		t.Fatal("缺少必需文件时严格物化应失败")
	}
	if _, found, _ := ReadManifest(target2, "1.21.1"); found {
		t.Fatal("复制失败不得写出目标清单，避免半份 core 被当作完整")
	}
}

// TestMaterializeVersionSpacePrecheckBlocksBeforeWriting 验证空间不足时在
// 创建任何目标文件前拒绝，并返回结构化缺口信息。
func TestMaterializeVersionSpacePrecheckBlocksBeforeWriting(t *testing.T) {
	source := t.TempDir()
	writeMaterializeSource(t, source, "1.21.1")
	targetParent := t.TempDir()
	target := filepath.Join(targetParent, "instances", "inst-core")
	withDiskProbe(t, fakeDiskProbe{available: 1 << 20}) // 1 MiB，远小于 64 MiB 余量

	report, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: target, VersionID: "1.21.1"})
	var shortage *ShortageError
	if !errors.As(err, &shortage) {
		t.Fatalf("空间不足应返回 *ShortageError，实际 %v", err)
	}
	if report.Sufficient || report.ShortfallBytes <= 0 || report.NeedBytes <= report.AvailableBytes {
		t.Fatalf("空间报告不够具体: %+v", report)
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("空间不足时不得创建目标 core 目录: %v", statErr)
	}

	// 空间充足时同一操作成功。
	withDiskProbe(t, fakeDiskProbe{available: 512 << 20})
	if _, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: target, VersionID: "1.21.1"}); err != nil {
		t.Fatalf("空间充足时物化应成功: %v", err)
	}
}

// TestMaterializeVersionResumesAndOverwritesIncompleteTarget 验证目标 core 已有
// 半份/损坏文件且没有清单时，重新物化可以继续并覆盖为正确内容。
func TestMaterializeVersionResumesAndOverwritesIncompleteTarget(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	writeMaterializeSource(t, source, "1.21.1")
	// 模拟上一次在复制中途退出：只复制了部分文件且内容被截断，没有清单。
	writeCoreFixture(t, target, "libraries/com/example/lib/1.0/lib-1.0.jar", "partial")
	if _, found, _ := ReadManifest(target, "1.21.1"); found {
		t.Fatal("半份目标不应有清单")
	}
	if _, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: target, VersionID: "1.21.1"}); err != nil {
		t.Fatalf("续传物化失败: %v", err)
	}
	body, err := os.ReadFile(filepath.Join(target, "libraries", "com", "example", "lib", "1.0", "lib-1.0.jar"))
	if err != nil || string(body) != "library-bytes-1.21.1" {
		t.Fatalf("续传应覆盖损坏文件: %q %v", body, err)
	}
	manifest, found, _ := ReadManifest(target, "1.21.1")
	if !found {
		t.Fatal("续传成功后应写出清单")
	}
	if report, err := VerifyManifest(target, manifest, VerifyFull); err != nil || !report.Complete() {
		t.Fatalf("续传后校验失败: %v %+v", err, report)
	}
}

// TestMaterializeVersionConcurrentInstancesAreIndependent 验证两个实例同时
// 从同一缓存迁移到各自 core 不会互相覆盖。
func TestMaterializeVersionConcurrentInstancesAreIndependent(t *testing.T) {
	source := t.TempDir()
	writeMaterializeSource(t, source, "1.21.1")
	targetA := t.TempDir()
	targetB := t.TempDir()
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for _, target := range []string{targetA, targetB} {
		wg.Add(1)
		go func(destination string) {
			defer wg.Done()
			_, err := MaterializeVersion(MaterializeOptions{SourceRoot: source, TargetRoot: destination, VersionID: "1.21.1"})
			errs <- err
		}(target)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("并发迁移失败: %v", err)
		}
	}
	for _, target := range []string{targetA, targetB} {
		manifest, found, readErr := ReadManifest(target, "1.21.1")
		if readErr != nil || !found {
			t.Fatalf("并发迁移目标 %s 缺少清单: %v", target, readErr)
		}
		if report, err := VerifyManifest(target, manifest, VerifyFull); err != nil || !report.Complete() {
			t.Fatalf("并发迁移目标 %s 校验失败: %v %+v", target, err, report)
		}
	}
}

// TestCopyFileRejectsSymlinkAndEscape 验证统一复制入口拒绝越界路径与符号链接。
func TestCopyFileRejectsSymlinkAndEscape(t *testing.T) {
	source := t.TempDir()
	target := t.TempDir()
	if err := CopyFile(source, target, "../outside.jar"); err == nil {
		t.Fatal("越界路径应被拒绝")
	}
	if err := os.MkdirAll(filepath.Join(source, "libraries"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(source, "libraries", "link.jar")
	if err := os.Symlink(outside, link); err == nil {
		if err := CopyFile(source, target, "libraries/link.jar"); err == nil {
			t.Fatal("符号链接源文件应被拒绝")
		}
	}
}
