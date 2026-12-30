package content

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// ===== 测试夹具 =====

func newInstanceWithID(t *testing.T, id, mcVersion, loader string) instanceFixture {
	t.Helper()
	root := t.TempDir()
	instanceDir := filepath.Join(root, "instances", id)
	gameDir := filepath.Join(instanceDir, ".minecraft")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := map[string]any{
		"schemaVersion": 1, "id": id, "name": "测试实例 " + id[len(id)-4:],
		"mcVersion": mcVersion, "loader": loader, "loaderVersion": "", "icon": "🟩",
	}
	raw, _ := json.MarshalIndent(manifest, "", "  ")
	if err := os.WriteFile(filepath.Join(instanceDir, "instance.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return instanceFixture{root: root, instanceDir: instanceDir, gameDir: gameDir, service: newService(root, "", &http.Client{})}
}

func installRequest(instanceID, kind, projectID string) InstallRequest {
	return InstallRequest{InstanceID: instanceID, Kind: kind, ProjectID: projectID}
}

func waitTaskTerminal(t *testing.T, svc *Service, taskID string, timeout time.Duration) ContentTask {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := svc.GetContentTask(taskID)
		if err != nil {
			t.Fatalf("GetContentTask: %v", err)
		}
		if task.Status != TaskStatusQueued && task.Status != TaskStatusRunning {
			return task
		}
		time.Sleep(25 * time.Millisecond)
	}
	task, _ := svc.GetContentTask(taskID)
	t.Fatalf("任务未在超时内结束: %+v", task)
	return ContentTask{}
}

// ===== 依赖计划：替换 / 保留 / 可选 / 内嵌 =====

func TestDependencyPlanClassifiesReplaceKeepOptionalAndEmbedded(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	oldDep := []byte("old dep bytes")
	rootJar := fabricModJar(t, "rootmod", "Root Mod", "2.0.0", "A", "root")
	depJar := fabricModJar(t, "depmod", "Dep Mod", "2.0.0", "B", "dep")

	writeFile(t, filepath.Join(fx.gameDir, "mods", "dep-1.jar"), oldDep)
	index := newContentIndex()
	index.Files[indexKey(KindMod, "dep-1.jar")] = indexedFile{
		Kind: KindMod, FileName: "dep-1.jar", ProjectID: "DEP", VersionID: "V_DEP_OLD",
		Name: "Dep Mod 1.0.0", VersionNumber: "1.0.0", SHA512: sha512Hex(oldDep), SizeBytes: int64(len(oldDep)), InstalledAtMS: 1,
	}
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), index); err != nil {
		t.Fatal(err)
	}

	depNew := modrinthVersion{
		ID: "V_DEP_NEW", ProjectID: "DEP", Name: "Dep Mod 2.0.0", VersionNumber: "2.0.0",
		Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
		DatePublished: time.Date(2025, 2, 1, 0, 0, 0, 0, time.UTC),
		Files:         []modrinthFile{servedFile("", "dep-2.jar", depJar)},
	}
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/ROOT", "/project/DEP":
			title := "Dep Mod"
			if strings.HasSuffix(r.URL.Path, "/ROOT") {
				title = "Root Mod"
			}
			writeJSONBody(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/project/"), "project_type": "mod", "title": title})
		case "/project/ROOT/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_ROOT", ProjectID: "ROOT", Name: "Root Mod 2.0.0", VersionNumber: "2.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 3, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, "root-2.jar", rootJar)},
				Dependencies: []modrinthDependency{
					{ProjectID: "DEP", VersionID: "V_DEP_NEW", DependencyType: "required"},
					{ProjectID: "OPT", DependencyType: "optional"},
					{ProjectID: "EMB", DependencyType: "embedded"},
				},
			}})
		case "/version/V_DEP_NEW":
			copyDep := depNew
			copyDep.Files = []modrinthFile{servedFile(server.URL, "dep-2.jar", depJar)}
			writeJSONBody(t, w, copyDep)
		case "/files/root-2.jar":
			_, _ = w.Write(rootJar)
		case "/files/dep-2.jar":
			_, _ = w.Write(depJar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	plan, err := fx.service.PlanInstall(installRequest(testInstanceID, KindMod, "ROOT"))
	if err != nil {
		t.Fatalf("PlanInstall: %v", err)
	}
	if len(plan.Install) != 1 || plan.Install[0].ProjectID != "ROOT" {
		t.Fatalf("Install 应为 ROOT，实际 %+v", plan.Install)
	}
	if len(plan.Replace) != 1 || plan.Replace[0].ProjectID != "DEP" || plan.Replace[0].VersionID != "V_DEP_NEW" {
		t.Fatalf("Replace 应为 DEP@V_DEP_NEW，实际 %+v", plan.Replace)
	}
	if len(plan.Keep) != 0 {
		t.Fatalf("Keep 应为空，实际 %+v", plan.Keep)
	}
	optionalTypes := map[string]bool{}
	for _, item := range plan.Optional {
		optionalTypes[item.DependencyType] = true
	}
	if len(plan.Optional) != 2 || !optionalTypes["optional"] || !optionalTypes["embedded"] {
		t.Fatalf("可选/内嵌依赖应列出且不安装，实际 %+v", plan.Optional)
	}

	// 真正安装：替换旧 DEP 并把旧文件移入内容回收站，同时安装 ROOT。
	result, err := fx.service.InstallProject(installRequest(testInstanceID, KindMod, "ROOT"))
	if err != nil {
		t.Fatalf("InstallProject: %v", err)
	}
	if len(result.Files) != 2 {
		t.Fatalf("应安装 2 个文件，实际 %+v", result.Files)
	}
	tasks := fx.service.ListContentTasks()
	if len(tasks) != 1 || tasks[0].ProjectTitle != "Root Mod" {
		t.Fatalf("任务应记录根项目标题 Root Mod，实际 %+v", tasks)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", "dep-1.jar")); !os.IsNotExist(err) {
		t.Fatalf("旧版本应被替换移走: %v", err)
	}
	trashEntries, _ := os.ReadDir(filepath.Join(fx.gameDir, contentTrashDirName, "mods"))
	if len(trashEntries) != 1 || !strings.HasSuffix(trashEntries[0].Name(), "-dep-1.jar") {
		t.Fatalf("旧版本应进入内容回收站，实际 %+v", trashEntries)
	}

	// 再次规划：ROOT 与 DEP 均应判定为 keep。
	planAgain, err := fx.service.PlanInstall(installRequest(testInstanceID, KindMod, "ROOT"))
	if err != nil {
		t.Fatalf("PlanInstall again: %v", err)
	}
	if len(planAgain.Install) != 0 || len(planAgain.Replace) != 0 {
		t.Fatalf("完整安装后不应重复下载：%+v", planAgain)
	}
	if len(planAgain.Keep) != 2 {
		t.Fatalf("Keep 应包含 ROOT 与 DEP，实际 %+v", planAgain.Keep)
	}
}

// ===== 依赖冲突与循环依赖 =====

func TestDependencyConflictAndCycleAreReported(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	jar := fabricModJar(t, "x", "X", "1.0.0", "A", "x")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		versionWith := func(id, project string, deps ...modrinthDependency) modrinthVersion {
			return modrinthVersion{
				ID: id, ProjectID: project, Name: project + " " + id, VersionNumber: id,
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
				Files:         []modrinthFile{servedFile(server.URL, strings.ToLower(project+id+".jar"), jar)},
				Dependencies:  deps,
			}
		}
		switch r.URL.Path {
		case "/project/ROOT", "/project/MID", "/project/DEP", "/project/CYCLEA", "/project/CYCLEB":
			writeJSONBody(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/project/"), "project_type": "mod"})
		case "/project/ROOT/version":
			writeJSONBody(t, w, []modrinthVersion{versionWith("V_ROOT", "ROOT",
				modrinthDependency{ProjectID: "MID", DependencyType: "required"},
				modrinthDependency{ProjectID: "DEP", VersionID: "V_DEP_A", DependencyType: "required"})})
		case "/project/MID/version":
			writeJSONBody(t, w, []modrinthVersion{versionWith("V_MID", "MID",
				modrinthDependency{ProjectID: "DEP", VersionID: "V_DEP_B", DependencyType: "required"})})
		case "/version/V_DEP_A":
			writeJSONBody(t, w, versionWith("V_DEP_A", "DEP"))
		case "/version/V_DEP_B":
			writeJSONBody(t, w, versionWith("V_DEP_B", "DEP"))
		case "/project/CYCLEA/version":
			writeJSONBody(t, w, []modrinthVersion{versionWith("V_CA", "CYCLEA",
				modrinthDependency{ProjectID: "CYCLEB", DependencyType: "required"})})
		case "/project/CYCLEB/version":
			writeJSONBody(t, w, []modrinthVersion{versionWith("V_CB", "CYCLEB",
				modrinthDependency{ProjectID: "CYCLEA", DependencyType: "required"})})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	plan, err := fx.service.PlanInstall(installRequest(testInstanceID, KindMod, "ROOT"))
	if err == nil || !strings.Contains(err.Error(), "依赖版本冲突") {
		t.Fatalf("应返回依赖版本冲突，实际 plan=%+v err=%v", plan, err)
	}
	if len(plan.Conflict) == 0 || plan.Conflict[0].ProjectID != "DEP" {
		t.Fatalf("结构化冲突信息缺失: %+v", plan.Conflict)
	}
	if _, err := fx.service.PlanInstall(installRequest(testInstanceID, KindMod, "CYCLEA")); err == nil || !strings.Contains(err.Error(), "循环依赖") {
		t.Fatalf("应返回循环依赖错误，实际 %v", err)
	}
}

// ===== 项目类型与 HTTP 下载安全 =====

func TestInstallRejectsProjectTypeMismatchAndExplicitVersionFromOtherProject(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	jar := fabricModJar(t, "s", "Shader", "1.0.0", "A", "s")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/FAKESHADER":
			writeJSONBody(t, w, map[string]any{"id": "FAKESHADER", "project_type": "shader"})
		case "/project/ROOT":
			writeJSONBody(t, w, map[string]any{"id": "ROOT", "project_type": "mod"})
		case "/project/ROOT/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_ROOT", ProjectID: "ROOT", Name: "R", VersionNumber: "1",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "r.jar", jar)},
			}})
		case "/version/V_OTHER":
			writeJSONBody(t, w, modrinthVersion{
				ID: "V_OTHER", ProjectID: "OTHER", Name: "O", VersionNumber: "1",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				Files: []modrinthFile{servedFile(server.URL, "o.jar", jar)},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	if _, err := fx.service.InstallProject(installRequest(testInstanceID, KindMod, "FAKESHADER")); err == nil || !strings.Contains(err.Error(), "不一致") {
		t.Fatalf("project_type 与 kind 不一致应拒绝，实际 %v", err)
	}
	if _, err := fx.service.InstallProject(InstallRequest{InstanceID: testInstanceID, Kind: KindMod, ProjectID: "ROOT", VersionID: "V_OTHER"}); err == nil || !strings.Contains(err.Error(), "不属于目标项目") {
		t.Fatalf("显式版本不属于目标项目应拒绝，实际 %v", err)
	}
}

func TestDownloadURLRequiresHTTPSInProduction(t *testing.T) {
	svc := &Service{}
	if _, err := svc.validateDownloadURL("http://cdn.example.com/file.jar"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("生产模式必须拒绝 HTTP 下载地址，实际 %v", err)
	}
	if _, err := svc.validateDownloadURL("https://cdn.example.com/file.jar"); err != nil {
		t.Fatalf("HTTPS 下载地址应允许: %v", err)
	}
	if _, err := svc.validateDownloadURL("ftp://cdn.example.com/file.jar"); err == nil {
		t.Fatal("非 HTTP(S) 协议应拒绝")
	}
	// 仅显式测试注入可打开 HTTP。
	svc.allowHTTP = true
	if _, err := svc.validateDownloadURL("http://127.0.0.1:8080/file.jar"); err != nil {
		t.Fatalf("测试注入 allowHTTP 后应允许本地 HTTP: %v", err)
	}
}

// ===== 内容事务恢复 =====

func TestContentTransactionRecoveryRollsBackAndCommits(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	oldBytes := []byte("old-mod-bytes")
	newBytes := []byte("new-mod-bytes")
	oldRecord := indexedFile{Kind: KindMod, FileName: "old.jar", ProjectID: "P", VersionID: "V1", SHA512: sha512Hex(oldBytes), SizeBytes: int64(len(oldBytes)), Origin: OriginLauncher}
	newRecord := indexedFile{Kind: KindMod, FileName: "new.jar", ProjectID: "P", VersionID: "V2", SHA512: sha512Hex(newBytes), SizeBytes: int64(len(newBytes)), Origin: OriginLauncher}
	indexBefore := newContentIndex()
	indexBefore.Files[indexKey(KindMod, "old.jar")] = oldRecord
	indexAfter := newContentIndex()
	indexAfter.Files[indexKey(KindMod, "new.jar")] = newRecord

	// --- 回滚场景：旧文件已移入回收站，新文件已落盘，但索引还没提交 ---
	writeFile(t, filepath.Join(fx.gameDir, "mods", "new.jar"), newBytes)
	writeFile(t, filepath.Join(fx.gameDir, contentTrashDirName, "mods", "1700000000000000000-old.jar"), oldBytes)
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), indexBefore); err != nil {
		t.Fatal(err)
	}
	txn := &contentTransaction{
		ID: "1700000000000000000", Operation: "install", InstanceID: testInstanceID, Phase: "moved-old",
		OldFiles:    []txnFile{{Path: "mods/old.jar", TrashPath: filepath.ToSlash(filepath.Join(contentTrashDirName, "mods", "1700000000000000000-old.jar"))}},
		NewFiles:    []txnFile{{Path: "mods/new.jar", TempPath: "mods/.nv-download-x", SHA512: newRecord.SHA512, SizeBytes: newRecord.SizeBytes}},
		IndexBefore: indexBefore, IndexAfter: indexAfter, CreatedAtMs: 1,
	}
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	recovered, err := RecoverContentTransaction(fx.gameDir)
	if err != nil || !recovered {
		t.Fatalf("回滚恢复失败: recovered=%v err=%v", recovered, err)
	}
	if body, err := os.ReadFile(filepath.Join(fx.gameDir, "mods", "old.jar")); err != nil || string(body) != string(oldBytes) {
		t.Fatalf("旧文件未从回收站还原: %q %v", body, err)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", "new.jar")); !os.IsNotExist(err) {
		t.Fatalf("回滚应移除未提交的新文件: %v", err)
	}
	indexOnDisk, _ := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
	if !indexesEqual(indexOnDisk, indexBefore) {
		t.Fatalf("回滚后索引应恢复 IndexBefore: %+v", indexOnDisk)
	}
	if _, err := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(err) {
		t.Fatal("事务日志应被删除")
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, contentTrashDirName, "mods", "1700000000000000000-old.jar")); !os.IsNotExist(err) {
		t.Fatal("回滚后回收站中的临时旧文件应已移回")
	}

	// --- 提交场景：新文件已就位、索引已写入、日志尚未删除 ---
	if err := os.Remove(filepath.Join(fx.gameDir, "mods", "old.jar")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fx.gameDir, "mods", "new.jar"), newBytes)
	writeFile(t, filepath.Join(fx.gameDir, contentTrashDirName, "mods", "1700000000000000001-old.jar"), oldBytes)
	if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), indexAfter); err != nil {
		t.Fatal(err)
	}
	txn.ID = "1700000000000000001"
	txn.Phase = "written"
	txn.OldFiles[0].TrashPath = filepath.ToSlash(filepath.Join(contentTrashDirName, "mods", "1700000000000000001-old.jar"))
	if err := writeContentTransaction(fx.gameDir, txn); err != nil {
		t.Fatal(err)
	}
	recovered, err = RecoverContentTransaction(fx.gameDir)
	if err != nil || !recovered {
		t.Fatalf("提交恢复失败: recovered=%v err=%v", recovered, err)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", "new.jar")); err != nil {
		t.Fatalf("已提交的新文件不应被删除: %v", err)
	}
	// 安装替换正常完成时旧版本保留在回收站供用户恢复；崩溃后向前提交也必须一致，
	// 不能把用户仍可恢复的旧版本当作临时垃圾永久删除。
	oldInTrash, trashErr := os.ReadFile(filepath.Join(fx.gameDir, contentTrashDirName, "mods", "1700000000000000001-old.jar"))
	if trashErr != nil || string(oldInTrash) != string(oldBytes) {
		t.Fatalf("提交恢复后回收站旧版本应保留: %q err=%v", oldInTrash, trashErr)
	}
	indexOnDisk, _ = readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
	if !indexesEqual(indexOnDisk, indexAfter) {
		t.Fatalf("提交后索引应保持 IndexAfter: %+v", indexOnDisk)
	}
	if _, err := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(err) {
		t.Fatal("提交恢复后事务日志应删除")
	}

	// --- 孤儿临时文件清理（启动恢复） ---
	writeFile(t, filepath.Join(fx.gameDir, "mods", ".nv-download-orphan-0"), []byte("temp"))
	writeFile(t, filepath.Join(fx.instanceDir, ".content-index.json.tmp-123456"), []byte("tmp"))
	if _, err := RecoverAllContentTransactions(fx.root); err != nil {
		t.Fatalf("RecoverAllContentTransactions: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", ".nv-download-orphan-0")); !os.IsNotExist(err) {
		t.Fatal("孤儿下载临时文件应被清理")
	}
	if _, err := os.Stat(filepath.Join(fx.instanceDir, ".content-index.json.tmp-123456")); !os.IsNotExist(err) {
		t.Fatal("孤儿索引临时文件应被清理")
	}
}

// ===== 运行中写保护 =====

func TestContentWritesRejectedWhileRunningOrStopping(t *testing.T) {
	original := instanceActivity
	t.Cleanup(func() { instanceActivity = original })
	for _, state := range []string{"running", "stopping", "starting_process"} {
		t.Run(state, func(t *testing.T) {
			fx := newInstanceFixture(t, "1.21.1", "fabric")
			writeFile(t, filepath.Join(fx.gameDir, "mods", "a.jar"), fabricModJar(t, "a", "A", "1", "X", "A"))
			instanceActivity = func(string) (string, bool) { return state, true }

			if _, err := fx.service.SetContentEnabled(SetContentEnabledRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "a.jar", Enabled: false}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("运行中应拒绝启用/禁用: %v", err)
			}
			if _, err := fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: "a.jar"}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("运行中应拒绝删除: %v", err)
			}
			if _, err := fx.service.StartInstallTask(installRequest(testInstanceID, KindMod, "ROOT")); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("运行中应拒绝安装任务: %v", err)
			}
			if _, err := fx.service.RestoreContent(RestoreContentRequest{InstanceID: testInstanceID, TrashID: "mods/1-a.jar"}); err == nil || !strings.Contains(err.Error(), "退出游戏后") {
				t.Fatalf("运行中应拒绝回收站恢复: %v", err)
			}
			// 确认内容没有被改动。
			if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", "a.jar")); err != nil {
				t.Fatalf("拒绝写入后原文件不应消失: %v", err)
			}
		})
	}
	instanceActivity = original
}

// ===== 内容任务：进度、取消、跨实例并行、同实例串行 =====

func TestContentTaskProgressAndCancellation(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	jar := fabricModJar(t, "slow", "Slow", "1.0.0", "A", "slow")
	started := make(chan struct{})
	var once sync.Once
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/SLOW":
			writeJSONBody(t, w, map[string]any{"id": "SLOW", "project_type": "mod"})
		case "/project/SLOW/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_SLOW", ProjectID: "SLOW", Name: "Slow", VersionNumber: "1.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "slow.jar", jar)},
			}})
		case "/files/slow.jar":
			once.Do(func() { close(started) })
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	task, err := fx.service.StartInstallTask(installRequest(testInstanceID, KindMod, "SLOW"))
	if err != nil {
		t.Fatalf("StartInstallTask: %v", err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("任务未进入下载阶段")
	}
	running, err := fx.service.GetContentTask(task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if running.Status != TaskStatusRunning || running.Phase != PhaseDownloading || running.Total != 1 || running.Current != 0 {
		t.Fatalf("下载进度快照不符: %+v", running)
	}
	listed := fx.service.ListContentTasks()
	if len(listed) != 1 || listed[0].TaskID != task.TaskID {
		t.Fatalf("任务列表不符: %+v", listed)
	}
	if _, err := fx.service.CancelContentTask(task.TaskID); err != nil {
		t.Fatal(err)
	}
	final := waitTaskTerminal(t, fx.service, task.TaskID, 5*time.Second)
	if final.Status != TaskStatusCancelled {
		t.Fatalf("取消后任务应为 cancelled，实际 %+v", final)
	}
	entries, _ := os.ReadDir(filepath.Join(fx.gameDir, "mods"))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".nv-download-") {
			t.Fatalf("取消后不应残留临时文件: %s", entry.Name())
		}
	}
	if _, err := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(err) {
		t.Fatal("取消后不应留下事务日志")
	}
}

func TestContentTasksRunInParallelAcrossInstancesAndSerializePerInstance(t *testing.T) {
	root := t.TempDir()
	const idA = "inst-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const idB = "inst-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	gameA := filepath.Join(root, "instances", idA, ".minecraft")
	gameB := filepath.Join(root, "instances", idB, ".minecraft")
	for _, pair := range [][2]string{{idA, gameA}, {idB, gameB}} {
		if err := os.MkdirAll(pair[1], 0o755); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"schemaVersion": 1, "id": pair[0], "name": pair[0], "mcVersion": "1.21.1", "loader": "fabric"})
		if err := os.WriteFile(filepath.Join(root, "instances", pair[0], "instance.json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := newService(root, "", &http.Client{})
	jarA := fabricModJar(t, "para", "Parallel A", "1.0.0", "A", "a")
	jarB := fabricModJar(t, "parb", "Parallel B", "1.0.0", "B", "b")
	release := make(chan struct{})
	slowStarted := make(chan struct{})
	var slowOnce sync.Once
	var active int32
	var maxActive int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/A", "/project/B":
			writeJSONBody(t, w, map[string]any{"id": strings.TrimPrefix(r.URL.Path, "/project/"), "project_type": "mod"})
		case "/project/A/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_A", ProjectID: "A", Name: "A", VersionNumber: "1.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "a.jar", jarA)},
			}})
		case "/project/B/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_B", ProjectID: "B", Name: "B", VersionNumber: "1.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "b.jar", jarB)},
			}})
		case "/files/a.jar":
			slowOnce.Do(func() { close(slowStarted) })
			// 第一次请求阻塞到测试放行；之后（另一实例或重试）立即返回。
			select {
			case <-release:
			default:
				<-release
			}
			current := atomic.AddInt32(&active, 1)
			for {
				previous := atomic.LoadInt32(&maxActive)
				if current <= previous || atomic.CompareAndSwapInt32(&maxActive, previous, current) {
					break
				}
			}
			time.Sleep(150 * time.Millisecond)
			atomic.AddInt32(&active, -1)
			_, _ = w.Write(jarA)
		case "/files/b.jar":
			_, _ = w.Write(jarB)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	svc.apiBase = server.URL
	setTestHTTPClient(svc, server.Client())

	taskA1, err := svc.StartInstallTask(installRequest(idA, KindMod, "A"))
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("实例 A 任务未开始下载")
	}
	// 同一实例的第二个任务必须排队等待（排队期间不能进入写入阶段）。
	taskA2, err := svc.StartInstallTask(installRequest(idA, KindMod, "B"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(150 * time.Millisecond)
	queued, _ := svc.GetContentTask(taskA2.TaskID)
	if queued.Status != TaskStatusQueued {
		t.Fatalf("同一实例的第二个任务应处于 queued，实际 %+v", queued)
	}
	// 不同实例可以并行下载（不受 A 的排队影响）。
	startB := time.Now()
	taskB, err := svc.StartInstallTask(installRequest(idB, KindMod, "B"))
	if err != nil {
		t.Fatal(err)
	}
	finalB := waitTaskTerminal(t, svc, taskB.TaskID, 5*time.Second)
	if finalB.Status != TaskStatusSuccess {
		t.Fatalf("实例 B 任务应成功: %+v", finalB)
	}
	if time.Since(startB) > 3*time.Second {
		t.Fatalf("实例 B 不应被实例 A 的下载阻塞，耗时 %s", time.Since(startB))
	}
	close(release)
	finalA1 := waitTaskTerminal(t, svc, taskA1.TaskID, 5*time.Second)
	finalA2 := waitTaskTerminal(t, svc, taskA2.TaskID, 5*time.Second)
	if finalA1.Status != TaskStatusSuccess || finalA2.Status != TaskStatusSuccess {
		t.Fatalf("实例 A 的两个任务应依次成功: %+v / %+v", finalA1, finalA2)
	}
	if _, err := os.Stat(filepath.Join(gameA, "mods", "a.jar")); err != nil {
		t.Fatalf("实例 A 模组缺失: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gameB, "mods", "b.jar")); err != nil {
		t.Fatalf("实例 B 模组缺失: %v", err)
	}
	if _, err := os.Stat(filepath.Join(gameB, "mods", "a.jar")); !os.IsNotExist(err) {
		t.Fatalf("实例 B 不应收到实例 A 的内容: %v", err)
	}
}

// ===== 对账、来源标记与内容回收站 =====

func TestScanReconcilesDiskAndIndexAndContentTrashLifecycle(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	localJar := fabricModJar(t, "localmod", "Local Mod", "1.0.0", "Me", "local")
	writeFile(t, filepath.Join(fx.gameDir, "mods", "local.jar"), localJar)

	content, err := fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatal(err)
	}
	if len(content.Mods) != 1 || content.Mods[0].Origin != OriginImported || content.Mods[0].Status != StatusUnrecognized || content.Mods[0].SHA512 == "" {
		t.Fatalf("本地导入模组应标记为 imported/unrecognized 并带哈希: %+v", content.Mods)
	}

	remoteJar := fabricModJar(t, "remotemod", "Remote Mod", "1.2.0", "Author", "remote")
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/REMOTE":
			writeJSONBody(t, w, map[string]any{"id": "REMOTE", "project_type": "mod"})
		case "/project/REMOTE/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_REMOTE", ProjectID: "REMOTE", Name: "Remote Mod 1.2.0", VersionNumber: "1.2.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "remote-1.2.jar", remoteJar)},
			}})
		case "/files/remote-1.2.jar":
			_, _ = w.Write(remoteJar)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())
	result, err := fx.service.InstallProject(installRequest(testInstanceID, KindMod, "REMOTE"))
	if err != nil {
		t.Fatalf("安装远端模组失败: %v", err)
	}
	remoteName := result.Files[0].FileName

	content, err = fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatal(err)
	}
	var remoteItem *ContentItem
	for index := range content.Mods {
		if content.Mods[index].ProjectID == "REMOTE" {
			remoteItem = &content.Mods[index]
		}
	}
	if remoteItem == nil || remoteItem.Origin != OriginLauncher || remoteItem.Status != StatusOK {
		t.Fatalf("远端安装项应标记为 launcher/ok: %+v", content.Mods)
	}

	// 内容被修改（同大小不同字节）→ damaged。
	tampered := append([]byte(nil), remoteJar...)
	tampered[len(tampered)-1] ^= 0xff
	if err := os.WriteFile(filepath.Join(fx.gameDir, "mods", remoteName), tampered, 0o644); err != nil {
		t.Fatal(err)
	}
	content, _ = fx.service.GetInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	remoteItem = nil
	for index := range content.Mods {
		if content.Mods[index].ProjectID == "REMOTE" {
			remoteItem = &content.Mods[index]
		}
	}
	if remoteItem == nil || remoteItem.Status != StatusDamaged {
		t.Fatalf("被篡改的文件应标记 damaged: %+v", content.Mods)
	}

	// 删除内容进入回收站，之后可从回收站恢复。
	if _, err := fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: remoteName}); err != nil {
		t.Fatalf("RemoveContent: %v", err)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", remoteName)); !os.IsNotExist(err) {
		t.Fatal("删除后原文件不应存在")
	}
	trash, err := fx.service.ListContentTrash(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatal(err)
	}
	if len(trash.Items) != 1 || trash.Items[0].OriginalFileName != remoteName || trash.Items[0].Kind != KindMod || !trash.Items[0].Restorable || trash.Items[0].SizeBytes == 0 || trash.Items[0].DeletedAtMs == 0 {
		t.Fatalf("回收站列表不符: %+v", trash)
	}
	if trash.TotalBytes == 0 {
		t.Fatal("回收站占用统计应大于 0")
	}
	restored, err := fx.service.RestoreContent(RestoreContentRequest{InstanceID: testInstanceID, TrashID: trash.Items[0].TrashID})
	if err != nil {
		t.Fatalf("RestoreContent: %v", err)
	}
	found := false
	for _, item := range restored.Mods {
		if item.ProjectID == "REMOTE" && item.FileName == remoteName {
			found = true
		}
	}
	if !found {
		t.Fatalf("恢复后内容应重新出现并保留项目信息: %+v", restored.Mods)
	}
	if _, err := os.Stat(filepath.Join(fx.gameDir, "mods", remoteName)); err != nil {
		t.Fatalf("恢复后文件应回到 mods: %v", err)
	}

	// 再次删除并永久清理回收站。
	if _, err := fx.service.RemoveContent(RemoveContentRequest{InstanceID: testInstanceID, Kind: KindMod, FileName: remoteName}); err != nil {
		t.Fatal(err)
	}
	trash, _ = fx.service.ListContentTrash(InstanceRequest{InstanceID: testInstanceID})
	if _, err := fx.service.DeleteTrashContent(DeleteTrashContentRequest{InstanceID: testInstanceID, TrashID: trash.Items[0].TrashID}); err != nil {
		t.Fatalf("永久删除回收站条目: %v", err)
	}
	trash, _ = fx.service.ListContentTrash(InstanceRequest{InstanceID: testInstanceID})
	if len(trash.Items) != 0 {
		t.Fatalf("永久删除后回收站应为空: %+v", trash)
	}

	// 索引记录的文件被手动删除 → 扫描时报告问题并移除索引记录，不再显示已安装。
	// 先重新安装一次（重新产生索引记录）。
	if _, err := fx.service.InstallProject(installRequest(testInstanceID, KindMod, "REMOTE")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(fx.gameDir, "mods", remoteName)); err != nil {
		t.Fatal(err)
	}
	reconciled, err := fx.service.ReconcileInstanceContent(InstanceRequest{InstanceID: testInstanceID})
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range reconciled.Mods {
		if item.ProjectID == "REMOTE" {
			t.Fatalf("文件不存在时不应继续显示为已安装: %+v", reconciled.Mods)
		}
	}
	if len(reconciled.IndexProblems) == 0 {
		t.Fatal("应报告索引记录文件不存在的问题")
	}
	index, _ := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
	for _, record := range index.Files {
		if record.ProjectID == "REMOTE" {
			t.Fatalf("失联记录的索引项应被移除: %+v", index.Files)
		}
	}
}

// ===== 搜索缓存、离线回退与旧请求取消 =====

func TestSearchCacheOfflineFallbackAndCancellation(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	var requests int32
	var fail atomic.Bool
	slowStarted := make(chan struct{})
	var slowOnce sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&requests, 1)
		if r.URL.Path != "/search" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("query") == "slow" {
			slowOnce.Do(func() { close(slowStarted) })
			<-r.Context().Done()
			return
		}
		if fail.Load() {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"unavailable","description":"服务暂时不可用"}`))
			return
		}
		writeJSONBody(t, w, modrinthSearchResponse{
			TotalHits: 1, Offset: 0, Limit: 20,
			Hits: []modrinthSearchHit{{ProjectID: "ROOT", Slug: "root", Title: "Root", ProjectType: "mod", Versions: []string{"1.21.1"}, Categories: []string{"fabric"}}},
		})
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fx.service.now = func() time.Time { return clock }

	first, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Query: "root"})
	if err != nil || len(first.Hits) != 1 || first.Cached {
		t.Fatalf("首次搜索不符: %+v %v", first, err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("首次搜索网络请求数 = %d", got)
	}
	second, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Query: "root"})
	if err != nil || len(second.Hits) != 1 || !second.Cached || second.CachedAtMs == 0 {
		t.Fatalf("TTL 内应使用缓存: %+v %v", second, err)
	}
	if got := atomic.LoadInt32(&requests); got != 1 {
		t.Fatalf("缓存命中不应访问网络，实际请求数 %d", got)
	}

	// 缓存过期后网络 503：应退避重试后回退最近缓存。
	clock = clock.Add(2 * time.Minute)
	fail.Store(true)
	fallback, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Query: "root"})
	if err != nil || len(fallback.Hits) != 1 || !fallback.Cached {
		t.Fatalf("离线应回退最近缓存: %+v %v", fallback, err)
	}
	if got := atomic.LoadInt32(&requests); got < 2 {
		t.Fatalf("应实际尝试网络请求，实际 %d", got)
	}

	// 旧请求取消：先发起一个阻塞搜索，再以同实例发起新搜索，旧请求应被取消。
	fail.Store(false)
	slowDone := make(chan error, 1)
	go func() {
		_, slowErr := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Query: "slow"})
		slowDone <- slowErr
	}()
	select {
	case <-slowStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("慢搜索未到达服务端")
	}
	if _, err := fx.service.SearchProjects(SearchRequest{InstanceID: testInstanceID, Kind: KindMod, Query: "another"}); err != nil {
		t.Fatalf("新搜索应成功: %v", err)
	}
	select {
	case slowErr := <-slowDone:
		if slowErr == nil {
			t.Fatal("旧搜索应因取消返回错误")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("旧搜索未被底层取消")
	}
}

// TestContentTaskCancelDuringWriteRollsBackCleanly 验证在写盘前/移动旧文件后/
// 写入新文件后（提交索引前）取消任务都会完整回滚，不留下半安装状态与临时文件；
// 重启恢复无事务日志残留，重试仍可成功。
func TestContentTaskCancelDuringWriteRollsBackCleanly(t *testing.T) {
	originalHook := contentWriteHook
	t.Cleanup(func() { contentWriteHook = originalHook })
	for _, cancelStep := range []string{"before-old", "after-old", "before-new", "before-index"} {
		t.Run(cancelStep, func(t *testing.T) {
			fx := newInstanceFixture(t, "1.21.1", "fabric")
			oldJar := fabricModJar(t, "cancelmod", "Cancel Mod", "1.0.0", "A", "old")
			newJar := fabricModJar(t, "cancelmod", "Cancel Mod", "2.0.0", "A", "new")
			writeFile(t, filepath.Join(fx.gameDir, "mods", "cancel-1.jar"), oldJar)
			indexBefore := newContentIndex()
			indexBefore.Files[indexKey(KindMod, "cancel-1.jar")] = indexedFile{
				Kind: KindMod, FileName: "cancel-1.jar", ProjectID: "CANCEL", VersionID: "V1",
				Name: "Cancel Mod 1.0.0", VersionNumber: "1.0.0", SHA512: sha512Hex(oldJar), SizeBytes: int64(len(oldJar)),
				InstalledAtMS: 1, Origin: OriginLauncher, Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
			}
			if err := writeContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName), indexBefore); err != nil {
				t.Fatal(err)
			}
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/project/CANCEL":
					writeJSONBody(t, w, map[string]any{"id": "CANCEL", "project_type": "mod"})
				case "/project/CANCEL/version":
					writeJSONBody(t, w, []modrinthVersion{{
						ID: "V2", ProjectID: "CANCEL", Name: "Cancel Mod 2.0.0", VersionNumber: "2.0.0",
						Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
						DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "cancel-2.jar", newJar)},
					}})
				case "/files/cancel-2.jar":
					_, _ = w.Write(newJar)
				default:
					http.NotFound(w, r)
				}
			}))
			defer server.Close()
			fx.service.apiBase = server.URL
			setTestHTTPClient(fx.service, server.Client())

			var taskID string
			contentWriteHook = func(step string) {
				if step != cancelStep {
					return
				}
				fx.service.tasksMu.Lock()
				cancel := fx.service.taskCancels[taskID]
				fx.service.tasksMu.Unlock()
				if cancel != nil {
					cancel()
				}
			}
			task, err := fx.service.StartInstallTask(installRequest(testInstanceID, KindMod, "CANCEL"))
			if err != nil {
				t.Fatal(err)
			}
			taskID = task.TaskID
			final := waitTaskTerminal(t, fx.service, task.TaskID, 5*time.Second)
			contentWriteHook = nil
			if final.Status != TaskStatusCancelled {
				t.Fatalf("在 %s 取消后任务应为 cancelled，实际 %+v", cancelStep, final)
			}
			// 旧文件必须仍存在且内容未变；新文件不得残留。
			body, readErr := os.ReadFile(filepath.Join(fx.gameDir, "mods", "cancel-1.jar"))
			if readErr != nil || string(body) != string(oldJar) {
				t.Fatalf("取消后旧文件应恢复原状: err=%v", readErr)
			}
			if _, statErr := os.Stat(filepath.Join(fx.gameDir, "mods", "cancel-2.jar")); !os.IsNotExist(statErr) {
				t.Fatalf("取消后不应存在新版本文件: %v", statErr)
			}
			// 索引必须保持删除前的快照。
			indexNow, err := readContentIndex(filepath.Join(fx.instanceDir, contentIndexFileName))
			if err != nil || !indexesEqual(indexNow, indexBefore) {
				t.Fatalf("取消后索引应保持原状: %+v err=%v", indexNow, err)
			}
			if _, statErr := os.Stat(contentTxnPath(fx.gameDir)); !os.IsNotExist(statErr) {
				t.Fatalf("取消后不应残留事务日志: %v", statErr)
			}
			entries, _ := os.ReadDir(filepath.Join(fx.gameDir, "mods"))
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".nv-download-") {
					t.Fatalf("取消后不应残留下载临时文件: %s", entry.Name())
				}
			}
			// 模拟重启后的启动恢复：不应再发现未完成事务。
			recovered, recoverErr := RecoverContentTransaction(fx.gameDir)
			if recoverErr != nil || recovered {
				t.Fatalf("取消后重启恢复不应再改动事务: recovered=%v err=%v", recovered, recoverErr)
			}
			// 重试：同一请求重新规划并成功替换（旧版本进入回收站），不会重复写入已提交文件。
			retried, err := fx.service.RetryContentTask(task.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			retryFinal := waitTaskTerminal(t, fx.service, retried.TaskID, 5*time.Second)
			if retryFinal.Status != TaskStatusSuccess || retryFinal.Result == nil || len(retryFinal.Result.Files) == 0 {
				t.Fatalf("重试应成功并安装新版本: %+v", retryFinal)
			}
			if _, statErr := os.Stat(filepath.Join(fx.gameDir, "mods", "cancel-2.jar")); statErr != nil {
				t.Fatalf("重试后新版本文件应存在: %v", statErr)
			}
		})
	}
}

// TestContentTaskEventsReportLifecycle 验证任务状态变化通过
// `content.task.changed.v1` 载荷上报（queued → running/downloading → cancelled），
// 前端无需只靠轮询才能观察到进展。
func TestContentTaskEventsReportLifecycle(t *testing.T) {
	fx := newInstanceFixture(t, "1.21.1", "fabric")
	jar := fabricModJar(t, "ev", "Event Mod", "1.0.0", "A", "event")
	started := make(chan struct{})
	var once sync.Once
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/project/EVENT":
			writeJSONBody(t, w, map[string]any{"id": "EVENT", "project_type": "mod"})
		case "/project/EVENT/version":
			writeJSONBody(t, w, []modrinthVersion{{
				ID: "V_EVENT", ProjectID: "EVENT", Name: "Event Mod", VersionNumber: "1.0.0",
				Loaders: []string{"fabric"}, GameVersions: []string{"1.21.1"},
				DatePublished: time.Now(), Files: []modrinthFile{servedFile(server.URL, "event.jar", jar)},
			}})
		case "/files/event.jar":
			once.Do(func() { close(started) })
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	fx.service.apiBase = server.URL
	setTestHTTPClient(fx.service, server.Client())

	var mu sync.Mutex
	seen := make([]ContentTaskChangedPayload, 0, 8)
	originalSink := contentTaskEventSink
	contentTaskEventSink = func(payload ContentTaskChangedPayload) {
		mu.Lock()
		seen = append(seen, payload)
		mu.Unlock()
	}
	t.Cleanup(func() { contentTaskEventSink = originalSink })

	task, err := fx.service.StartInstallTask(installRequest(testInstanceID, KindMod, "EVENT"))
	if err != nil {
		t.Fatal(err)
	}
	// queued 必须同步先于后台 goroutine 启动发出：StartInstallTask 返回时
	// 观察到的事件序列首项必须就是 queued，而不是可能先跑的 running。
	mu.Lock()
	if len(seen) == 0 || seen[0].TaskID != task.TaskID || seen[0].Status != TaskStatusQueued || seen[0].Sequence <= 0 {
		mu.Unlock()
		t.Fatalf("首个事件必须是带正序号的 queued，实际 %+v", seen)
	}
	mu.Unlock()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("任务未进入下载")
	}
	if _, err := fx.service.CancelContentTask(task.TaskID); err != nil {
		t.Fatal(err)
	}
	final := waitTaskTerminal(t, fx.service, task.TaskID, 5*time.Second)
	if final.Status != TaskStatusCancelled {
		t.Fatalf("任务应被取消: %+v", final)
	}
	mu.Lock()
	defer mu.Unlock()
	statuses := map[string]bool{}
	phases := map[string]bool{}
	seenSequences := map[int64]bool{}
	var queuedSequence, runningSequence, cancelledSequence int64
	for _, event := range seen {
		if event.TaskID != task.TaskID || event.InstanceID != testInstanceID || event.ProjectID != "EVENT" {
			t.Fatalf("事件载荷缺少任务标识字段: %+v", event)
		}
		statuses[event.Status] = true
		phases[event.Phase] = true
		if event.Sequence <= 0 || seenSequences[event.Sequence] {
			t.Fatalf("事件序号必须为正且同一事件不重复: %+v", event)
		}
		seenSequences[event.Sequence] = true
		switch event.Status {
		case TaskStatusQueued:
			if queuedSequence == 0 {
				queuedSequence = event.Sequence
			}
		case TaskStatusRunning:
			if event.Error == "" {
				runningSequence = event.Sequence
			}
		case TaskStatusCancelled:
			cancelledSequence = event.Sequence
		}
	}
	if queuedSequence <= 0 || runningSequence <= queuedSequence || cancelledSequence <= runningSequence {
		t.Fatalf("事件单调序号应满足 queued < running < cancelled：queued=%d running=%d cancelled=%d events=%+v",
			queuedSequence, runningSequence, cancelledSequence, seen)
	}
	for _, status := range []string{TaskStatusQueued, TaskStatusRunning, TaskStatusCancelled} {
		if !statuses[status] {
			t.Fatalf("事件流缺少状态 %s：%+v", status, seen)
		}
	}
	if !phases[PhaseDownloading] {
		t.Fatalf("事件流缺少 downloading 阶段：%+v", seen)
	}
}
