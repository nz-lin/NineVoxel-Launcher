/** 内容类别：模组、光影包、资源包；值与后端 Modrinth project_type 对齐。 */
export type ContentKind = 'mod' | 'shader' | 'resourcepack'

/** 实例内容的来源；当前有本地文件与通过 Modrinth 安装两种。 */
export type ContentSource = 'local' | 'modrinth'

/** 实例中的一项本地内容（模组文件、光影包或资源包）。 */
export interface ContentItem {
  id: string
  kind: ContentKind
  name: string
  fileName: string
  enabled: boolean
  sizeBytes: number
  source: ContentSource
  projectId?: string
  versionId?: string
  version?: string
  author?: string
  description?: string
  priority?: number
  valid?: boolean
  /** 来源细分：启动器安装 / 本地导入 / 未识别。 */
  origin?: 'launcher' | 'imported' | 'unrecognized' | string
  /** 与磁盘对账后的状态：ok / modified / damaged / unrecognized。 */
  status?: string
  /** 磁盘文件当前 SHA-512（扫描已计算时）。 */
  sha512?: string
}

/** 实例的三类内容与回收目录计数。 */
export interface InstanceContent {
  instance: {
    id: string
    name: string
    mcVersion: string
    loader: string
    loaderVersion: string
  }
  mods: ContentItem[]
  shaders: ContentItem[]
  resourcePacks: ContentItem[]
  trashCount: number
  /** 内容回收站占用的字节数。 */
  trashBytes?: number
  /** 本次对账发现并修正的索引问题。 */
  indexProblems?: string[]
}

/** Modrinth 搜索命中项。 */
export interface ProjectHit {
  projectId: string
  slug: string
  title: string
  description: string
  author: string
  projectType: string
  iconUrl?: string
  downloads: number
  follows: number
  categories: string[]
  loaders: string[]
  versions: string[]
  installed: boolean
  compatible: boolean
  compatibilityNote?: string
}

/** 分页搜索结果。 */
export interface SearchResult {
  hits: ProjectHit[]
  totalHits: number
  offset: number
  limit: number
  /** 是否来自缓存及缓存生成时间。 */
  cached?: boolean
  cachedAtMs?: number
}

/** 依赖计划条目。 */
export interface DependencyItem {
  projectId: string
  versionId: string
  versionNumber?: string
  fileName?: string
  sizeBytes?: number
  sha512?: string
  dependencyType?: string
  reason?: string
  required?: boolean
}

/** 依赖冲突。 */
export interface DependencyConflict {
  projectId: string
  existingVersionId?: string
  requiredVersionId: string
  reason: string
}

/** 依赖解析计划。 */
export interface DependencyPlan {
  install: DependencyItem[]
  keep: DependencyItem[]
  replace: DependencyItem[]
  optional: DependencyItem[]
  conflict?: DependencyConflict[]
}

/** 内容安装任务状态与阶段。 */
export type ContentTaskStatus = 'queued' | 'running' | 'success' | 'failed' | 'cancelled'
export type ContentTaskPhase =
  | 'resolving'
  | 'checking_dependencies'
  | 'downloading'
  | 'verifying'
  | 'writing'
  | 'committing'
  | 'completed'

/** 可观察、可取消、可重试的内容安装任务。 */
export interface ContentTask {
  taskId: string
  instanceId: string
  projectId: string
  /** Modrinth 项目标题（后端解析成功后填充）；缺失时界面回退显示 projectId。 */
  projectTitle?: string
  kind: ContentKind
  versionId?: string
  phase: ContentTaskPhase | string
  current: number
  total: number
  status: ContentTaskStatus
  error?: string
  result?: InstallResult
  attempt: number
  createdAtMs: number
  updatedAtMs: number
  /** 同一任务状态变化的单调序号；前端用来丢弃迟到的旧事件/旧快照。 */
  sequence?: number
}

/** `content.task.changed.v1` 的事件载荷。 */
export interface ContentTaskChangedPayload {
  taskId: string
  instanceId: string
  projectId: string
  kind: ContentKind
  versionId?: string
  phase: ContentTaskPhase | string
  status: ContentTaskStatus
  current: number
  total: number
  error?: string
  updatedAtMs: number
  /** 任务状态变化的单调序号。 */
  sequence?: number
}

/** 内容回收站条目（与实例回收站无关）。 */
export interface ContentTrashItem {
  trashId: string
  kind: ContentKind
  originalFileName: string
  deletedAtMs: number
  sizeBytes: number
  restorable: boolean
  error?: string
}

/** 内容回收站列表与占用统计。 */
export interface ContentTrashList {
  items: ContentTrashItem[]
  totalBytes: number
}

/** 安装时写入实例的单个文件。 */
export interface InstalledFile {
  projectId: string
  versionId: string
  name: string
  versionNumber: string
  fileName: string
  sizeBytes: number
  required: boolean
}

/** 一次 Modrinth 安装（含自动依赖）的结果。 */
export interface InstallResult {
  files: InstalledFile[]
  message: string
}
