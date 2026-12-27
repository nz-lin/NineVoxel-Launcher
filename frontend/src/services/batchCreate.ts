/**
 * 批量新建实例的目标解析。
 *
 * 版本清单来自 Minecraft manifest；模组加载器的最新兼容版本逐项查询官方目录。
 * 这里只生成待创建配置，不创建实例。真正的落盘、跳过已有目标和后台安装由
 * InstanceService.BatchCreateInstances 负责。
 */
import { errorMessage } from './errors'
import { listLoaderVersions } from './loader'
import { MOD_LOADER_OPTIONS, loaderDisplayName, type ModLoaderType } from '../types/loader'
import type { InstanceConfig } from './instance'
import type { VersionSummary } from '../types/version'

/** 每个加载器在批量任务中的作用范围。 */
export type BatchLoaderScope = 'none' | 'latest' | 'each'

/** 每种加载器的范围选择；原版由 includeVanilla 单独控制。 */
export type BatchLoaderScopes = Record<ModLoaderType, BatchLoaderScope>

export interface BatchCreateDefaults {
  includeVanilla: boolean
  loaders: BatchLoaderScopes
  partition: string
  icon: string
  globalMemoryMb: number
}

export interface BatchTargetResolution {
  /** 已按版本顺序排好的明确配置；不含应跳过的已存在目标。 */
  targets: InstanceConfig[]
  /** 部分加载器目录查询失败或完全无可用构建的提示；其它目标仍可创建。 */
  issues: string[]
  /** 所选范围内官方目录确认不支持的 (版本, 加载器) 组合数。 */
  unsupportedCount: number
}

export const BATCH_RESOLVE_CONCURRENCY = 6

export function defaultBatchLoaderScopes(): BatchLoaderScopes {
  return { fabric: 'latest', quilt: 'latest', forge: 'latest', neoforge: 'latest' }
}

/** 批量目标的唯一身份，与后端 batchTargetKey 一致；名称不参与判断。 */
export function batchTargetKey(target: Pick<InstanceConfig, 'mcVersion' | 'loader' | 'loaderVersion'>): string {
  return `${target.mcVersion}\u0000${target.loader}\u0000${target.loaderVersion}`
}

function truncateName(value: string, limit = 80): string {
  const runes = Array.from(value)
  return runes.length <= limit ? value : runes.slice(0, limit).join('')
}

function buildConfig(
  version: string,
  loader: 'vanilla' | ModLoaderType,
  loaderVersion: string,
  defaults: BatchCreateDefaults,
): InstanceConfig {
  const label = loader === 'vanilla'
    ? `${version} · 原版`
    : `${version} · ${loaderDisplayName(loader)} ${loaderVersion}`
  return {
    name: truncateName(label),
    mcVersion: version,
    loader,
    loaderVersion,
    partition: defaults.partition,
    icon: defaults.icon,
    memoryMode: 'global',
    memoryMb: defaults.globalMemoryMb,
    jvmMode: 'custom',
    jvmArgs: '-XX:+UseG1GC',
    javaMode: 'global',
    description: '',
    isFavorite: false,
    customJavaPath: '',
    customJavaRuntimeId: '',
  }
}

/** 有界并发并保持结果顺序，避免为几百个版本同时打开几百个请求。 */
async function mapLimit<T, R>(items: T[], limit: number, worker: (item: T, index: number) => Promise<R>): Promise<R[]> {
  const results = new Array<R>(items.length)
  let cursor = 0
  const runners = Array.from({ length: Math.min(limit, items.length) }, async () => {
    while (cursor < items.length) {
      const index = cursor
      cursor += 1
      results[index] = await worker(items[index], index)
    }
  })
  await Promise.all(runners)
  return results
}

/**
 * 把版本选择与加载器范围解析为具体的批量配置。
 *
 * latest：从所选版本目录的最新端开始，找到第一个有官方构建的版本，再取该
 * 加载器目录里最新的一项；查询报错不会静默退到更旧版本。each：每个所选版本
 * 各取最新兼容构建，不支持的版本跳过并计数。不会请求未勾选的加载器。
 */
export async function resolveBatchCreateTargets(
  versions: VersionSummary[],
  defaults: BatchCreateDefaults,
): Promise<BatchTargetResolution> {
  const targets: InstanceConfig[] = []
  const issues: string[] = []
  const issueSet = new Set<string>()
  let unsupportedCount = 0
  const addIssue = (message: string) => {
    if (!issueSet.has(message)) {
      issueSet.add(message)
      issues.push(message)
    }
  }
  if (defaults.includeVanilla) {
    for (const version of versions) {
      targets.push(buildConfig(version.id, 'vanilla', '', defaults))
    }
  }

  const eachJobs = versions.flatMap((version) => MOD_LOADER_OPTIONS
    .filter((option) => defaults.loaders[option.value] === 'each')
    .map((option) => ({ loader: option.value, version: version.id })))
  const eachTargets = new Map<string, InstanceConfig>()
  if (eachJobs.length > 0) {
    await mapLimit(eachJobs, BATCH_RESOLVE_CONCURRENCY, async (job) => {
      try {
        const catalog = await listLoaderVersions(job.loader, job.version)
        const latest = catalog.versions[0]?.version
        if (!latest) {
          unsupportedCount += 1
          return
        }
        const config = buildConfig(job.version, job.loader, latest, defaults)
        eachTargets.set(`${job.loader}:${job.version}`, config)
      } catch (cause) {
        addIssue(`${loaderDisplayName(job.loader)} ${job.version}：${errorMessage(cause)}`)
      }
    })
    for (const option of MOD_LOADER_OPTIONS) {
      if (defaults.loaders[option.value] !== 'each') continue
      for (const version of versions) {
        const target = eachTargets.get(`${option.value}:${version.id}`)
        if (target) targets.push(target)
      }
    }
  }

  const latestLoaders = MOD_LOADER_OPTIONS
    .filter((option) => defaults.loaders[option.value] === 'latest')
    .map((option) => option.value)
  const latestResults = await Promise.all(latestLoaders.map(async (loader): Promise<{ target?: InstanceConfig; issue?: string; unsupported?: number }> => {
    let unsupported = 0
    for (const version of versions) {
      try {
        const catalog = await listLoaderVersions(loader, version.id)
        const latest = catalog.versions[0]?.version
        if (!latest) {
          unsupported += 1
          continue
        }
        return { target: buildConfig(version.id, loader, latest, defaults), unsupported }
      } catch (cause) {
        return {
          issue: `${loaderDisplayName(loader)} 最新版本查询失败（Minecraft ${version.id}）：${errorMessage(cause)}`,
          unsupported,
        }
      }
    }
    return { issue: `${loaderDisplayName(loader)} 在所选版本中没有可用构建`, unsupported }
  }))
  for (const result of latestResults) {
    unsupportedCount += result.unsupported ?? 0
    if (result.target) targets.push(result.target)
    if (result.issue) addIssue(result.issue)
  }
  return { targets, issues, unsupportedCount }
}

/** 预览时统计解析结果中有多少目标已由现有实例覆盖；后端仍会再次权威跳过。 */
export function countExistingBatchTargets(
  targets: readonly Pick<InstanceConfig, 'mcVersion' | 'loader' | 'loaderVersion'>[],
  existing: readonly Pick<InstanceConfig, 'mcVersion' | 'loader' | 'loaderVersion'>[],
): number {
  const keys = new Set(existing.map(batchTargetKey))
  return targets.filter((target) => keys.has(batchTargetKey(target))).length
}
