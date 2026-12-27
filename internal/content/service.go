package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"example.com/ninevoxel/launcher/internal/artifact"
	"example.com/ninevoxel/launcher/internal/httpclient"
	"example.com/ninevoxel/launcher/internal/launch"
	"example.com/ninevoxel/launcher/internal/platform"
)

const (
	contentIndexSchemaVersion = 1
	contentIndexFileName      = "content-index.json"
	contentTrashDirName       = ".nv-content-trash"
	maxIndexBytes             = 4 << 20
	maxInstanceManifestBytes  = 1 << 20
	contentAPITimeout         = 25 * time.Second
	contentDownloadTimeout    = 15 * time.Minute
)

// Service 提供实例内容管理、Modrinth 搜索与安装。
//
// 所有对外暴露的方法都可以被 Wails 绑定直接调用；测试通过 newService
// 注入临时数据根、假 API 地址或自定义 HTTP 客户端，避免访问真实网络。
type Service struct {
	// mu 串行化内容目录与索引的写操作；搜索和扫描不持有它，避免网络阻塞界面。
	mu      sync.Mutex
	root    string
	apiBase string
	// clientMu 保护惰性 HTTP 客户端初始化；Wails 可并发调用同一服务。
	clientMu  sync.Mutex
	client    *http.Client
	now       func() time.Time
	userAgent string
	// apiTimeout 只用于测试缩短单次 Modrinth API 请求超时；<=0 时用默认值。
	apiTimeout time.Duration

	// allowHTTP 只由测试/开发注入打开；生产默认只允许 HTTPS 下载。
	allowHTTP bool

	// 实例级锁：writeLocks 保护同一实例的内容写入；gates 串行化同一实例的
	// 安装任务（下载不持有 writeLocks，允许其他实例并行下载）。
	writeLocks *keyedMutexSet
	gates      *keyedMutexSet

	// 内容安装任务（可观察、取消、重试）。
	tasksMu     sync.Mutex
	tasks       map[string]*ContentTask
	taskOrder   []string
	taskCancels map[string]context.CancelFunc
	taskDone    map[string]chan struct{}
	taskSeq     uint64
	// taskEventSeq 是任务状态事件的全局单调序号（受 tasksMu 保护）。
	taskEventSeq int64
	// taskWG 跟踪后台内容任务，退出时等待它们响应取消并完成清理。
	taskWG sync.WaitGroup
	// closing 为 true 后不再接受新任务。
	closing bool

	// 搜索网络缓存与取消控制。
	searchMu     sync.Mutex
	searchCache  map[string]searchCacheEntry
	searchCancel map[string]context.CancelFunc

	// 本地 JAR 元数据与哈希缓存（按路径+mtime+size）。
	scanMu    sync.Mutex
	scanCache map[string]scanMetadata
	// identified 缓存 SHA-512 → Modrinth 版本（本地导入识别结果）。
	identified map[string]identifiedVersion
}

// searchCacheEntry 是一次搜索结果缓存与生成时间。
type searchCacheEntry struct {
	Result   SearchResult
	CachedAt time.Time
}

// scanMetadata 是本地 JAR 解析缓存项。
type scanMetadata struct {
	ModTimeMs int64
	Size      int64
	Meta      modMetadata
	SHA512    string
	HashErr   error
}

// identifiedVersion 是由 SHA-512 识别出的 Modrinth 版本元数据。
type identifiedVersion struct {
	ProjectID     string
	VersionID     string
	Name          string
	VersionNumber string
	Loaders       []string
	GameVersions  []string
}

// keyedMutexSet 是按字符串键互斥的进程内锁表。
type keyedMutexSet struct {
	mu    sync.Mutex
	locks map[string]*keyedMutexEntry
}

type keyedMutexEntry struct {
	mu   sync.Mutex
	refs int
}

func newKeyedMutexSet() *keyedMutexSet {
	return &keyedMutexSet{locks: map[string]*keyedMutexEntry{}}
}

func (k *keyedMutexSet) lock(key string) func() {
	k.mu.Lock()
	if k.locks == nil {
		k.locks = map[string]*keyedMutexEntry{}
	}
	entry, ok := k.locks[key]
	if !ok {
		entry = &keyedMutexEntry{}
		k.locks[key] = entry
	}
	entry.refs++
	k.mu.Unlock()
	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		k.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(k.locks, key)
		}
		k.mu.Unlock()
	}
}

func (s *Service) ensureRuntimeStateLocked() {
	if s.writeLocks == nil {
		s.writeLocks = newKeyedMutexSet()
	}
	if s.gates == nil {
		s.gates = newKeyedMutexSet()
	}
	if s.tasks == nil {
		s.tasks = map[string]*ContentTask{}
	}
	if s.taskCancels == nil {
		s.taskCancels = map[string]context.CancelFunc{}
	}
	if s.taskDone == nil {
		s.taskDone = map[string]chan struct{}{}
	}
	if s.searchCache == nil {
		s.searchCache = map[string]searchCacheEntry{}
	}
	if s.searchCancel == nil {
		s.searchCancel = map[string]context.CancelFunc{}
	}
	if s.scanCache == nil {
		s.scanCache = map[string]scanMetadata{}
	}
	if s.identified == nil {
		s.identified = map[string]identifiedVersion{}
	}
}

// lockInstanceWrite 获取实例级写锁，并在持锁后再次检查实例可写状态。
func (s *Service) lockInstanceWrite(instanceID string) (func(), error) {
	s.mu.Lock()
	s.ensureRuntimeStateLocked()
	locks := s.writeLocks
	s.mu.Unlock()
	unlock := locks.lock(instanceID)
	if err := CheckInstanceMutable(instanceID); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// instanceActivity 抽成变量便于测试注入「运行中」状态。
var instanceActivity = launch.InstanceActiveState

// CheckInstanceMutable 检查实例是否允许写入；运行或正在启动/退出时拒绝。
func CheckInstanceMutable(instanceID string) error {
	if _, active := instanceActivity(instanceID); active {
		return errors.New("实例正在运行，退出游戏后才能修改内容。")
	}
	return nil
}

// newService 构造可注入依赖的服务，供测试与装配使用。
func newService(root, apiBase string, client *http.Client) *Service {
	s := &Service{root: root, apiBase: apiBase, client: client, now: time.Now}
	s.ensureRuntimeStateLocked()
	return s
}

// dataRoot 返回实例所在的数据根；测试注入 root 后不访问平台目录。
func (s *Service) dataRoot() (string, error) {
	if s.root != "" {
		return s.root, nil
	}
	root, appErr := artifact.DataRoot()
	if appErr != nil {
		return "", errors.New("无法访问启动器数据目录")
	}
	return root, nil
}

func (s *Service) apiBaseURL() string {
	base := strings.TrimRight(strings.TrimSpace(s.apiBase), "/")
	if base == "" {
		base = defaultAPIBase
	}
	return base
}

func (s *Service) currentTime() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *Service) requestUserAgent() string {
	if ua := strings.TrimSpace(s.userAgent); ua != "" {
		return ua
	}
	// Modrinth 要求客户端提供可识别的 User-Agent；桌面启动器使用自身名称。
	return "NineVoxelLauncher/0.1.0 (desktop launcher; Modrinth API client)"
}

func (s *Service) httpClient() *http.Client {
	s.clientMu.Lock()
	defer s.clientMu.Unlock()
	if s.client != nil {
		return s.client
	}
	transport := httpclient.UseHTTP11(http.DefaultTransport.(*http.Transport).Clone())
	transport.Proxy = platform.ProxyFunc()
	s.client = &http.Client{Transport: transport}
	return s.client
}

// instancePaths 汇总一个实例的受控路径；这些路径只在后端内部流转。
type instancePaths struct {
	Root        string
	InstanceDir string
	GameDir     string
	IndexFile   string
	Meta        instanceMeta
	Ref         InstanceRef
}

func validateInstanceID(id string) bool {
	if len(id) != 37 || !strings.HasPrefix(id, "inst-") {
		return false
	}
	for _, char := range id[5:] {
		if (char < '0' || char > '9') && (char < 'a' || char > 'f') {
			return false
		}
	}
	return true
}

// resolveInstance 校验实例 ID、清单与目录边界，拒绝符号链接与越界路径。
func (s *Service) resolveInstance(instanceID string) (instancePaths, error) {
	if !validateInstanceID(instanceID) {
		return instancePaths{}, errors.New("实例标识无效")
	}
	root, err := s.dataRoot()
	if err != nil {
		return instancePaths{}, err
	}
	instanceDir, err := managedPath(root, "instances/"+instanceID)
	if err != nil {
		return instancePaths{}, err
	}
	gameDir, err := managedPath(root, "instances/"+instanceID+"/.minecraft")
	if err != nil {
		return instancePaths{}, err
	}
	raw, readErr := os.ReadFile(filepath.Join(instanceDir, "instance.json"))
	if readErr != nil {
		if errors.Is(readErr, fs.ErrNotExist) {
			return instancePaths{}, errors.New("实例不存在或已被移除")
		}
		return instancePaths{}, errors.New("无法读取实例清单")
	}
	if len(raw) == 0 || len(raw) > maxInstanceManifestBytes {
		return instancePaths{}, errors.New("实例清单大小异常")
	}
	var meta instanceMeta
	if unmarshalErr := json.Unmarshal(raw, &meta); unmarshalErr != nil {
		return instancePaths{}, errors.New("实例清单格式损坏")
	}
	if meta.SchemaVersion != 0 && meta.SchemaVersion != 1 {
		return instancePaths{}, errors.New("实例清单版本不受支持")
	}
	if meta.ID != instanceID {
		return instancePaths{}, errors.New("实例清单标识不匹配")
	}
	if strings.TrimSpace(meta.MCVersion) == "" {
		return instancePaths{}, errors.New("实例缺少 Minecraft 版本信息")
	}
	if strings.TrimSpace(meta.Loader) == "" {
		meta.Loader = "vanilla"
	}
	meta.Loader = strings.ToLower(strings.TrimSpace(meta.Loader))
	if info, statErr := os.Stat(gameDir); statErr != nil || !info.IsDir() {
		return instancePaths{}, errors.New("实例游戏目录不存在")
	}
	ref := InstanceRef{
		ID:            meta.ID,
		Name:          meta.Name,
		MCVersion:     strings.TrimSpace(meta.MCVersion),
		Loader:        meta.Loader,
		LoaderVersion: strings.TrimSpace(meta.LoaderVersion),
	}
	return instancePaths{
		Root:        root,
		InstanceDir: instanceDir,
		GameDir:     gameDir,
		IndexFile:   filepath.Join(instanceDir, contentIndexFileName),
		Meta:        meta,
		Ref:         ref,
	}, nil
}

// managedPath 类似 internal/instance 的边界检查：从数据根逐级拒绝符号链接。
func managedPath(root, relative string) (string, error) {
	normalized, pathErr := artifact.ValidateRelativePath(relative)
	if pathErr != nil {
		return "", errors.New("实例路径无效")
	}
	candidate := root
	for _, part := range strings.Split(normalized, "/") {
		candidate = filepath.Join(candidate, part)
		info, err := os.Lstat(candidate)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("实例目录不允许符号链接")
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", errors.New("无法访问实例目录")
		}
	}
	return candidate, nil
}

func newContentIndex() contentIndex {
	return contentIndex{SchemaVersion: contentIndexSchemaVersion, Files: map[string]indexedFile{}}
}

func (idx contentIndex) clone() contentIndex {
	next := newContentIndex()
	for key, record := range idx.Files {
		next.Files[key] = record
	}
	return next
}

// readContentIndex 读取实例级索引；文件不存在时返回空索引而不是错误。
func readContentIndex(path string) (contentIndex, error) {
	idx := newContentIndex()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return idx, nil
		}
		return idx, errors.New("无法读取实例内容索引")
	}
	if len(raw) == 0 {
		return idx, nil
	}
	if len(raw) > maxIndexBytes {
		return idx, errors.New("实例内容索引过大")
	}
	if unmarshalErr := json.Unmarshal(raw, &idx); unmarshalErr != nil {
		return idx, errors.New("实例内容索引格式损坏")
	}
	if idx.SchemaVersion == 0 {
		idx.SchemaVersion = contentIndexSchemaVersion
	}
	if idx.SchemaVersion != contentIndexSchemaVersion {
		return idx, errors.New("实例内容索引版本不受支持")
	}
	if idx.Files == nil {
		idx.Files = map[string]indexedFile{}
	}
	return idx, nil
}

// writeContentIndex 以同目录临时文件 + 原子重命名写入索引。
func writeContentIndex(path string, idx contentIndex) error {
	idx.SchemaVersion = contentIndexSchemaVersion
	if idx.Files == nil {
		idx.Files = map[string]indexedFile{}
	}
	encoded, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return errors.New("无法编码实例内容索引")
	}
	if err := writeFileAtomic(path, append(encoded, '\n'), 0o644); err != nil {
		return errors.New("无法保存实例内容索引")
	}
	return nil
}

// writeFileAtomic 在目标同目录创建临时文件、落盘并重命名替换。
func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempName := temp.Name()
	cleanup := func() {
		_ = temp.Close()
		_ = os.Remove(tempName)
	}
	if _, err := temp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := temp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := temp.Close(); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	_ = os.Chmod(tempName, perm)
	if err := os.Rename(tempName, path); err != nil {
		_ = os.Remove(tempName)
		return err
	}
	return nil
}

// indexKey 是索引的稳定键：类别 + 逻辑文件名（不含 .disabled 后缀）。
func indexKey(kind, fileName string) string {
	return kind + ":" + fileName
}

// validLogicalName 拒绝目录分隔符、空名与穿越片段。
func validLogicalName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) {
		return false
	}
	return filepath.Base(name) == name
}

// safeFileName 把 Modrinth 元数据中的文件名收敛为当前平台可用的单段文件名。
func safeFileName(name string) string {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if index := strings.LastIndex(name, "/"); index >= 0 {
		name = name[index+1:]
	}
	if name == "" || name == "." || name == ".." {
		return ""
	}
	replacer := strings.NewReplacer("<", "_", ">", "_", ":", "_", `"`, "_", "|", "_", "?", "_", "*", "_", "\x00", "_")
	name = replacer.Replace(name)
	name = strings.TrimRight(name, " .")
	if name == "" || len(name) > 180 {
		return ""
	}
	reserved := []string{"CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9", "LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9"}
	stem := strings.ToUpper(strings.TrimSuffix(name, filepath.Ext(name)))
	for _, keyword := range reserved {
		if stem == keyword {
			name = "_" + name
			break
		}
	}
	return name
}

// uniqueFileName 在已存在的路径中为文件名追加 -2、-3 等序号。
func uniqueFileName(dir, desired string) string {
	candidate := desired
	if _, err := os.Lstat(filepath.Join(dir, candidate)); errors.Is(err, fs.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(desired)
	stem := strings.TrimSuffix(desired, ext)
	for i := 2; i < 10000; i++ {
		candidate = fmt.Sprintf("%s-%d%s", stem, i, ext)
		if _, err := os.Lstat(filepath.Join(dir, candidate)); errors.Is(err, fs.ErrNotExist) {
			return candidate
		}
	}
	return fmt.Sprintf("%s-%d%s", stem, time.Now().UnixNano(), ext)
}

// fileSize 返回路径的大小（目录为 0）。
func fileSize(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil {
		return 0
	}
	if info.IsDir() {
		return 0
	}
	return info.Size()
}
