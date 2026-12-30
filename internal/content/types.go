package content

import "time"

// 内容类别常量，与前端类型和 Modrinth project_type 对应。
const (
	KindMod          = "mod"
	KindShader       = "shader"
	KindResourcePack = "resourcepack"
)

// 内容来源标识。
const (
	SourceLocal     = "local"
	SourceModrinth  = "modrinth"
	defaultAPIBase  = "https://api.modrinth.com/v2"
	maxContentBytes = int64(1 << 30)
)

// 内容来源细分：区分启动器安装、手动导入与未识别文件。
const (
	OriginLauncher     = "launcher"
	OriginImported     = "imported"
	OriginUnrecognized = "unrecognized"
)

// 内容文件状态：与索引和磁盘对账结果对应。
const (
	StatusOK           = "ok"
	StatusModified     = "modified"
	StatusDamaged      = "damaged"
	StatusUnrecognized = "unrecognized"
)

// InstanceRef 是内容管理所需的实例摘要，不含本机绝对路径。
type InstanceRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	MCVersion     string `json:"mcVersion"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
}

// ContentItem 描述实例中的一个本地内容文件或目录。
type ContentItem struct {
	// ID 在同一实例同一类别内稳定标识一个内容；当前直接使用逻辑文件名。
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	FileName    string `json:"fileName"`
	Enabled     bool   `json:"enabled"`
	SizeBytes   int64  `json:"sizeBytes"`
	Source      string `json:"source"`
	ProjectID   string `json:"projectId,omitempty"`
	VersionID   string `json:"versionId,omitempty"`
	Version     string `json:"version,omitempty"`
	Author      string `json:"author,omitempty"`
	Description string `json:"description,omitempty"`
	Priority    int    `json:"priority,omitempty"`
	// Valid 仅对光影包有意义：目录内/压缩包内是否包含 shaders/。
	Valid bool `json:"valid,omitempty"`
	// Origin 区分启动器安装 / 本地导入 / 未识别。
	Origin string `json:"origin,omitempty"`
	// Status 是索引与磁盘对账后的状态（ok / modified / damaged / unrecognized）。
	Status string `json:"status,omitempty"`
	// SHA512 是磁盘文件的当前哈希（仅在扫描/对账计算过时填写）。
	SHA512 string `json:"sha512,omitempty"`
}

// InstanceContent 汇总某个实例的三类本地内容。
type InstanceContent struct {
	Instance      InstanceRef   `json:"instance"`
	Mods          []ContentItem `json:"mods"`
	Shaders       []ContentItem `json:"shaders"`
	ResourcePacks []ContentItem `json:"resourcePacks"`
	TrashCount    int           `json:"trashCount"`
	// TrashBytes 是内容回收站占用的字节数。
	TrashBytes int64 `json:"trashBytes"`
	// IndexProblems 是本次对账发现并已修正/报告的索引问题说明。
	IndexProblems []string `json:"indexProblems,omitempty"`
}

// InstanceRequest 携带实例 ID。
type InstanceRequest struct {
	InstanceID string `json:"instanceId"`
}

// SetContentEnabledRequest 启用或停用一项内容。
type SetContentEnabledRequest struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	FileName   string `json:"fileName"`
	Enabled    bool   `json:"enabled"`
}

// RemoveContentRequest 把一项内容移入实例回收目录。
type RemoveContentRequest struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	FileName   string `json:"fileName"`
}

// MoveContentRequest 调整资源包优先级；Direction 为 up 或 down。
type MoveContentRequest struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	FileName   string `json:"fileName"`
	Direction  string `json:"direction"`
}

// SearchRequest 是 Modrinth 项目搜索参数。
type SearchRequest struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	Query      string `json:"query"`
	Category   string `json:"category"`
	Sort       string `json:"sort"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

// ProjectHit 是 Modrinth 搜索命中的前端视图。
type ProjectHit struct {
	ProjectID   string   `json:"projectId"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	ProjectType string   `json:"projectType"`
	IconURL     string   `json:"iconUrl,omitempty"`
	Downloads   int64    `json:"downloads"`
	Follows     int64    `json:"follows"`
	Categories  []string `json:"categories"`
	Loaders     []string `json:"loaders"`
	Versions    []string `json:"versions"`
	Installed   bool     `json:"installed"`
	Compatible  bool     `json:"compatible"`
	// CompatibilityNote 说明不可安装的原因；可安装时为空。
	CompatibilityNote string `json:"compatibilityNote,omitempty"`
}

// SearchResult 是分页搜索的结果。
type SearchResult struct {
	Hits      []ProjectHit `json:"hits"`
	TotalHits int          `json:"totalHits"`
	Offset    int          `json:"offset"`
	Limit     int          `json:"limit"`
	// Cached 表示结果来自网络缓存；CachedAtMs 是缓存生成时间。
	Cached     bool  `json:"cached,omitempty"`
	CachedAtMs int64 `json:"cachedAtMs,omitempty"`
}

// InstallRequest 安装一个 Modrinth 项目；VersionID 为空时选择最新兼容版本。
type InstallRequest struct {
	InstanceID string `json:"instanceId"`
	Kind       string `json:"kind"`
	ProjectID  string `json:"projectId"`
	VersionID  string `json:"versionId"`
	// PlanOnly 为 true 时只返回依赖计划，不下载、不写入。
	PlanOnly bool `json:"planOnly,omitempty"`
}

// DependencyItem 是依赖计划中的一个项目-版本条目。
type DependencyItem struct {
	ProjectID      string `json:"projectId"`
	VersionID      string `json:"versionId"`
	VersionNumber  string `json:"versionNumber,omitempty"`
	FileName       string `json:"fileName,omitempty"`
	SizeBytes      int64  `json:"sizeBytes,omitempty"`
	SHA512         string `json:"sha512,omitempty"`
	DependencyType string `json:"dependencyType,omitempty"`
	// Reason 说明 keep/replace/optional 的判定依据。
	Reason   string `json:"reason,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// DependencyConflict 描述两个依赖要求之间的冲突。
type DependencyConflict struct {
	ProjectID         string `json:"projectId"`
	ExistingVersionID string `json:"existingVersionId,omitempty"`
	RequiredVersionID string `json:"requiredVersionId"`
	Reason            string `json:"reason"`
}

// DependencyPlan 是一次安装的依赖解析计划。
type DependencyPlan struct {
	Install  []DependencyItem     `json:"install"`
	Keep     []DependencyItem     `json:"keep"`
	Replace  []DependencyItem     `json:"replace"`
	Optional []DependencyItem     `json:"optional"`
	Conflict []DependencyConflict `json:"conflict,omitempty"`
	// RootTitle 是根项目标题，仅供后端任务展示使用，不序列化给前端。
	RootTitle string `json:"-"`
}

// ContentTask 是可观察、可取消、可重试的内容安装任务。
type ContentTask struct {
	TaskID     string `json:"taskId"`
	InstanceID string `json:"instanceId"`
	ProjectID  string `json:"projectId"`
	// ProjectTitle 是 Modrinth 项目标题，仅用于界面展示；解析成功后写入。
	ProjectTitle string         `json:"projectTitle,omitempty"`
	Kind         string         `json:"kind"`
	VersionID    string         `json:"versionId,omitempty"`
	Phase        string         `json:"phase"`
	Current      int            `json:"current"`
	Total        int            `json:"total"`
	Status       string         `json:"status"`
	Error        string         `json:"error,omitempty"`
	Result       *InstallResult `json:"result,omitempty"`
	Attempt      int            `json:"attempt"`
	CreatedAtMs  int64          `json:"createdAtMs"`
	UpdatedAtMs  int64          `json:"updatedAtMs"`
	// Sequence 是同一任务事件/快照的单调序号：每次状态变化递增。
	// 前端据此忽略迟到的旧事件或旧快照，避免 queued 覆盖 running/终态。
	Sequence int64          `json:"sequence"`
	Request  InstallRequest `json:"-"`
}

// ContentTrashItem 是内容回收站中的一项（与实例回收站无关）。
type ContentTrashItem struct {
	TrashID          string `json:"trashId"`
	Kind             string `json:"kind"`
	OriginalFileName string `json:"originalFileName"`
	DeletedAtMs      int64  `json:"deletedAtMs"`
	SizeBytes        int64  `json:"sizeBytes"`
	Restorable       bool   `json:"restorable"`
	Error            string `json:"error,omitempty"`
}

// ContentTrashList 是内容回收站列表与占用统计。
type ContentTrashList struct {
	Items      []ContentTrashItem `json:"items"`
	TotalBytes int64              `json:"totalBytes"`
}

// RestoreContentRequest 从内容回收站恢复一项内容。
type RestoreContentRequest struct {
	InstanceID string `json:"instanceId"`
	TrashID    string `json:"trashId"`
}

// DeleteTrashContentRequest 永久删除内容回收站中的一项。
type DeleteTrashContentRequest struct {
	InstanceID string `json:"instanceId"`
	TrashID    string `json:"trashId"`
}

// InstalledFile 描述本次安装落盘的单个文件。
type InstalledFile struct {
	ProjectID     string `json:"projectId"`
	VersionID     string `json:"versionId"`
	Name          string `json:"name"`
	VersionNumber string `json:"versionNumber"`
	FileName      string `json:"fileName"`
	SizeBytes     int64  `json:"sizeBytes"`
	// Required 为 true 表示这是自动安装的必需依赖。
	Required bool `json:"required"`
}

// InstallResult 汇总一次安装（含自动依赖）。
type InstallResult struct {
	Files   []InstalledFile `json:"files"`
	Message string          `json:"message"`
}

// indexedFile 是实例目录内 content-index.json 的记录，用于识别由启动器
// 从 Modrinth 安装的文件并支持后续更新/替换。它不参与游戏运行。
type indexedFile struct {
	Kind          string `json:"kind"`
	FileName      string `json:"fileName"`
	ProjectID     string `json:"projectId"`
	VersionID     string `json:"versionId"`
	Name          string `json:"name,omitempty"`
	VersionNumber string `json:"versionNumber,omitempty"`
	SHA512        string `json:"sha512,omitempty"`
	SizeBytes     int64  `json:"sizeBytes,omitempty"`
	InstalledAtMS int64  `json:"installedAtMs"`
	// Origin 为 launcher / imported；Loaders/GameVersions 用于版本满足判定。
	Origin       string   `json:"origin,omitempty"`
	Loaders      []string `json:"loaders,omitempty"`
	GameVersions []string `json:"gameVersions,omitempty"`
}

// contentIndex 是实例级内容索引文档。
type contentIndex struct {
	SchemaVersion int                    `json:"schemaVersion"`
	Files         map[string]indexedFile `json:"files"`
}

// instanceMeta 是 instance.json 中本包需要的最小字段集合。
type instanceMeta struct {
	SchemaVersion int    `json:"schemaVersion"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	MCVersion     string `json:"mcVersion"`
	Loader        string `json:"loader"`
	LoaderVersion string `json:"loaderVersion"`
}

// modMetadata 从模组 JAR 内解析出的展示信息。
type modMetadata struct {
	ID          string
	Name        string
	Version     string
	Authors     string
	Description string
}

// packMetadata 从资源包 pack.mcmeta 解析出的信息。
type packMetadata struct {
	Name        string
	Description string
}

// modrinth 搜索响应与项目命中结构，仅保留本包用到的字段。
type modrinthSearchResponse struct {
	Hits      []modrinthSearchHit `json:"hits"`
	Offset    int                 `json:"offset"`
	Limit     int                 `json:"limit"`
	TotalHits int                 `json:"total_hits"`
}

type modrinthSearchHit struct {
	ProjectID   string   `json:"project_id"`
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	ProjectType string   `json:"project_type"`
	IconURL     string   `json:"icon_url"`
	Downloads   int64    `json:"downloads"`
	Follows     int64    `json:"follows"`
	Categories  []string `json:"categories"`
	Versions    []string `json:"versions"`
}

type modrinthVersion struct {
	ID            string               `json:"id"`
	ProjectID     string               `json:"project_id"`
	Name          string               `json:"name"`
	VersionNumber string               `json:"version_number"`
	VersionType   string               `json:"version_type"`
	Loaders       []string             `json:"loaders"`
	GameVersions  []string             `json:"game_versions"`
	DatePublished time.Time            `json:"date_published"`
	Downloads     int64                `json:"downloads"`
	Files         []modrinthFile       `json:"files"`
	Dependencies  []modrinthDependency `json:"dependencies"`
}

type modrinthFile struct {
	Filename string            `json:"filename"`
	Primary  bool              `json:"primary"`
	Size     int64             `json:"size"`
	URL      string            `json:"url"`
	Hashes   map[string]string `json:"hashes"`
}

type modrinthDependency struct {
	VersionID      string  `json:"version_id"`
	ProjectID      string  `json:"project_id"`
	DependencyType string  `json:"dependency_type"`
	FileName       *string `json:"file_name"`
}

type modrinthError struct {
	Error       string `json:"error"`
	Description string `json:"description"`
}
