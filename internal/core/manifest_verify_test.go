package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacySnapshotDigest 按旧实现对每个文件逐级解析后计算的快照摘要。
// 快速路径必须产出完全一致的摘要，否则升级后所有缓存会无谓失效。
func legacySnapshotDigest(t *testing.T, root string, files []ManifestFile) string {
	t.Helper()
	digest := sha256.New()
	for _, file := range files {
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(file.Path)))
		if err != nil {
			if os.IsNotExist(err) {
				fmt.Fprintf(digest, "%s\x00missing\x00", file.Path)
				continue
			}
			t.Fatalf("stat %s: %v", file.Path, err)
		}
		if !info.Mode().IsRegular() {
			fmt.Fprintf(digest, "%s\x00nonregular\x00", file.Path)
			continue
		}
		fmt.Fprintf(digest, "%s\x00regular\x00%d\x00%d\x00", file.Path, info.Size(), info.ModTime().UnixNano())
	}
	return hex.EncodeToString(digest.Sum(nil))
}

func TestVerifyManifestFastPathMatchesLegacyDigest(t *testing.T) {
	root := t.TempDir()
	first := writeCoreFixture(t, root, "versions/26.4/26.4.json", `{"id":"26.4"}`)
	second := writeCoreFixture(t, root, "libraries/com/example/demo/1.0/demo-1.0.jar", "jar-bytes")
	index := writeCoreFixture(t, root, "assets/indexes/34.json", `{"objects":{}}`)
	object := writeCoreFixture(t, root, "assets/objects/ab/abcdef", "asset")
	fileA, err := buildManifestFile(root, first, GroupVersionJSON)
	if err != nil {
		t.Fatal(err)
	}
	fileB, err := buildManifestFile(root, second, GroupLibrary)
	if err != nil {
		t.Fatal(err)
	}
	indexFile, err := buildManifestFile(root, index, "assetIndex")
	if err != nil {
		t.Fatal(err)
	}
	objectFile, err := buildManifestFile(root, object, "assetObject")
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: manifestSchemaVersion,
		Identity:      "vanilla:26.4",
		VersionID:     "26.4",
		VersionDir:    "versions/26.4",
		Files:         []ManifestFile{fileA, fileB},
		Assets:        &AssetManifest{IndexID: "34", Index: indexFile, Objects: []ManifestFile{objectFile}},
	}
	if err := manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	report, snapshot, err := VerifyManifestWithSnapshot(context.Background(), root, manifest, VerifyFull)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Complete() || report.Checked != 4 {
		t.Fatalf("核验结果 = %+v，期望 4 个文件全部通过", report)
	}
	if want := legacySnapshotDigest(t, root, manifest.RequiredFiles()); snapshot != want {
		t.Fatalf("快照摘要 = %s，期望 %s", snapshot, want)
	}
}

func TestVerifyManifestFastPathStillReportsMissing(t *testing.T) {
	root := t.TempDir()
	manifest := Manifest{
		SchemaVersion: manifestSchemaVersion,
		Identity:      "vanilla:26.4",
		VersionID:     "26.4",
		VersionDir:    "versions/26.4",
		Files: []ManifestFile{{
			Path:   "assets/objects/ab/missing",
			Size:   1,
			SHA256: strings.Repeat("a", 64),
			Group:  GroupLibrary,
		}},
	}
	report, snapshot, err := VerifyManifestWithSnapshot(context.Background(), root, manifest, VerifyFast)
	if err != nil {
		t.Fatal(err)
	}
	if report.Complete() || len(report.Missing) != 1 || report.Missing[0] != "assets/objects/ab/missing" {
		t.Fatalf("缺失文件核验结果 = %+v", report)
	}
	if snapshot != legacySnapshotDigest(t, root, manifest.RequiredFiles()) {
		t.Fatalf("缺失文件的摘要应与旧实现一致")
	}
}

func TestVerifyManifestFastPathRejectsSymlinkEscape(t *testing.T) {
	manifestFor := func(rel string) Manifest {
		return Manifest{
			SchemaVersion: manifestSchemaVersion,
			Identity:      "vanilla:26.4",
			VersionID:     "26.4",
			VersionDir:    "versions/26.4",
			Files: []ManifestFile{{
				Path:   rel,
				Size:   1,
				SHA256: strings.Repeat("a", 64),
				Group:  GroupLibrary,
			}},
		}
	}

	t.Run("文件符号链接指向根外", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		target := filepath.Join(outside, "secret.jar")
		if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(root, "libraries"), 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "libraries", "escape.jar")
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("当前环境无法创建符号链接：%v", err)
		}
		if _, _, err := VerifyManifestWithSnapshot(context.Background(), root, manifestFor("libraries/escape.jar"), VerifyFast); err == nil {
			t.Fatal("指向根外的文件符号链接应被拒绝")
		}
	})

	t.Run("父目录符号链接指向根外", func(t *testing.T) {
		root := t.TempDir()
		outside := t.TempDir()
		if err := os.WriteFile(filepath.Join(outside, "escape.jar"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "libraries")
		if err := os.Symlink(outside, link); err != nil {
			t.Skipf("当前环境无法创建符号链接：%v", err)
		}
		if _, _, err := VerifyManifestWithSnapshot(context.Background(), root, manifestFor("libraries/escape.jar"), VerifyFast); err == nil {
			t.Fatal("指向根外的目录符号链接应被拒绝")
		}
	})

	t.Run("根内符号链接仍允许", func(t *testing.T) {
		root := t.TempDir()
		real := writeCoreFixture(t, root, "libraries/real.jar", "x")
		link := filepath.Join(root, "libraries", "alias.jar")
		if err := os.Symlink(filepath.Join(root, filepath.FromSlash(real)), link); err != nil {
			t.Skipf("当前环境无法创建符号链接：%v", err)
		}
		report, _, err := VerifyManifestWithSnapshot(context.Background(), root, manifestFor("libraries/alias.jar"), VerifyFast)
		if err != nil {
			t.Fatalf("根内符号链接不应报路径错误：%v", err)
		}
		if !report.Complete() {
			t.Fatalf("根内符号链接应通过核验：%+v", report)
		}
		// 文件本身是符号链接时会走慢速回退路径；同时确认目标可正常 stat。
		if info, statErr := os.Stat(link); statErr != nil || info.ModTime().IsZero() {
			t.Fatal("符号链接目标应可 stat")
		}
	})
}
