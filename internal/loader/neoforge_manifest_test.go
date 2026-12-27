package loader

import (
	"archive/zip"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestJar(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	output, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(output)
	for name, content := range files {
		entry, createErr := writer.Create(name)
		if createErr != nil {
			t.Fatal(createErr)
		}
		if _, writeErr := entry.Write(content); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
}

func readTestZipFile(t *testing.T, path, name string) []byte {
	t.Helper()
	reader, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	for _, entry := range reader.File {
		if entry.Name != name {
			continue
		}
		stream, openErr := entry.Open()
		if openErr != nil {
			t.Fatal(openErr)
		}
		content, readErr := io.ReadAll(stream)
		_ = stream.Close()
		if readErr != nil {
			t.Fatal(readErr)
		}
		return content
	}
	t.Fatalf("jar 缺少条目 %s", name)
	return nil
}

func TestEnsureNeoForgePatchedManifestAddsMissingDistsWithoutTouchingEntries(t *testing.T) {
	jarPath := filepath.Join(t.TempDir(), "patched.jar")
	writeTestJar(t, jarPath, map[string][]byte{
		"META-INF/MANIFEST.MF":            []byte("Manifest-Version: 1.0\r\nMain-Class: net.minecraft.client.Main\r\n\r\nName: example.class\r\nSHA-384-Digest: abc\r\n"),
		"net/minecraft/client/Main.class": []byte("class-bytes"),
		"version.json":                    []byte(`{"id":"26.4.1"}`),
	})
	beforeClass := readTestZipFile(t, jarPath, "net/minecraft/client/Main.class")
	beforeVersion := readTestZipFile(t, jarPath, "version.json")

	changed, err := ensureZipMainManifestAttribute(jarPath, neoForgeDistsAttribute, "client")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("缺失 Minecraft-Dists 时应完成修复")
	}
	manifest := string(readTestZipFile(t, jarPath, "META-INF/MANIFEST.MF"))
	if !strings.Contains(manifest, "\r\nMinecraft-Dists: client\r\n\r\n") {
		t.Fatalf("补入的主属性格式不符: %q", manifest)
	}
	if !strings.Contains(manifest, "Main-Class: net.minecraft.client.Main") {
		t.Fatalf("原有主属性被破坏: %q", manifest)
	}
	if !bytes.Equal(beforeClass, readTestZipFile(t, jarPath, "net/minecraft/client/Main.class")) ||
		!bytes.Equal(beforeVersion, readTestZipFile(t, jarPath, "version.json")) {
		t.Fatal("修复清单不得改动 jar 里的类或版本资源")
	}

	changed, err = ensureZipMainManifestAttribute(jarPath, neoForgeDistsAttribute, "client")
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("已带 Minecraft-Dists 的 jar 应保持不变（幂等）")
	}
}

func TestEnsureNeoForgePatchedManifestRejectsJarWithoutManifest(t *testing.T) {
	jarPath := filepath.Join(t.TempDir(), "broken.jar")
	writeTestJar(t, jarPath, map[string][]byte{"a.txt": []byte("a")})
	if _, err := ensureZipMainManifestAttribute(jarPath, neoForgeDistsAttribute, "client"); err == nil {
		t.Fatal("没有 MANIFEST.MF 的损坏 jar 应明确失败")
	}
}

func TestEnsureNeoForgePatchedManifestIgnoresLegacyLayout(t *testing.T) {
	root := t.TempDir()
	// 旧布局只有 neoforge-<版本>-client.jar；不存在新布局的 patched 文件。
	legacyPath := filepath.Join(root, "libraries", "net", "neoforged", "neoforge", "21.8.57", "neoforge-21.8.57-client.jar")
	writeTestJar(t, legacyPath, map[string][]byte{"META-INF/MANIFEST.MF": []byte("Manifest-Version: 1.0\r\n\r\n")})
	changed, err := EnsureNeoForgePatchedManifest(root, "21.8.57")
	if err != nil || changed {
		t.Fatalf("旧布局缺少新文件应直接跳过，changed=%v err=%v", changed, err)
	}
	if _, statErr := os.Stat(legacyPath); statErr != nil {
		t.Fatalf("旧布局产物不应被移动或删除: %v", statErr)
	}
}
