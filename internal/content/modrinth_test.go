package content

import (
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func sha512Hex(data []byte) string {
	sum := sha512.Sum512(data)
	return hex.EncodeToString(sum[:])
}

func servedFile(serverURL, fileName string, body []byte) modrinthFile {
	return modrinthFile{
		Filename: fileName,
		Primary:  true,
		Size:     int64(len(body)),
		URL:      serverURL + "/files/" + url.PathEscape(fileName),
		Hashes:   map[string]string{"sha512": sha512Hex(body)},
	}
}

func writeJSONBody(t *testing.T, w http.ResponseWriter, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("encode fake response: %v", err)
	}
}

func TestSearchAndInstallModrinthWithRequiredDependencies(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	rootJar := fabricModJar(t, "rootmod", "Root Mod", "1.2.0", "RootAuthor", "根模组")
	depJar := fabricModJar(t, "depmod", "Dependency Mod", "2.0.0", "DepAuthor", "必需依赖")
	pinJar := fabricModJar(t, "pinmod", "Pinned Mod", "3.0.0", "PinAuthor", "按版本锁定的依赖")

	var mu sync.Mutex
	fileRequests := map[string]int{}
	unexpectedRequests := []string{}
	recordRequest := func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		fileRequests[r.URL.Path]++
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordRequest(r)
		switch r.URL.Path {
		case "/search":
			query := r.URL.Query()
			if query.Get("query") != "" || query.Get("index") != "downloads" {
				unexpectedRequests = append(unexpectedRequests, "search-query:"+r.URL.RawQuery)
			}
			facets := query.Get("facets")
			for _, expected := range []string{"project_type:mod", "versions:1.21.1", "categories:fabric", "categories:optimization"} {
				if !strings.Contains(facets, expected) {
					unexpectedRequests = append(unexpectedRequests, "missing-facet:"+expected)
				}
			}
			writeJSONBody(t, w, modrinthSearchResponse{
				TotalHits: 1, Offset: 0, Limit: 5,
				Hits: []modrinthSearchHit{{
					ProjectID: "ROOT", Slug: "root-mod", Title: "Root Mod", Description: "根模组",
					Author: "RootAuthor", ProjectType: "mod", Downloads: 12345, Follows: 67,
					Categories: []string{"fabric", "optimization"}, Versions: []string{"1.21.1"},
				}},
			})
		case "/project/ROOT", "/project/DEP", "/project/PIN":
			writeJSONBody(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/project/"), "project_type": "mod"})
		case "/project/ROOT/version":
			query := r.URL.Query()
			if query.Get("loaders") != `["fabric"]` || query.Get("game_versions") != `["1.21.1"]` {
				unexpectedRequests = append(unexpectedRequests, "root-version-query:"+r.URL.RawQuery)
			}
			writeJSONBody(t, w, []modrinthVersion{
				{
					ID: "V_ROOT_OLD", ProjectID: "ROOT", Name: "Root Mod 1.0.0", VersionNumber: "1.0.0",
					Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
					DatePublished: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
					Files:         []modrinthFile{servedFile(server.URL, "root-1.0.jar", []byte("old"))},
				},
				{
					ID: "V_ROOT", ProjectID: "ROOT", Name: "Root Mod 1.2.0", VersionNumber: "1.2.0",
					Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
					DatePublished: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
					Files:         []modrinthFile{servedFile(server.URL, "root-1.2.jar", rootJar)},
					Dependencies: []modrinthDependency{
						{ProjectID: "DEP", DependencyType: "required"},
						{VersionID: "PINVER", DependencyType: "required"},
						{ProjectID: "OPT", DependencyType: "optional"},
						{ProjectID: "EMB", DependencyType: "embedded"},
					},
				},
			})
		case "/project/DEP/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_DEP", ProjectID: "DEP", Name: "Dependency Mod 2.0.0", VersionNumber: "2.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "dep-2.0.jar", depJar)},
			}})
		case "/version/PINVER":
			writeJSONBody(t, w, modrinthVersion{
				ID: "PINVER", ProjectID: "PIN", Name: "Pinned Mod 3.0.0", VersionNumber: "3.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 4, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "pin-3.0.jar", pinJar)},
			})
		case "/files/dep-2.0.jar":
			_, _ = w.Write(depJar)
		case "/files/pin-3.0.jar":
			_, _ = w.Write(pinJar)
		case "/files/root-1.2.jar":
			_, _ = w.Write(rootJar)
		case "/files/root-1.0.jar":
			_, _ = w.Write([]byte("old"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	search, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Category: "optimization", Limit: 5})
	if err != nil {
		t.Fatalf("SearchProjects: %v", err)
	}
	if len(search.Hits) != 1 || search.Hits[0].Installed || !search.Hits[0].Compatible || search.Hits[0].Title != "Root Mod" {
		t.Fatalf("unexpected search result: %#v", search)
	}
	if len(search.Hits[0].Loaders) != 1 || search.Hits[0].Loaders[0] != "fabric" {
		t.Fatalf("expected loader extraction, got %#v", search.Hits[0].Loaders)
	}

	result, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROOT"})
	if err != nil {
		t.Fatalf("InstallProject: %v", err)
	}
	if len(result.Files) != 3 {
		t.Fatalf("expected 3 installed files (2 dependencies + root), got %#v", result.Files)
	}
	if result.Files[0].ProjectID != "DEP" || !result.Files[0].Required || result.Files[0].FileName != "dep-2.0.jar" {
		t.Fatalf("first installed file should be required dependency DEP: %#v", result.Files[0])
	}
	if result.Files[1].ProjectID != "PIN" || !result.Files[1].Required || result.Files[1].VersionID != "PINVER" {
		t.Fatalf("second installed file should be pinned dependency PIN: %#v", result.Files[1])
	}
	if result.Files[2].ProjectID != "ROOT" || result.Files[2].Required || result.Files[2].VersionID != "V_ROOT" || result.Files[2].FileName != "root-1.2.jar" {
		t.Fatalf("last installed file should be newest root version: %#v", result.Files[2])
	}
	modsDir := filepath.Join(fx.gameDir, "mods")
	for name, expected := range map[string][]byte{"dep-2.0.jar": depJar, "pin-3.0.jar": pinJar, "root-1.2.jar": rootJar} {
		got, readErr := os.ReadFile(filepath.Join(modsDir, name))
		if readErr != nil || string(got) != string(expected) {
			t.Fatalf("installed file %s mismatch: err=%v len=%d", name, readErr, len(got))
		}
	}
	entries, _ := os.ReadDir(modsDir)
	if len(entries) != 3 {
		t.Fatalf("expected only 3 mod files and no temp leftovers, got %d entries", len(entries))
	}
	mu.Lock()
	for _, forbidden := range []string{"/project/OPT/version", "/project/EMB/version", "/files/root-1.0.jar"} {
		if fileRequests[forbidden] != 0 {
			t.Errorf("optional/embedded/old version should not be requested: %s", forbidden)
		}
	}
	if len(unexpectedRequests) > 0 {
		t.Fatalf("unexpected request details: %v", unexpectedRequests)
	}
	mu.Unlock()

	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatalf("GetInstanceContent after install: %v", err)
	}
	if len(content.Mods) != 3 {
		t.Fatalf("expected 3 scanned mods, got %#v", content.Mods)
	}
	for _, mod := range content.Mods {
		if mod.Source != SourceModrinth || mod.ProjectID == "" || mod.VersionID == "" || !mod.Enabled {
			t.Fatalf("expected indexed Modrinth mod metadata, got %#v", mod)
		}
	}
	paths, _ := fx.service.resolveInstance(testInstanceID)
	index, err := readContentIndex(paths.IndexFile)
	if err != nil || len(index.Files) != 3 {
		t.Fatalf("expected 3 index records, got %#v err=%v", index, err)
	}
	if index.Files[indexKey(KindMod, "root-1.2.jar")].SHA512 != sha512Hex(rootJar) {
		t.Fatalf("index should store verified SHA-512")
	}

	searchAfter, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Category: "optimization", Limit: 5})
	if err != nil {
		t.Fatalf("SearchProjects after install: %v", err)
	}
	if !searchAfter.Hits[0].Installed {
		t.Fatal("expected installed project to be marked installed in search result")
	}

	// 重复安装同一版本应直接返回，不重新下载任何文件。
	mu.Lock()
	beforeRootDownloads := fileRequests["/files/root-1.2.jar"]
	mu.Unlock()
	again, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROOT"})
	if err != nil {
		t.Fatalf("idempotent InstallProject: %v", err)
	}
	if len(again.Files) != 0 || !strings.Contains(again.Message, "已安装") {
		t.Fatalf("expected idempotent install result, got %#v", again)
	}
	mu.Lock()
	if fileRequests["/files/root-1.2.jar"] != beforeRootDownloads {
		t.Fatal("idempotent install must not download root file again")
	}
	mu.Unlock()

	// 原版实例：搜索可展示但明确提示不可安装，安装入口直接拒绝。
	vanilla := newInstanceFixture(t, "1.21.1", "vanilla")
	vanilla.service.apiBase = server.URL
	setTestHTTPClient(vanilla.service, server.Client())
	vanillaSearch, err := vanilla.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod})
	if err != nil {
		t.Fatalf("vanilla SearchProjects: %v", err)
	}
	if vanillaSearch.Hits[0].Compatible || !strings.Contains(vanillaSearch.Hits[0].CompatibilityNote, "原版") {
		t.Fatalf("expected vanilla incompatibility note, got %#v", vanillaSearch.Hits[0])
	}
	if _, err := vanilla.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROOT"}); err == nil || !strings.Contains(err.Error(), "原版") {
		t.Fatalf("expected vanilla install rejection, got %v", err)
	}
}

func TestInstallFailureCleansAllStagedFiles(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "neoforge")
	depJar := fabricModJar(t, "depgood", "Dep Good", "1.0.0", "Author", "good")
	badJar := fabricModJar(t, "badroot", "Bad Root", "1.0.0", "Author", "bad")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/ROLLBACK", "/project/DEPGOOD":
			writeJSONBody(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/project/"), "project_type": "mod"})
		case "/project/ROLLBACK/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_BAD", ProjectID: "ROLLBACK", Name: "Rollback", VersionNumber: "1.0.0",
				Loaders: []string{"neoforge"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "bad-root.jar", badJar)},
				Dependencies:  []modrinthDependency{{ProjectID: "DEPGOOD", DependencyType: "required"}},
			}})
		case "/project/DEPGOOD/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_DEPGOOD", ProjectID: "DEPGOOD", Name: "Dep Good", VersionNumber: "1.0.0",
				Loaders: []string{"neoforge"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 5, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "dep-good.jar", depJar)},
			}})
		case "/files/dep-good.jar":
			_, _ = w.Write(depJar)
		case "/files/bad-root.jar":
			// 返回内容与声明的 SHA-512 不一致，模拟下载损坏或中间人篡改。
			tampered := append([]byte(nil), badJar...)
			tampered[len(tampered)-1] ^= 0xff
			_, _ = w.Write(tampered)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	_, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROLLBACK"})
	if err == nil || !strings.Contains(err.Error(), "SHA-512") {
		t.Fatalf("expected SHA-512 failure, got %v", err)
	}
	modsDir := filepath.Join(fx.gameDir, "mods")
	entries, readErr := os.ReadDir(modsDir)
	if readErr != nil {
		t.Fatalf("mods dir should exist after staging: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("failed install must leave no staged or dependency files, got %v", entries)
	}
	content, contentErr := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if contentErr != nil || len(content.Mods) != 0 || content.TrashCount != 0 {
		t.Fatalf("content should be unchanged after failure: %#v err=%v", content, contentErr)
	}
	paths, _ := fx.service.resolveInstance(testInstanceID)
	if _, statErr := os.Stat(paths.IndexFile); !os.IsNotExist(statErr) {
		t.Fatalf("index should not be written after failed install: %v", statErr)
	}
}

func TestInstallShaderPackFromModrinth(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "vanilla")
	shaderBytes := zipBytes(t, map[string][]byte{
		"shaders/shaders.properties": []byte("profile.HIGH=High\n"),
		"shaders/program/final.fsh":  []byte("// shader"),
	})
	requestSeen := ""
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/SHADER":
			writeJSONBody(t, w, map[string]any{"id": "SHADER", "project_type": "shader"})
		case "/project/SHADER/version":
			requestSeen = r.URL.RawQuery
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_SHADER", ProjectID: "SHADER", Name: "Complementary Test", VersionNumber: "1.0.0",
				Loaders: []string{"iris", "optifine"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "ComplementaryTest.zip", shaderBytes)},
			}})
		case "/files/ComplementaryTest.zip":
			_, _ = w.Write(shaderBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	result, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindShader, ProjectID: "SHADER"})
	if err != nil {
		t.Fatalf("InstallProject shader: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].FileName != "ComplementaryTest.zip" {
		t.Fatalf("unexpected shader install result: %#v", result)
	}
	if strings.Contains(requestSeen, "loaders=") || !strings.Contains(requestSeen, "game_versions=") {
		t.Fatalf("shader version query should only filter game versions, got %q", requestSeen)
	}
	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil || len(content.Shaders) != 1 {
		t.Fatalf("expected one shader after install: %#v err=%v", content, err)
	}
	shader := content.Shaders[0]
	if !shader.Valid || shader.Source != SourceModrinth || shader.ProjectID != "SHADER" || shader.VersionID != "V_SHADER" {
		t.Fatalf("unexpected installed shader metadata: %#v", shader)
	}
	if _, statErr := os.Stat(filepath.Join(fx.gameDir, "shaderpacks", "ComplementaryTest.zip")); statErr != nil {
		t.Fatalf("shader file not on disk: %v", statErr)
	}
}

func TestModrinthErrorMessagesAndRecovery(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = fmt.Fprintf(w, `{"error":"rate_limited","description":"Too many requests, please slow down"}`)
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())
	_, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod})
	if err == nil || !strings.Contains(err.Error(), "HTTP 429") || !strings.Contains(err.Error(), "Too many requests") {
		t.Fatalf("expected readable rate-limit error, got %v", err)
	}
	if _, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: "unknown"}); err == nil {
		t.Fatal("expected invalid kind rejection")
	}
	if _, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "../bad"}); err == nil {
		t.Fatal("expected invalid project id rejection")
	}
	if _, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROOT", VersionID: "../bad"}); err == nil {
		t.Fatal("expected invalid version id rejection")
	}
}

func TestReinstallReplacesOldVersionAndKeepsUnrelatedLocalFile(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	v1Jar := fabricModJar(t, "updatemod", "Update Mod", "1.0.0", "Author", "第一版")
	v2Jar := fabricModJar(t, "updatemod", "Update Mod", "2.0.0", "Author", "第二版")
	localBytes := []byte("local jar placeholder")
	writeFile(t, filepath.Join(fx.gameDir, "mods", "upd-2.jar"), localBytes)

	var mu sync.Mutex
	active := []modrinthVersion{}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/UPD":
			writeJSONBody(t, w, map[string]any{"id": "UPD", "project_type": "mod"})
		case "/project/UPD/version":
			mu.Lock()
			versions := append([]modrinthVersion(nil), active...)
			mu.Unlock()
			writeJSONBody(t, w, versions)
		case "/files/upd-1.jar":
			_, _ = w.Write(v1Jar)
		case "/files/upd-2.jar":
			_, _ = w.Write(v2Jar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	v1 := modrinthVersion{
		ID: "V1", ProjectID: "UPD", Name: "Update Mod 1.0.0", VersionNumber: "1.0.0",
		Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
		DatePublished: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		Files:         []modrinthFile{servedFile(server.URL, "upd-1.jar", v1Jar)},
	}
	v2 := modrinthVersion{
		ID: "V2", ProjectID: "UPD", Name: "Update Mod 2.0.0", VersionNumber: "2.0.0",
		Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
		DatePublished: time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC),
		Files:         []modrinthFile{servedFile(server.URL, "upd-2.jar", v2Jar)},
	}
	setVersions := func(versions ...modrinthVersion) {
		mu.Lock()
		active = versions
		mu.Unlock()
	}

	setVersions(v1)
	first, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "UPD"})
	if err != nil || len(first.Files) != 1 || first.Files[0].FileName != "upd-1.jar" || first.Files[0].Required {
		t.Fatalf("first install unexpected: %#v err=%v", first, err)
	}

	// 上游发布新版本后再次安装：旧文件应进回收目录，且既有的同名本地文件不能被覆盖。
	setVersions(v2, v1)
	second, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "UPD"})
	if err != nil {
		t.Fatalf("second install: %v", err)
	}
	if len(second.Files) != 1 || second.Files[0].VersionID != "V2" || second.Files[0].FileName != "upd-2-2.jar" {
		t.Fatalf("expected conflict-safe file name upd-2-2.jar for new version, got %#v", second.Files)
	}
	modsDir := filepath.Join(fx.gameDir, "mods")
	if _, statErr := os.Stat(filepath.Join(modsDir, "upd-1.jar")); !os.IsNotExist(statErr) {
		t.Fatalf("old version should be removed from mods: %v", statErr)
	}
	if got, readErr := os.ReadFile(filepath.Join(modsDir, "upd-2.jar")); readErr != nil || string(got) != string(localBytes) {
		t.Fatalf("unrelated local file must stay byte-for-byte untouched: err=%v body=%q", readErr, string(got))
	}
	if got, readErr := os.ReadFile(filepath.Join(modsDir, "upd-2-2.jar")); readErr != nil || string(got) != string(v2Jar) {
		t.Fatalf("new version content mismatch: err=%v len=%d", readErr, len(got))
	}
	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil || len(content.Mods) != 2 || content.TrashCount != 1 {
		t.Fatalf("expected local file + new installed version + one trashed old file, got %#v err=%v", content, err)
	}
	var installed ContentItem
	var local ContentItem
	for _, mod := range content.Mods {
		if mod.FileName == "upd-2-2.jar" {
			installed = mod
		}
		if mod.FileName == "upd-2.jar" {
			local = mod
		}
	}
	if installed.Source != SourceModrinth || installed.ProjectID != "UPD" || installed.VersionID != "V2" || installed.Version != "2.0.0" {
		t.Fatalf("unexpected replacement metadata: %#v", installed)
	}
	if local.Source != SourceLocal || local.ProjectID != "" {
		t.Fatalf("local file must not inherit Modrinth index metadata: %#v", local)
	}
	paths, _ := fx.service.resolveInstance(testInstanceID)
	index, indexErr := readContentIndex(paths.IndexFile)
	if indexErr != nil || len(index.Files) != 1 || index.Files[indexKey(KindMod, "upd-2-2.jar")].VersionID != "V2" {
		t.Fatalf("index should contain only replaced installed version: %#v err=%v", index, indexErr)
	}
}

func TestInstallResourcePackFromModrinth(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "vanilla")
	packBytes := zipBytes(t, map[string][]byte{
		"pack.mcmeta": []byte(`{"pack":{"pack_format":34,"description":"Real resource pack"}}`),
	})
	querySeen := ""
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/PACK":
			writeJSONBody(t, w, map[string]any{"id": "PACK", "project_type": "resourcepack"})
		case "/project/PACK/version":
			querySeen = r.URL.RawQuery
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_PACK", ProjectID: "PACK", Name: "Real Pack 1.0.0", VersionNumber: "1.0.0",
				Loaders: []string{"minecraft"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 6, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "RealPack.zip", packBytes)},
			}})
		case "/files/RealPack.zip":
			_, _ = w.Write(packBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	result, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindResourcePack, ProjectID: "PACK"})
	if err != nil {
		t.Fatalf("InstallProject resourcepack: %v", err)
	}
	if len(result.Files) != 1 || result.Files[0].FileName != "RealPack.zip" {
		t.Fatalf("unexpected resourcepack install result: %#v", result)
	}
	if strings.Contains(querySeen, "loaders=") || !strings.Contains(querySeen, "game_versions=") {
		t.Fatalf("resourcepack version query should not filter loaders, got %q", querySeen)
	}
	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil || len(content.ResourcePacks) != 1 {
		t.Fatalf("expected one resource pack: %#v err=%v", content, err)
	}
	pack := content.ResourcePacks[0]
	if pack.Enabled || pack.Source != SourceModrinth || pack.ProjectID != "PACK" || pack.Description != "Real resource pack" {
		t.Fatalf("unexpected installed resourcepack metadata: %#v", pack)
	}
	enabled, err := fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindResourcePack, FileName: "RealPack.zip", Enabled: true})
	if err != nil || !enabled.ResourcePacks[0].Enabled || enabled.ResourcePacks[0].Source != SourceModrinth {
		t.Fatalf("installed resourcepack should be enableable: %#v err=%v", enabled, err)
	}
}
