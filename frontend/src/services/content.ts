/**
 * 实例内容与 Modrinth 目录的前端服务门面。
 *
 * 组件只依赖本模块暴露的 camelCase 类型与函数，不直接引用生成的 Wails 绑定；
 * 空数组在这里统一归一化，调用失败转换为 AppError 供界面展示。
 */
import { Events } from '@wailsio/runtime'
import { Service as ContentBinding } from '../../bindings/example.com/ninevoxel/launcher/internal/content'
import type {
  ContentTask as RawContentTask,
  ContentTrashItem as RawContentTrashItem,
  ContentTrashList as RawContentTrashList,
  DependencyPlan as RawDependencyPlan,
  ContentItem as RawContentItem,
  InstallResult as RawInstallResult,
  InstanceContent as RawInstanceContent,
  ProjectHit as RawProjectHit,
  SearchResult as RawSearchResult,
} from '../../bindings/example.com/ninevoxel/launcher/internal/content/models'
import { toAppError } from './errors'
import type {
  ContentTaskChangedPayload,
  ContentTask,
  ContentTrashItem,
  ContentTrashList,
  ContentItem,
  ContentKind,
  DependencyPlan,
  InstallResult,
  InstanceContent,
  ProjectHit,
  SearchResult,
} from '../types/content'
import type { EventEnvelopeBody } from '../types/events'
import type { Unsubscribe } from './events'

function normalizeItem(raw: RawContentItem): ContentItem {
  return {
    id: raw.id,
    kind: raw.kind as ContentKind,
    name: raw.name,
    fileName: raw.fileName,
    enabled: raw.enabled,
    sizeBytes: raw.sizeBytes,
    source: raw.source === 'modrinth' ? 'modrinth' : 'local',
    projectId: raw.projectId,
    versionId: raw.versionId,
    version: raw.version,
    author: raw.author,
    description: raw.description,
    priority: raw.priority,
    valid: raw.valid,
    origin: raw.origin,
    status: raw.status,
    sha512: raw.sha512,
  }
}

function normalizeContent(raw: RawInstanceContent): InstanceContent {
  return {
    instance: raw.instance,
    mods: (raw.mods ?? []).map(normalizeItem),
    shaders: (raw.shaders ?? []).map(normalizeItem),
    resourcePacks: (raw.resourcePacks ?? []).map(normalizeItem),
    trashCount: raw.trashCount ?? 0,
    trashBytes: raw.trashBytes ?? 0,
    indexProblems: raw.indexProblems ?? [],
  }
}

function normalizeHit(raw: RawProjectHit): ProjectHit {
  return {
    projectId: raw.projectId,
    slug: raw.slug,
    title: raw.title,
    description: raw.description,
    author: raw.author,
    projectType: raw.projectType,
    iconUrl: raw.iconUrl,
    downloads: raw.downloads ?? 0,
    follows: raw.follows ?? 0,
    categories: raw.categories ?? [],
    loaders: raw.loaders ?? [],
    versions: raw.versions ?? [],
    installed: raw.installed,
    compatible: raw.compatible,
    compatibilityNote: raw.compatibilityNote,
  }
}

function normalizeSearch(raw: RawSearchResult): SearchResult {
  return {
    hits: (raw.hits ?? []).map(normalizeHit),
    totalHits: raw.totalHits ?? 0,
    offset: raw.offset ?? 0,
    limit: raw.limit ?? 0,
    cached: raw.cached ?? false,
    cachedAtMs: raw.cachedAtMs,
  }
}

function normalizeDependencyPlan(raw: RawDependencyPlan): DependencyPlan {
  return {
    install: raw.install ?? [],
    keep: raw.keep ?? [],
    replace: raw.replace ?? [],
    optional: raw.optional ?? [],
    conflict: raw.conflict ?? [],
  }
}

function normalizeTask(raw: RawContentTask): ContentTask {
  return {
    taskId: raw.taskId,
    instanceId: raw.instanceId,
    projectId: raw.projectId,
    projectTitle: raw.projectTitle,
    kind: raw.kind as ContentKind,
    versionId: raw.versionId,
    phase: raw.phase as ContentTask['phase'],
    current: raw.current,
    total: raw.total,
    status: raw.status as ContentTask['status'],
    error: raw.error,
    result: raw.result ? normalizeInstall(raw.result) : undefined,
    attempt: raw.attempt,
    createdAtMs: raw.createdAtMs,
    updatedAtMs: raw.updatedAtMs,
  }
}

function normalizeTrashItem(raw: RawContentTrashItem): ContentTrashItem {
  return {
    trashId: raw.trashId,
    kind: raw.kind as ContentKind,
    originalFileName: raw.originalFileName,
    deletedAtMs: raw.deletedAtMs,
    sizeBytes: raw.sizeBytes,
    restorable: raw.restorable,
    error: raw.error,
  }
}

function normalizeTrashList(raw: RawContentTrashList): ContentTrashList {
  return { items: (raw.items ?? []).map(normalizeTrashItem), totalBytes: raw.totalBytes ?? 0 }
}

function normalizeInstall(raw: RawInstallResult): InstallResult {
  return {
    files: raw.files ?? [],
    message: raw.message,
  }
}

/** 读取实例的模组、光影包、资源包列表及真实启用状态。 */
export async function getInstanceContent(instanceId: string): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.GetInstanceContent({ instanceId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 通过 Modrinth 搜索兼容当前实例的项目。 */
export async function searchProjects(input: {
  instanceId: string
  kind: ContentKind
  query?: string
  category?: string
  sort?: string
  limit?: number
  offset?: number
}): Promise<SearchResult> {
  try {
    return normalizeSearch(await ContentBinding.SearchProjects({
      instanceId: input.instanceId,
      kind: input.kind,
      query: input.query ?? '',
      category: input.category ?? '',
      sort: input.sort ?? '',
      limit: input.limit ?? 20,
      offset: input.offset ?? 0,
    }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_NETWORK_001')
  }
}

/** 安装一个 Modrinth 项目，自动处理 required 依赖并校验下载文件。 */
export async function installProject(input: {
  instanceId: string
  kind: ContentKind
  projectId: string
  versionId?: string
}): Promise<InstallResult> {
  try {
    return normalizeInstall(await ContentBinding.InstallProject({
      instanceId: input.instanceId,
      kind: input.kind,
      projectId: input.projectId,
      versionId: input.versionId ?? '',
    }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_INSTALL_001')
  }
}

/** 后台启动内容安装任务，立即返回任务快照；用 getContentTask 轮询进度。 */
export async function startInstallTask(input: {
  instanceId: string
  kind: ContentKind
  projectId: string
  versionId?: string
}): Promise<ContentTask> {
  try {
    return normalizeTask(await ContentBinding.StartInstallTask({
      instanceId: input.instanceId,
      kind: input.kind,
      projectId: input.projectId,
      versionId: input.versionId ?? '',
      planOnly: false,
    }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_INSTALL_001')
  }
}

/** 列出全部内容安装任务。 */
export async function listContentTasks(): Promise<ContentTask[]> {
  try {
    return (await ContentBinding.ListContentTasks())?.map(normalizeTask) ?? []
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_TASK_001')
  }
}

/** 读取单个任务快照。 */
export async function getContentTask(taskId: string): Promise<ContentTask> {
  try {
    return normalizeTask(await ContentBinding.GetContentTask(taskId))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_TASK_001')
  }
}

/** 取消排队中或运行中的安装任务。 */
export async function cancelContentTask(taskId: string): Promise<ContentTask> {
  try {
    return normalizeTask(await ContentBinding.CancelContentTask(taskId))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_TASK_001')
  }
}

/** 以相同参数重试一个已结束的任务。 */
export async function retryContentTask(taskId: string): Promise<ContentTask> {
  try {
    return normalizeTask(await ContentBinding.RetryContentTask(taskId))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_TASK_001')
  }
}

/** 只解析依赖计划（不下载、不写入），用于展示将被安装/替换/保留的条目与冲突。 */
export async function planInstall(input: {
  instanceId: string
  kind: ContentKind
  projectId: string
  versionId?: string
}): Promise<DependencyPlan> {
  try {
    return normalizeDependencyPlan(await ContentBinding.PlanInstall({
      instanceId: input.instanceId,
      kind: input.kind,
      projectId: input.projectId,
      versionId: input.versionId ?? '',
      planOnly: true,
    }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_INSTALL_001')
  }
}

/** 读取实例内容回收站（与实例回收站无关）。 */
export async function listContentTrash(instanceId: string): Promise<ContentTrashList> {
  try {
    return normalizeTrashList(await ContentBinding.ListContentTrash({ instanceId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 从内容回收站恢复一项内容并返回最新内容列表。 */
export async function restoreContent(instanceId: string, trashId: string): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.RestoreContent({ instanceId, trashId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 永久删除内容回收站中的一项。 */
export async function deleteTrashContent(instanceId: string, trashId: string): Promise<ContentTrashList> {
  try {
    return normalizeTrashList(await ContentBinding.DeleteTrashContent({ instanceId, trashId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 清空内容回收站。 */
export async function emptyContentTrash(instanceId: string): Promise<ContentTrashList> {
  try {
    return normalizeTrashList(await ContentBinding.EmptyContentTrash({ instanceId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 对实例内容索引与磁盘做一次显式对账。 */
export async function reconcileInstanceContent(instanceId: string): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.ReconcileInstanceContent({ instanceId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 通过 Modrinth 哈希接口识别本地导入的模组/光影/资源包。 */
export async function identifyLocalContent(instanceId: string): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.IdentifyLocalContent({ instanceId }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_NETWORK_001')
  }
}

/** 归一化 `content.task.changed.v1` 载荷；字段缺失时给保守默认值。 */
function normalizeContentTaskChangedPayload(raw: unknown): ContentTaskChangedPayload {
  const value = (raw ?? {}) as Record<string, unknown>
  return {
    taskId: typeof value.taskId === 'string' ? value.taskId : '',
    instanceId: typeof value.instanceId === 'string' ? value.instanceId : '',
    projectId: typeof value.projectId === 'string' ? value.projectId : '',
    kind: (typeof value.kind === 'string' ? value.kind : 'mod') as ContentKind,
    versionId: typeof value.versionId === 'string' ? value.versionId : undefined,
    phase: typeof value.phase === 'string' ? value.phase : 'resolving',
    status: (typeof value.status === 'string' ? value.status : 'queued') as ContentTask['status'],
    current: typeof value.current === 'number' ? value.current : 0,
    total: typeof value.total === 'number' ? value.total : 0,
    error: typeof value.error === 'string' ? value.error : undefined,
    updatedAtMs: typeof value.updatedAtMs === 'number' ? value.updatedAtMs : 0,
    sequence: typeof value.sequence === 'number' ? value.sequence : 0,
  }
}

/**
 * 订阅 `content.task.changed.v1`。
 *
 * 载荷只用于推动界面刷新，不是状态真相：调用方收到事件后应以 taskId 调用
 * getContentTask / listContentTasks 获取完整快照覆盖本地状态。
 */
export function subscribeContentTaskChanged(
  handler: (event: EventEnvelopeBody<ContentTaskChangedPayload>) => void,
): Unsubscribe {
  let active = true
  let release: (() => void) | undefined
  try {
    release = Events.On('content.task.changed.v1', (event) => {
      if (!active) return
      const envelope = event?.data as EventEnvelopeBody<unknown> | undefined
      if (!envelope || envelope.payload === undefined || envelope.payload === null) return
      const payload = normalizeContentTaskChangedPayload(envelope.payload)
      if (!payload.taskId) return
      handler({
        eventId: envelope.eventId,
        eventName: envelope.eventName,
        schemaVersion: envelope.schemaVersion,
        occurredAt: envelope.occurredAt,
        correlationId: envelope.correlationId,
        payload,
      })
    })
  } catch {
    // 事件通道不可用时不阻断页面；调用方仍可用首次读取与补偿轮询恢复状态。
    release = undefined
  }
  return () => {
    if (!active) return
    active = false
    release?.()
  }
}

/** 启用/停用一项本地内容；后端会同步重命名模组或写回 options.txt / iris.properties。 */
export async function setContentEnabled(input: {
  instanceId: string
  kind: ContentKind
  fileName: string
  enabled: boolean
}): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.SetContentEnabled(input))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 把一项内容移入实例内回收目录，并返回最新列表。 */
export async function removeContent(input: {
  instanceId: string
  kind: ContentKind
  fileName: string
}): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.RemoveContent(input))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 调整已启用资源包的优先级（up = 提高优先级）。 */
export async function moveResourcePack(input: {
  instanceId: string
  fileName: string
  direction: 'up' | 'down'
}): Promise<InstanceContent> {
  try {
    return normalizeContent(await ContentBinding.MoveContent({
      instanceId: input.instanceId,
      kind: 'resourcepack',
      fileName: input.fileName,
      direction: input.direction,
    }))
  } catch (cause) {
    throw toAppError(cause, 'CONTENT_IO_001')
  }
}

/** 内容服务对象形式，便于需要整体注入的调用方使用。 */
export const contentService = {
  getInstanceContent,
  searchProjects,
  installProject,
  setContentEnabled,
  removeContent,
  moveResourcePack,
  startInstallTask,
  listContentTasks,
  getContentTask,
  cancelContentTask,
  retryContentTask,
  planInstall,
  listContentTrash,
  restoreContent,
  deleteTrashContent,
  emptyContentTrash,
  reconcileInstanceContent,
  identifyLocalContent,
  subscribeContentTaskChanged,
}
