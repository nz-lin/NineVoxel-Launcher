import { Events } from '@wailsio/runtime'
import { InstanceService } from '../../bindings/example.com/ninevoxel/launcher/internal/instance'
import { JavaMode, JVMMode, LWJGL2Arm64Mode, MemoryMode } from '../../bindings/example.com/ninevoxel/launcher/internal/launch/models'
import type { Config, Instance as StoredInstance, TrashItem as StoredTrashItem } from '../../bindings/example.com/ninevoxel/launcher/internal/instance/models'
import type { BatchCreateResult, BatchOperationResult, Instance, InstanceGroup, InstanceGroupList, InstanceTrashItem } from '../types/launcher'
import type { Unsubscribe } from './events'
import { callBound } from './call'

/** `core.rebuild.progress.v1` 的事件名，与后端 `events.EventCoreRebuildProgress` 一致。 */
const CORE_REBUILD_PROGRESS_EVENT = 'core.rebuild.progress.v1'

/** 一次核心重建的进度快照。 */
export interface CoreRebuildProgress {
  /** 当前阶段的用户可读说明，由后端给出。 */
  phase: string
  /** 0~1 的整体进度；只用于画进度条，不承诺线性。 */
  progress: number
}

/** 实例核心操作前的磁盘空间预估（字节）。 */
export interface CoreSpacePreview {
  needBytes: number
  availableBytes: number
  shortfallBytes: number
  marginBytes: number
  extraCacheBytes: number
  sufficient: boolean
  unknown?: boolean
}

export type InstanceConfig = Pick<Instance, 'name' | 'mcVersion' | 'loader' | 'loaderVersion' | 'partition' | 'icon' | 'memoryMode' | 'memoryMb' | 'jvmMode' | 'jvmArgs' | 'javaMode' | 'description' | 'isFavorite' | 'customJavaPath' | 'customJavaRuntimeId' | 'lwjgl2Arm64Mode'>

function config(input: InstanceConfig): Config {
  return {
    name: input.name, mcVersion: input.mcVersion, loader: input.loader, loaderVersion: input.loaderVersion,
    partition: input.partition, icon: input.icon,
    memoryMode: input.memoryMode as MemoryMode, memoryMb: input.memoryMb,
    jvmMode: input.jvmMode as JVMMode, jvmArgs: input.jvmArgs,
    javaMode: input.javaMode as JavaMode,
    lwjgl2Arm64Mode: (input.lwjgl2Arm64Mode ?? 'global') as LWJGL2Arm64Mode,
    description: input.description, isFavorite: input.isFavorite,
    customJavaPath: input.customJavaPath ?? '',
    customJavaRuntimeId: input.customJavaRuntimeId ?? '',
  }
}

export function toInstance(item: StoredInstance): Instance {
  // 核验与安装阶段是可选快照字段；兼容后端还未提供阶段的历史实例和旧绑定声明。
  const snapshot = item as StoredInstance & {
    verificationStatus?: string
    verificationInProgress?: boolean
    verificationCheckedAtMs?: number
    verificationProblemCount?: number
    installationStage?: Instance['installationStage']
  }
  return {
    ...item, loader: item.loader as Instance['loader'], loaderVersion: item.loaderVersion || '', installedLoaders: [],
    // 统计来自后端真实扫描；尚无记录时如实显示「暂无记录」，不伪造运行时长。
    playTimeMinutes: item.playTimeSeconds ? Math.floor(item.playTimeSeconds / 60) : 0,
    lastPlayed: item.lastPlayedMs ? new Date(item.lastPlayedMs).toLocaleDateString() : '暂无记录',
    lastOutcome: item.lastOutcome,
    modsCount: item.modsCount ?? 0,
    shaderCount: item.shaderCount ?? 0,
    resourcePackCount: item.resourcePackCount ?? 0,
    status: 'ready', isolatedDirectory: true,
    installationState: item.installationState as Instance['installationState'],
    installationProgress: item.installationProgress,
    installationError: item.installationError || undefined,
    installTaskId: item.installTaskId || undefined,
    installationStage: snapshot.installationStage ?? undefined,
    verificationStatus: (snapshot.verificationStatus as Instance['verificationStatus']) ?? 'unknown',
    verificationInProgress: snapshot.verificationInProgress === true,
    verificationCheckedAtMs: snapshot.verificationCheckedAtMs ?? undefined,
    verificationProblemCount: snapshot.verificationProblemCount ?? 0,
    // 后端用枚举存储，前端用字符串字面量做展示与分支判断；
    // 空值（旧数据）统一归为「跟随全局」，与后端归一化行为一致。
    memoryMode: item.memoryMode === 'custom' ? 'custom' : 'global',
    jvmMode: item.jvmMode === 'custom' ? 'custom' : 'global',
    javaMode: item.javaMode === 'managed' || item.javaMode === 'custom' ? item.javaMode : 'global',
    lwjgl2Arm64Mode: item.lwjgl2Arm64Mode === 'on' || item.lwjgl2Arm64Mode === 'off' ? item.lwjgl2Arm64Mode : 'global',
  }
}

function toTrashItem(item: StoredTrashItem): InstanceTrashItem {
  return {
    trashId: item.trashId,
    instanceId: item.instanceId,
    name: item.name,
    mcVersion: item.mcVersion,
    loader: item.loader,
    icon: item.icon,
    deletedAtMs: item.deletedAtMs,
    sizeBytes: item.sizeBytes,
    restorable: item.restorable,
    errorMessage: item.errorMessage || undefined,
  }
}

function toTrashItems(raw: { items: StoredTrashItem[] | null }) {
  return (raw.items ?? []).map(toTrashItem)
}

function toGroupList(raw: { items: InstanceGroup[] | null; defaultGroup: string }): InstanceGroupList {
  return {
    items: (raw.items ?? []).map((group) => ({
      name: group.name,
      isDefault: group.isDefault,
      instanceCount: group.instanceCount,
      createdAtMs: group.createdAtMs,
    })),
    defaultGroup: raw.defaultGroup,
  }
}

// 本模块封装实例相关后端调用，并把绑定类型转换成前端视图模型。
// 重建核心是低频、长耗时操作，返回统计而不是进度流。
export const instanceService = {
  async list() {
    const result = await callBound(() => InstanceService.ListInstances())
    return { items: (result.items ?? []).map(toInstance), selectedInstanceId: result.selectedInstanceId }
  },
  async create(input: InstanceConfig) { return toInstance(await callBound(() => InstanceService.CreateInstance(config(input)))) },
  /**
   * 批量创建实例并交给后端排队安装。
   *
   * 逐项 status 是后端权威结果：已存在相同游戏版本/加载器/加载器版本的记录会 skipped。
   * 安装不是同步完成的，调用后应刷新实例列表观察安装进度。
   */
  async batchCreate(inputs: InstanceConfig[]): Promise<BatchCreateResult> {
    const raw = await callBound(() => InstanceService.BatchCreateInstances({ items: inputs.map(config) }))
    return {
      items: (raw.items ?? []).map((item) => ({
        index: item.index,
        name: item.name,
        mcVersion: item.mcVersion,
        loader: item.loader as BatchCreateResult['items'][number]['loader'],
        loaderVersion: item.loaderVersion,
        status: item.status as BatchCreateResult['items'][number]['status'],
        instanceId: item.instanceId,
        message: item.message || undefined,
      })),
      created: raw.created,
      skipped: raw.skipped,
      failed: raw.failed,
    }
  },
  async update(item: Instance) { return toInstance(await callBound(() => InstanceService.UpdateInstance({ ...config(item), instanceId: item.id }))) },
  /**
   * 批量修改分组和/或收藏状态。
   *
   * 后端逐项处理并返回原因；调用方必须检查每个结果，不能把 HTTP/绑定调用成功
   * 当成所有实例都已修改成功。
   */
  async batchUpdate(instanceIds: string[], patch: { partition?: string; isFavorite?: boolean }): Promise<BatchOperationResult> {
    const raw = await callBound(() => InstanceService.BatchUpdateInstances({
      instanceIds,
      partition: patch.partition,
      isFavorite: patch.isFavorite,
    }))
    return {
      items: (raw.items ?? []).map((item) => ({
        instanceId: item.instanceId,
        status: item.status as BatchOperationResult['items'][number]['status'],
        message: item.message || undefined,
      })),
      list: {
        items: (raw.list.items ?? []).map(toInstance),
        selectedInstanceId: raw.list.selectedInstanceId,
      },
    }
  },
  /** 批量移入实例回收站；运行中的实例由后端逐项跳过并说明原因。 */
  async batchDelete(instanceIds: string[]): Promise<BatchOperationResult> {
    const raw = await callBound(() => InstanceService.BatchDeleteInstances({ instanceIds }))
    return {
      items: (raw.items ?? []).map((item) => ({
        instanceId: item.instanceId,
        status: item.status as BatchOperationResult['items'][number]['status'],
        message: item.message || undefined,
      })),
      list: {
        items: (raw.list.items ?? []).map(toInstance),
        selectedInstanceId: raw.list.selectedInstanceId,
      },
    }
  },
  async select(id: string) {
    const result = await callBound(() => InstanceService.SelectInstance({ instanceId: id }))
    return { items: (result.items ?? []).map(toInstance), selectedInstanceId: result.selectedInstanceId }
  },
  async openFolder(id: string) { await callBound(() => InstanceService.OpenInstanceFolder({ instanceId: id })) },
  async remove(id: string) { await callBound(() => InstanceService.DeleteInstance({ instanceId: id })) },
  async install(id: string) { return toInstance(await callBound(() => InstanceService.InstallInstance({ instanceId: id }))) },
  /** 取消正在排队/下载/执行 processor 的实例安装任务。 */
  async cancelInstall(id: string) { return toInstance(await callBound(() => InstanceService.CancelInstall({ instanceId: id }))) },
  async updateLoader(id: string, loader: Instance['loader'], loaderVersion: string) {
    return toInstance(await callBound(() => InstanceService.UpdateLoader({ instanceId: id, loader, loaderVersion })))
  },
  async uninstallLoader(id: string) {
    return toInstance(await callBound(() => InstanceService.UninstallLoader({ instanceId: id })))
  },
  /** 校验实例依赖的核心资源完整性（逐文件哈希）。 */
  async verifyCore(instanceId: string) {
    return callBound(() => InstanceService.VerifyInstance({ instanceId }))
  },
  /**
   * 修复实例依赖的核心资源：只补齐缺失或损坏的文件。
   *
   * 返回 `needsReinstall` 时说明问题超出修复能力（加载器产物或版本元数据
   * 损坏），界面应引导用户重新安装而不是重复点击修复。
   */
  async repairCore(instanceId: string) {
    return callBound(() => InstanceService.RepairInstanceForUser({ instanceId }))
  },
  /**
   * 重建共享游戏核心：按已安装清单生成干净核心后事务化切换。
   *
   * 会先校验并修复参与重建的版本；文件无法修复时明确要求重新安装，
   * 而不是复制一份不完整的数据。
   */
  async rebuildCore() {
    return callBound(() => InstanceService.RebuildCoreForUser())
  },
  /**
   * 回收无人引用的核心版本。
   *
   * 只删「由启动器安装」且没有任何实例（含回收站）引用的版本；用户手动放入
   * 的目录、运行中的版本一律跳过并返回原因。
   */
  async cleanupUnusedCore() {
    return callBound(() => InstanceService.CleanupUnusedCoreForUser())
  },
  /** 预估重建当前实例核心所需的磁盘空间（只读，不写盘）。 */
  async previewCoreSpace(instanceId: string): Promise<CoreSpacePreview> {
    return callBound(() => InstanceService.PreviewInstanceCoreSpace({ instanceId }))
  },
  /** 读取实例的版本声明覆盖（patches/<versionId>.json）。 */
  async readVersionPatch(instanceId: string) {
    return callBound(() => InstanceService.ReadVersionPatch({ instanceId }))
  },
  /** 保存版本声明覆盖；后端会在落盘前做合并校验。 */
  async saveVersionPatch(instanceId: string, content: string) {
    return callBound(() => InstanceService.SaveVersionPatch({ instanceId, content }))
  },
  /** 删除版本声明覆盖，恢复核心声明。 */
  async deleteVersionPatch(instanceId: string) {
    return callBound(() => InstanceService.DeleteVersionPatch({ instanceId }))
  },
  /**
   * 启动前检查 Java 是否就绪。
   *
   * 与真正的启动共用同一份优先级解析；`ready=false` 不是错误，而是提示界面
   * 弹出「安装或指定 Java」的对话框，并可用 `requiredJavaMajor` 预选版本。
   */
  async checkLaunchJava(instanceId: string) {
    return callBound(() => InstanceService.CheckLaunchJava({ instanceId }))
  },
  async listTrash() {
    return toTrashItems(await callBound(() => InstanceService.ListInstanceTrash()))
  },
  /** 收起任务中心里已结束的实例安装记录；不卸载实例，也不清除 failed 的重试信息。 */
  async clearEndedInstallationTasks(): Promise<number> {
    return callBound(() => InstanceService.ClearEndedInstallationTasks())
  },
  async restoreTrash(trashId: string) {
    const result = await callBound(() => InstanceService.RestoreInstanceFromTrash({ trashId }))
    return { items: (result.items ?? []).map(toInstance), selectedInstanceId: result.selectedInstanceId }
  },
  async deleteTrash(trashId: string) {
    return toTrashItems(await callBound(() => InstanceService.DeleteInstancePermanently({ trashId })))
  },
  async emptyTrash() {
    return toTrashItems(await callBound(() => InstanceService.EmptyInstanceTrash()))
  },
  async listGroups() {
    return toGroupList(await callBound(() => InstanceService.ListInstanceGroups()))
  },
  async createGroup(name: string) {
    return toGroupList(await callBound(() => InstanceService.CreateInstanceGroup({ name })))
  },
  async deleteGroup(name: string, moveTo = '') {
    return toGroupList(await callBound(() => InstanceService.DeleteInstanceGroup({ name, moveTo })))
  },
}

/**
 * 订阅核心重建进度。
 *
 * 重建是一次同步绑定调用，最终结果来自 `rebuildCore()` 的返回值；本订阅只负责
 * 让界面在等待期间有反馈。事件可能丢失或重复（规范前提），因此界面不得把进度
 * 当成「是否完成」的判据。
 *
 * @param handler 进度处理函数
 * @returns 幂等的解绑函数
 */
export function subscribeCoreRebuildProgress(handler: (progress: CoreRebuildProgress) => void): Unsubscribe {
  let active = true

  const release = Events.On(CORE_REBUILD_PROGRESS_EVENT, (event) => {
    if (!active) {
      return
    }
    // 该事件未登记在生成的 `CustomEvents` 声明里，按 unknown 取载荷后再归一化。
    const payload = (event?.data as { payload?: Partial<CoreRebuildProgress> } | undefined)?.payload
    if (!payload || typeof payload.phase !== 'string') {
      return
    }
    const raw = typeof payload.progress === 'number' ? payload.progress : 0
    // 夹紧到 [0,1]：越界值会让进度条宽度超出容器。
    handler({ phase: payload.phase, progress: Math.min(Math.max(raw, 0), 1) })
  })

  return () => {
    if (!active) {
      return
    }
    active = false
    release()
  }
}
