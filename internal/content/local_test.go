package content

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testInstanceID = "inst-00112233445566778899aabbccddeeff"

type instanceFixture struct {
	root        string
	instanceDir string
	gameDir     string
	service     *Service
}

func newInstanceFixture(t *testing.T, mcVersion, loader string) instanceFixture {
	t.Helper()
	root := t.TempDir()
	instanceDir := filepath.Join(root, "instances", testInstanceID)
	gameDir := filepath.Join(instanceDir, ".minecraft")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatalf("mkdir game dir: %v", err)
	}
	manifest := map[string]any{
		"schemaVersion": 1,
		"id":            testInstanceID,
		"name":          "测试实例",
		"mcVersion":     mcVersion,
		"loader":        loader,
		"loaderVersion": "",
		"icon":          "🟩",
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	if err := os.WriteFile(filepath.Join(instanceDir, "instance.json"), raw, 0o644); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return instanceFixture{
		root:        root,
		instanceDir: instanceDir,
		gameDir:     gameDir,
		service:     newService(root, "", &http.Client{}),
	}
}

func zipBytes(t *testing.T, entries map[string][]byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, body := range entries {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := entry.Write(body); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buffer.Bytes()
}

func writeFile(t *testing.T, path string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func fabricModJar(t *testing.T, id, name, version, authors, description string) []byte {
	t.Helper()
	meta, err := json.Marshal(map[string]any{
		"schemaVersion": 1,
		"id":            id,
		"name":          name,
		"version":       version,
		"description":   description,
		"authors":       []string{authors},
	})
	if err != nil {
		t.Fatalf("marshal fabric metadata: %v", err)
	}
	return zipBytes(t, map[string][]byte{"fabric.mod.json": meta})
}

func TestScanAndToggleLocalMods(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	modsDir := filepath.Join(fx.gameDir, "mods")
	writeFile(t, filepath.Join(modsDir, "sodium.jar"), fabricModJar(t, "sodium", "Sodium", "0.6.0", "jellysquid3", "现代渲染优化模组"))
	forgeToml := `modLoader="javafml"
loaderVersion="[47,)"
[[mods]]
modId="jei"
version="15.2.0"
displayName="Just Enough Items"
authors="mezz"
description='''
物品与配方查阅工具
'''
`
	writeFile(t, filepath.Join(modsDir, "jei.jar.disabled"), zipBytes(t, map[string][]byte{"META-INF/mods.toml": []byte(forgeToml)}))
	writeFile(t, filepath.Join(modsDir, "notes.txt"), []byte("ignored"))

	result, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatalf("GetInstanceContent: %v", err)
	}
	if len(result.Mods) != 2 {
		t.Fatalf("expected 2 mods, got %#v", result.Mods)
	}
	// 排序按展示名：Just Enough Items 在 Sodium 之前。
	if result.Mods[0].FileName != "jei.jar" || result.Mods[0].Enabled || result.Mods[0].Name != "Just Enough Items" || result.Mods[0].Version != "15.2.0" || result.Mods[0].Author != "mezz" {
		t.Fatalf("unexpected disabled JEI metadata: %#v", result.Mods[0])
	}
	if !strings.Contains(result.Mods[0].Description, "物品与配方查阅工具") {
		t.Fatalf("expected cleaned TOML multiline description, got %q", result.Mods[0].Description)
	}
	if result.Mods[1].FileName != "sodium.jar" || !result.Mods[1].Enabled || result.Mods[1].Name != "Sodium" || result.Mods[1].Version != "0.6.0" || result.Mods[1].Author != "jellysquid3" || result.Mods[1].Source != SourceLocal {
		t.Fatalf("unexpected enabled Sodium metadata: %#v", result.Mods[1])
	}

	updated, err := fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "sodium.jar", Enabled: false})
	if err != nil {
		t.Fatalf("disable sodium: %v", err)
	}
	if updated.Mods[1].Enabled {
		t.Fatalf("sodium should be disabled after toggle: %#v", updated.Mods[1])
	}
	if _, statErr := os.Stat(filepath.Join(modsDir, "sodium.jar.disabled")); statErr != nil {
		t.Fatalf("expected sodium.jar.disabled on disk: %v", statErr)
	}

	updated, err = fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "jei.jar", Enabled: true})
	if err != nil {
		t.Fatalf("enable jei: %v", err)
	}
	if !updated.Mods[0].Enabled {
		t.Fatalf("JEI should be enabled after toggle: %#v", updated.Mods[0])
	}
	if _, statErr := os.Stat(filepath.Join(modsDir, "jei.jar")); statErr != nil {
		t.Fatalf("expected jei.jar on disk: %v", statErr)
	}

	removed, err := fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "sodium.jar"})
	if err != nil {
		t.Fatalf("remove sodium: %v", err)
	}
	if len(removed.Mods) != 1 || removed.Mods[0].FileName != "jei.jar" || removed.TrashCount != 1 {
		t.Fatalf("unexpected content after remove: %#v", removed)
	}
	trashEntries, readErr := os.ReadDir(filepath.Join(fx.gameDir, contentTrashDirName, "mods"))
	if readErr != nil || len(trashEntries) != 1 || !strings.HasSuffix(trashEntries[0].Name(), "-sodium.jar.disabled") {
		t.Fatalf("expected disabled sodium archived in trash, got entries=%v err=%v", trashEntries, readErr)
	}
	if _, err := fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "../escape.jar", Enabled: true}); err == nil {
		t.Fatal("expected traversal filename to be rejected")
	}
}

func TestResourcePackOptionsToggleOrderAndRemove(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	packsDir := filepath.Join(fx.gameDir, "resourcepacks")
	writeFile(t, filepath.Join(packsDir, "Alpha.zip"), zipBytes(t, map[string][]byte{
		"pack.mcmeta": []byte(`{"pack":{"pack_format":34,"description":{"text":"Alpha ","extra":[{"text":"Pack"}]}}}`),
	}))
	writeFile(t, filepath.Join(packsDir, "Bravo.zip"), zipBytes(t, map[string][]byte{
		"pack.mcmeta": []byte(`{"pack":{"pack_format":34,"description":"Bravo texture"}}`),
	}))
	writeFile(t, filepath.Join(packsDir, "Charlie.zip"), zipBytes(t, map[string][]byte{
		"pack.mcmeta": []byte(`{"pack":{"pack_format":34,"description":"Charlie"}}`),
	}))
	optionsPath := filepath.Join(fx.gameDir, "options.txt")
	originalOptions := "version:4189\nfov:0.0\nresourcePacks:[\"vanilla\",\"fabric\",\"file/Alpha.zip\"]\nincompatibleResourcePacks:[]\n"
	writeFile(t, optionsPath, []byte(originalOptions))

	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatalf("GetInstanceContent: %v", err)
	}
	if len(content.ResourcePacks) != 3 {
		t.Fatalf("expected 3 resource packs, got %#v", content.ResourcePacks)
	}
	if content.ResourcePacks[0].FileName != "Alpha.zip" || !content.ResourcePacks[0].Enabled || content.ResourcePacks[0].Priority != 1 {
		t.Fatalf("unexpected first pack: %#v", content.ResourcePacks[0])
	}
	if content.ResourcePacks[0].Name != "Alpha" || content.ResourcePacks[0].Description != "Alpha Pack" {
		t.Fatalf("expected text component flattened, got name=%q desc=%q", content.ResourcePacks[0].Name, content.ResourcePacks[0].Description)
	}
	if content.ResourcePacks[1].Enabled || content.ResourcePacks[2].Enabled {
		t.Fatalf("only Alpha should be enabled initially: %#v", content.ResourcePacks)
	}

	content, err = fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Bravo.zip", Enabled: true})
	if err != nil {
		t.Fatalf("enable Bravo: %v", err)
	}
	if content.ResourcePacks[0].FileName != "Bravo.zip" || content.ResourcePacks[1].FileName != "Alpha.zip" {
		t.Fatalf("newly enabled pack should have highest priority first: %#v", content.ResourcePacks)
	}

	content, err = fx.service.MoveContent(MoveContentRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Bravo.zip", Direction: "down"})
	if err != nil {
		t.Fatalf("move Bravo down: %v", err)
	}
	if content.ResourcePacks[0].FileName != "Alpha.zip" || content.ResourcePacks[1].FileName != "Bravo.zip" {
		t.Fatalf("move down should swap with previous enabled pack: %#v", content.ResourcePacks)
	}
	if _, err := fx.service.MoveContent(MoveContentRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Bravo.zip", Direction: "down"}); err == nil {
		t.Fatal("expected moving lowest-priority pack down to fail")
	}
	if _, err := fx.service.MoveContent(MoveContentRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Charlie.zip", Direction: "up"}); err == nil {
		t.Fatal("expected disabled pack reorder to fail")
	}

	content, err = fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Alpha.zip", Enabled: false})
	if err != nil {
		t.Fatalf("disable Alpha: %v", err)
	}
	if !content.ResourcePacks[0].Enabled || content.ResourcePacks[0].FileName != "Bravo.zip" {
		t.Fatalf("Bravo should remain the only enabled pack: %#v", content.ResourcePacks)
	}
	rawOptions, _ := os.ReadFile(optionsPath)
	if !strings.Contains(string(rawOptions), "version:4189\nfov:0.0\n") || !strings.Contains(string(rawOptions), "incompatibleResourcePacks:[]\n") {
		t.Fatalf("unrelated options must be preserved, got %q", string(rawOptions))
	}
	if strings.Contains(string(rawOptions), "file/Alpha.zip") {
		t.Fatalf("disabled pack must be removed from options.txt: %q", string(rawOptions))
	}

	content, err = fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "Bravo.zip"})
	if err != nil {
		t.Fatalf("remove active Bravo: %v", err)
	}
	if len(content.ResourcePacks) != 2 || content.TrashCount != 1 {
		t.Fatalf("unexpected pack list after removal: %#v", content)
	}
	entries, _ := readOptionsResourcePackEntries(fx.gameDir)
	for _, entry := range entries {
		if strings.Contains(entry, "Bravo.zip") {
			t.Fatalf("removed active pack still referenced in options: %v", entries)
		}
	}
}

func TestShaderEnableUsesIrisProperties(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	shaderDir := filepath.Join(fx.gameDir, "shaderpacks")
	writeFile(t, filepath.Join(shaderDir, "Lovely Pack.zip"), zipBytes(t, map[string][]byte{
		"shaders/shaders.properties": []byte("profile.HIGH=High\n"),
	}))
	writeFile(t, filepath.Join(shaderDir, "Broken.zip"), zipBytes(t, map[string][]byte{"readme.txt": []byte("not a shader")}))
	irisPath := filepath.Join(fx.gameDir, "config", "iris.properties")
	writeFile(t, irisPath, []byte("#Iris config\nenableShaders=false\nshaderPack=\nmaxShadowRenderDistance=32\n"))

	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatalf("GetInstanceContent: %v", err)
	}
	if len(content.Shaders) != 2 {
		t.Fatalf("expected 2 shader entries, got %#v", content.Shaders)
	}
	var lovely, broken ContentItem
	for _, shader := range content.Shaders {
		switch shader.FileName {
		case "Lovely Pack.zip":
			lovely = shader
		case "Broken.zip":
			broken = shader
		}
	}
	if !lovely.Valid || lovely.Enabled || broken.Valid || !strings.Contains(broken.Description, "shaders/") {
		t.Fatalf("unexpected shader metadata: lovely=%#v broken=%#v", lovely, broken)
	}
	if _, err := fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindShader, FileName: "Broken.zip", Enabled: true}); err == nil {
		t.Fatal("expected invalid shader pack to be rejected")
	}

	content, err = fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindShader, FileName: "Lovely Pack.zip", Enabled: true})
	if err != nil {
		t.Fatalf("enable shader: %v", err)
	}
	if !content.Shaders[0].Enabled || content.Shaders[0].FileName != "Lovely Pack.zip" {
		t.Fatalf("expected enabled shader first: %#v", content.Shaders)
	}
	raw, _ := os.ReadFile(irisPath)
	text := string(raw)
	if !strings.Contains(text, "enableShaders=true") || !strings.Contains(text, "shaderPack=Lovely Pack.zip") || !strings.Contains(text, "#Iris config") || !strings.Contains(text, "maxShadowRenderDistance=32") {
		t.Fatalf("unexpected iris.properties after enable:\n%s", text)
	}

	content, err = fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindShader, FileName: "Lovely Pack.zip"})
	if err != nil {
		t.Fatalf("remove active shader: %v", err)
	}
	if len(content.Shaders) != 1 || content.Shaders[0].FileName != "Broken.zip" || content.TrashCount != 1 {
		t.Fatalf("unexpected shaders after removal: %#v", content)
	}
	raw, _ = os.ReadFile(irisPath)
	if !strings.Contains(string(raw), "enableShaders=false") || !strings.Contains(string(raw), "shaderPack=\n") {
		t.Fatalf("expected iris shader cleared after removal:\n%s", string(raw))
	}
}

func TestContentRejectsInvalidInstanceAndManifest(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	if _, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: "../etc"}); err == nil {
		t.Fatal("expected invalid instance id to fail")
	}
	if _, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: "inst-ffffffffffffffffffffffffffffffff"}); err == nil {
		t.Fatal("expected missing instance to fail")
	}
	if err := os.WriteFile(filepath.Join(fx.instanceDir, "instance.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatalf("write broken manifest: %v", err)
	}
	if _, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID}); err == nil {
		t.Fatal("expected corrupt manifest to fail")
	}
}
