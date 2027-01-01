package runtime

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"testing"

	"example.com/ninevoxel/launcher/internal/database"
)

const zuluTestUUID = "f2caf8b1-ed9c-4405-9145-06f58c4fc129"

// requireCode 断言错误码，失败时打印可读原因。
func requireCode(t *testing.T, appErr *AppError, want string) {
	t.Helper()
	if appErr == nil {
		t.Fatalf("期望错误码 %s，但返回了 nil 错误", want)
	}
	if appErr.Code != want {
		t.Fatalf("错误码 = %s，期望 %s（提示：%s）", appErr.Code, want, appErr.Message)
	}
}

// roundTripFunc 把函数适配为 http.RoundTripper。
type roundTripFunc func(*http.Request) (*http.Response, error)

// RoundTrip 实现 http.RoundTripper。
func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

// runtimeTestClient 构造使用指定假 Transport 的 HTTP 客户端。
func runtimeTestClient(handler func(*http.Request) (*http.Response, error)) *http.Client {
	return &http.Client{Transport: roundTripFunc(handler)}
}

// runtimeTestSHA256 计算测试数据的规范小写 SHA-256。
func runtimeTestSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// runtimeTestZip 生成一个内存中的 zip，按 entries 的相对路径写入文本内容。
func runtimeTestZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	buffer := &bytes.Buffer{}
	writer := zip.NewWriter(buffer)
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatalf("写入测试 zip 条目 %s 失败: %v", name, err)
		}
		if _, err := file.Write([]byte(entries[name])); err != nil {
			t.Fatalf("写入测试 zip 内容 %s 失败: %v", name, err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("关闭测试 zip 失败: %v", err)
	}
	return buffer.Bytes()
}

// runtimeTestResponse 构造一个带响应体的假响应。
func runtimeTestResponse(req *http.Request, status int, body []byte) *http.Response {
	return &http.Response{
		StatusCode:    status,
		Status:        fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Header:        make(http.Header),
		Request:       req,
	}
}

// runtimeTestExecutableRel 返回当前平台测试归档中的 java 可执行文件相对路径。
func runtimeTestExecutableRel() string {
	if goruntime.GOOS == "windows" {
		return "bin/java.exe"
	}
	return "bin/java"
}

// runtimeTestFixture 是一次测试用的完整替身环境。
type runtimeTestFixture struct {
	t             *testing.T
	dataRoot      string
	events        []recordedRuntimeEvent
	oldDataRoot   func() (string, *AppError)
	oldDBProvider func(context.Context) (*sql.DB, error)
	oldProbeList  func() (RuntimeList, *AppError)
	oldProgress   func(taskID, state string, progress float64, errorCode string)
	oldClient     func() *http.Client
}

// newRuntimeTestFixture 建立临时数据根、临时数据库与假网络，并在清理时全部还原。
func newRuntimeTestFixture(t *testing.T, handler func(*http.Request) (*http.Response, error)) *runtimeTestFixture {
	t.Helper()
	root := t.TempDir()
	dataRoot := filepath.Join(root, "data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		t.Fatalf("创建临时数据根失败: %v", err)
	}
	fixture := &runtimeTestFixture{
		t:             t,
		dataRoot:      dataRoot,
		oldDataRoot:   runtimeDataRoot,
		oldDBProvider: runtimeDatabaseProvider,
		oldProbeList:  svc.localProbeList,
		oldProgress:   svc.progressSink,
		oldClient:     zuluHTTPClientFactory,
	}
	resetRuntimeDatabaseForTest(t)
	runtimeDataRoot = func() (string, *AppError) { return dataRoot, nil }
	dbPath := filepath.Join(root, "app.db")
	runtimeDatabaseProvider = func(ctx context.Context) (*sql.DB, error) {
		db, openErr := database.Open(dbPath)
		if openErr != nil {
			return nil, openErr
		}
		if _, migrateErr := database.Migrate(ctx, db); migrateErr != nil {
			_ = db.Close()
			return nil, migrateErr
		}
		return db, nil
	}
	svc.localProbeList = func() (RuntimeList, *AppError) { return RuntimeList{}, nil }
	svc.progressSink = func(taskID, state string, progress float64, errorCode string) {
		fixture.events = append(fixture.events, recordedRuntimeEvent{
			TaskID: taskID, State: state, Progress: progress, ErrorCode: errorCode,
		})
	}
	zuluHTTPClientFactory = func() *http.Client { return &http.Client{Transport: roundTripFunc(handler)} }
	t.Cleanup(func() {
		runtimeDataRoot = fixture.oldDataRoot
		runtimeDatabaseProvider = fixture.oldDBProvider
		svc.localProbeList = fixture.oldProbeList
		svc.progressSink = fixture.oldProgress
		zuluHTTPClientFactory = fixture.oldClient
		resetRuntimeDatabaseForTest(t)
	})
	return fixture
}

// runtimeDir 返回数据根下的 runtimes 目录。
func (f *runtimeTestFixture) runtimeDir() string {
	return filepath.Join(f.dataRoot, "runtimes")
}

// zuluTestHost 是一个可复用的假 Azul API/CDN，默认返回一个可安装的 Java 21 包。
type zuluTestHost struct {
	t           *testing.T
	archive     []byte
	checksum    string
	archiveHook func(*http.Request) (*http.Response, error)
	apiStatus   int

	mu           sync.Mutex
	listCalls    int
	archiveCalls int
}

func newZuluTestHost(t *testing.T, archive []byte) *zuluTestHost {
	t.Helper()
	return &zuluTestHost{t: t, archive: archive, checksum: runtimeTestSHA256(archive)}
}

func (h *zuluTestHost) roundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == zuluAPIHost && h.apiStatus != 0 {
		return runtimeTestResponse(req, h.apiStatus, nil), nil
	}
	switch {
	case req.URL.Hostname() == zuluAPIHost && req.URL.Path == "/metadata/v1/zulu/packages/":
		h.mu.Lock()
		h.listCalls++
		h.mu.Unlock()
		body, _ := json.Marshal([]map[string]any{{
			"package_uuid": zuluTestUUID,
			"name":         "zulu21.54.109-ca-jdk21.0.13.0.3-test.zip",
			"product":      "zulu",
			"java_version": []int{21, 0, 13, 0, 3},
		}})
		return runtimeTestResponse(req, http.StatusOK, body), nil
	case req.URL.Hostname() == zuluAPIHost && strings.HasPrefix(req.URL.Path, "/metadata/v1/zulu/packages/"):
		body, _ := json.Marshal(map[string]any{
			"package_uuid": zuluTestUUID,
			"name":         "zulu21.54.109-ca-jdk21.0.13.0.3-test.zip",
			"download_url": "https://cdn.azul.com/zulu/bin/zulu21.54.109-ca-jdk21.0.13.0.3-test.zip",
			"sha256_hash":  h.checksum,
			"size":         len(h.archive),
			"java_version": []int{21, 0, 13, 0, 3},
		})
		return runtimeTestResponse(req, http.StatusOK, body), nil
	case req.Method == http.MethodHead && req.URL.Hostname() == zuluCDNHost:
		response := runtimeTestResponse(req, http.StatusOK, nil)
		response.ContentLength = int64(len(h.archive))
		return response, nil
	case req.URL.Hostname() == zuluCDNHost:
		h.mu.Lock()
		h.archiveCalls++
		h.mu.Unlock()
		if h.archiveHook != nil {
			return h.archiveHook(req)
		}
		return runtimeTestResponse(req, http.StatusOK, h.archive), nil
	default:
		return runtimeTestResponse(req, http.StatusNotFound, nil), nil
	}
}

func (h *zuluTestHost) archiveCallCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.archiveCalls
}

func (h *zuluTestHost) apiCallCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listCalls
}

// requireZuluTestPlatform 在当前平台不受 Zulu 支持时跳过测试。
func requireZuluTestPlatform(t *testing.T) {
	t.Helper()
	if _, _, ok := zuluPlatformInfo(goruntime.GOOS, goruntime.GOARCH, 21); !ok {
		t.Skipf("当前平台 %s/%s 不受 Zulu 来源支持，跳过", goruntime.GOOS, goruntime.GOARCH)
	}
}

// TestInstallRuntimeFromSourceZuluSucceeds 验证 Zulu 安装完整流程、落库字段与幂等性。
func TestInstallRuntimeFromSourceZuluSucceeds(t *testing.T) {
	requireZuluTestPlatform(t)
	executableRel := runtimeTestExecutableRel()
	archive := runtimeTestZip(t, map[string]string{
		"zulu-21/" + executableRel: "java",
		"zulu-21/lib/modules":      "modules",
		"zulu-21/release":          "release notes",
	})
	host := newZuluTestHost(t, archive)
	fixture := newRuntimeTestFixture(t, host.roundTrip)

	accepted, appErr := svc.InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	if appErr != nil {
		t.Fatalf("安装 Zulu Runtime 失败: %v", appErr)
	}
	_, arch, ok := zuluPlatformInfo(goruntime.GOOS, goruntime.GOARCH, 21)
	if !ok {
		t.Fatal("当前平台应当支持 Zulu")
	}
	wantID, idErr := sourceRuntimeID(zuluComponentKey, &JavaRelease{Major: 21, FullVersion: "21.0.13.0.3", Arch: arch})
	if idErr != nil {
		t.Fatal(idErr)
	}
	if accepted.State != runtimeEventStateCompleted || accepted.Duplicate {
		t.Errorf("安装结果异常: %+v", accepted)
	}
	if accepted.TaskID != runtimeEventTaskPrefix+wantID {
		t.Errorf("任务 id = %q，期望 %q", accepted.TaskID, runtimeEventTaskPrefix+wantID)
	}
	executable := filepath.Join(fixture.runtimeDir(), wantID, filepath.FromSlash(executableRel))
	if _, statErr := os.Stat(executable); statErr != nil {
		t.Fatalf("安装后找不到可执行文件 %s: %v", executable, statErr)
	}
	rows, rowsErr := svc.installedRuntimeRows(context.Background())
	if rowsErr != nil || len(rows) != 1 {
		t.Fatalf("已安装 Runtime 行数异常: rows=%d err=%v", len(rows), rowsErr)
	}
	row := rows[0]
	if row.SourceName != sourceNameZulu || row.Vendor != VendorZulu || row.Arch != arch {
		t.Errorf("来源字段异常: source=%q vendor=%q arch=%q", row.SourceName, row.Vendor, row.Arch)
	}
	if row.FullVersion != "21.0.13.0.3" || row.SHA256 != runtimeTestSHA256(archive) || row.SHA1 != "" {
		t.Errorf("版本/校验字段异常: %+v", row)
	}
	if len(fixture.events) == 0 || fixture.events[len(fixture.events)-1].State != runtimeEventStateCompleted {
		t.Errorf("应产生以 completed 结束的进度事件: %+v", fixture.events)
	}
	archiveCalls := host.archiveCallCount()
	again, appErr := svc.InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	if appErr != nil || !again.Duplicate {
		t.Fatalf("重复安装应幂等成功，实际 accepted=%+v err=%v", again, appErr)
	}
	if host.archiveCallCount() != archiveCalls {
		t.Errorf("重复安装不应重新下载归档")
	}
}

// TestInstallRuntimeFromSourceRejectsChecksumMismatch 验证 SHA-256 不匹配时拒绝落盘并清理。
func TestInstallRuntimeFromSourceRejectsChecksumMismatch(t *testing.T) {
	requireZuluTestPlatform(t)
	archive := runtimeTestZip(t, map[string]string{"zulu-21/" + runtimeTestExecutableRel(): "java"})
	host := newZuluTestHost(t, archive)
	host.checksum = strings.Repeat("b", 64)
	fixture := newRuntimeTestFixture(t, host.roundTrip)

	_, appErr := svc.InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
	requireCode(t, appErr, ErrorCodeRuntimeInstall)
	if appErr.Retryable {
		t.Error("校验失败不应标记为可重试")
	}
	if rows, rowsErr := svc.installedRuntimeRows(context.Background()); rowsErr != nil || len(rows) != 0 {
		t.Errorf("校验失败后不应落库: rows=%d err=%v", len(rows), rowsErr)
	}
	if entries, err := os.ReadDir(fixture.runtimeDir()); err == nil {
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), runtimeStagingPrefix) {
				t.Errorf("staging 未清理: %s", entry.Name())
			}
		}
	}
}

// TestInstallRuntimeFromSourceRejectsBadTopLevelAndMissingExecutable 验证归档结构检查。
func TestInstallRuntimeFromSourceRejectsBadTopLevelAndMissingExecutable(t *testing.T) {
	requireZuluTestPlatform(t)
	cases := []struct {
		name    string
		entries map[string]string
	}{
		{
			name: "多个顶层条目",
			entries: map[string]string{
				"zulu-21/" + runtimeTestExecutableRel(): "java",
				"extra/readme.txt":                      "hello",
			},
		},
		{
			name:    "缺少可执行文件",
			entries: map[string]string{"zulu-21/lib/modules": "modules"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			host := newZuluTestHost(t, runtimeTestZip(t, tc.entries))
			newRuntimeTestFixture(t, host.roundTrip)
			_, appErr := svc.InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true})
			requireCode(t, appErr, ErrorCodeRuntimeUnpack)
		})
	}
}

// TestInstallRuntimeFromSourceRejectsLicense 验证未接受许可时拒绝且不发请求。
func TestInstallRuntimeFromSourceRejectsLicense(t *testing.T) {
	archive := runtimeTestZip(t, map[string]string{"zulu-21/" + runtimeTestExecutableRel(): "java"})
	host := newZuluTestHost(t, archive)
	newRuntimeTestFixture(t, host.roundTrip)
	_, appErr := svc.InstallRuntimeFromSource(InstallRuntimeSourceRequest{MajorVersion: 21})
	requireCode(t, appErr, ErrorCodeRuntimeInstall)
	if appErr.Message != messageRuntimeLicenseRequired {
		t.Errorf("提示文案 = %q，期望 %q", appErr.Message, messageRuntimeLicenseRequired)
	}
	if host.apiCallCount() != 0 {
		t.Errorf("未接受许可时不应发起 API 请求，实际 %d 次", host.apiCallCount())
	}
}

// TestSourceRuntimeIDUsesArtifactArch 验证 Windows ARM64 的 x64 回退产物按 x64 生成 ID。
func TestSourceRuntimeIDUsesArtifactArch(t *testing.T) {
	id, appErr := sourceRuntimeID(zuluComponentKey, &JavaRelease{Major: 8, FullVersion: "8.0.482+5", Arch: ArchX64})
	if appErr != nil {
		t.Fatal(appErr)
	}
	want := "zulu-" + currentPlatformName() + "-" + ArchX64 + "-8.0.482"
	if id != want {
		t.Fatalf("runtimeId = %q，期望 %q", id, want)
	}
}

// TestSourceVersionTokenAndArchiveFileName 验证版本段与归档文件名解析。
func TestSourceVersionTokenAndArchiveFileName(t *testing.T) {
	if got := sourceVersionToken("21.0.13+9-LTS"); got != "21.0.13" {
		t.Fatalf("sourceVersionToken = %q", got)
	}
	name, appErr := sourceArchiveFileName("https://cdn.azul.com/zulu/bin/zulu21.0.13%2B9.zip?x=1")
	if appErr != nil || name != "zulu21.0.13+9.zip" {
		t.Fatalf("sourceArchiveFileName = %q (%v)", name, appErr)
	}
	if _, appErr := sourceArchiveFileName("https://cdn.azul.com/"); appErr == nil {
		t.Fatal("缺少文件名时应拒绝")
	}
}

// TestRuntimeDownloadRequestHasNoVendorField 验证安装请求不再携带发行版选择。
func TestRuntimeDownloadRequestHasNoVendorField(t *testing.T) {
	req := InstallRuntimeSourceRequest{MajorVersion: 21, AcceptLicense: true}
	raw, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "vendor") {
		t.Fatalf("安装请求不应再包含 vendor 字段: %s", raw)
	}
}

// TestLegacyAdoptiumRuntimeRecordRemainsListed 验证只移除下载通道，不会隐藏或删除
// 用户此前已经安装的 Temurin/Adoptium 运行时。
func TestLegacyAdoptiumRuntimeRecordRemainsListed(t *testing.T) {
	fixture := newRuntimeTestFixture(t, func(req *http.Request) (*http.Response, error) {
		return runtimeTestResponse(req, http.StatusNotFound, nil), nil
	})
	legacyID := "adoptium-" + currentPlatformName() + "-" + currentArch() + "-17.0.9"
	legacyDir := filepath.Join(fixture.runtimeDir(), legacyID)
	if err := os.MkdirAll(filepath.Join(legacyDir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacyDir, filepath.FromSlash(runtimeTestExecutableRel())), []byte("java"), 0o644); err != nil {
		t.Fatal(err)
	}
	if appErr := svc.saveRuntime(context.Background(), runtimeRow{
		ID: legacyID, Kind: SourceDownloaded, MajorVersion: 17, FullVersion: "17.0.9",
		Platform: currentPlatformName(), Arch: currentArch(), Bitness: bitnessValue(currentBitness()),
		Vendor: VendorOpenJDK, SHA256: strings.Repeat("e", 64), SourceName: "adoptium",
		LocalRelPath: "runtimes/" + legacyID, VerifiedAtMs: 1, CreatedAtMs: 1,
		LatestCheckedAtMs: 1, LatestFullVersion: "17.0.9",
	}); appErr != nil {
		t.Fatal(appErr)
	}
	list, appErr := (&RuntimeService{svc: svc}).ListRuntimes()
	if appErr != nil {
		t.Fatal(appErr)
	}
	found := false
	for _, item := range list.Items {
		if item.RuntimeID == legacyID {
			found = true
			if item.Kind != SourceDownloaded || item.Source != SourceDownloaded {
				t.Errorf("历史运行时条目异常: %+v", item)
			}
		}
	}
	if !found {
		t.Fatalf("历史 Adoptium 运行时不应被移除出列表: %+v", list.Items)
	}
}
