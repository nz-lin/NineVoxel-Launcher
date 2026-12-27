import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { ModLoaderType } from '../types/loader'
import type { VersionSummary } from '../types/version'

const listLoaderVersions = vi.fn()
vi.mock('./loader', () => ({
  listLoaderVersions: (...args: unknown[]) => listLoaderVersions(...args),
}))

import {
  batchTargetKey,
  countExistingBatchTargets,
  defaultBatchLoaderScopes,
  resolveBatchCreateTargets,
  type BatchCreateDefaults,
} from './batchCreate'

function version(id: string, type: VersionSummary['type'] = 'release'): VersionSummary {
  return {
    id, type, releaseTime: '', sha1: '', size: 0, installed: false, verified: false,
    compat: { evaluated: false, metadataSupported: false, installSupported: false, launchSupported: false, loaderSupported: false },
  }
}

function catalog(loader: ModLoaderType, minecraftVersion: string, versions: string[]) {
  return { loader, minecraftVersion, recommended: versions[0] ?? '', stale: false, versions: versions.map((value) => ({ version: value, stable: true, recommended: value === versions[0] })) }
}

function defaults(overrides: Partial<BatchCreateDefaults> = {}): BatchCreateDefaults {
  return {
    includeVanilla: true, loaders: defaultBatchLoaderScopes(), partition: '全版本收藏', icon: '⭐', globalMemoryMb: 8192,
    ...overrides,
  }
}

describe('批量新建目标解析', () => {
  beforeEach(() => vi.clearAllMocks())

  it('默认创建全部所选版本的 vanilla，并给每个加载器找最新兼容游戏版本和最新构建', async () => {
    const versions = [version('26.4.1'), version('26.3'), version('26.2')]
    listLoaderVersions.mockImplementation(async (loader: ModLoaderType, mc: string) => {
      if (loader === 'fabric') return catalog(loader, mc, ['0.31.0', '0.30.2'])
      if (loader === 'quilt') return catalog(loader, mc, mc === '26.4.1' ? [] : ['0.30.1'])
      if (loader === 'forge') throw { code: 'LOADER_METADATA_001', message: '目录暂不可用' }
      return catalog(loader, mc, ['26.4.1.7-beta'])
    })
    const result = await resolveBatchCreateTargets(versions, defaults())
    expect(result.targets.map((item) => `${item.mcVersion}/${item.loader}/${item.loaderVersion}`)).toEqual([
      '26.4.1/vanilla/', '26.3/vanilla/', '26.2/vanilla/',
      '26.4.1/fabric/0.31.0', '26.3/quilt/0.30.1', '26.4.1/neoforge/26.4.1.7-beta',
    ])
    expect(result.unsupportedCount).toBe(1)
    expect(result.issues).toEqual([expect.stringContaining('目录暂不可用')])
    expect(result.targets[0]).toMatchObject({ name: '26.4.1 · 原版', partition: '全版本收藏', icon: '⭐', memoryMode: 'global', jvmMode: 'custom' })
    expect(result.targets[3].name).toBe('26.4.1 · Fabric 0.31.0')
    // Forge 首个版本报错后不能静默退到更旧的游戏版本。
    expect(listLoaderVersions.mock.calls.filter(([loader]) => loader === 'forge')).toHaveLength(1)
  })

  it('each 范围为每个所选版本取最新构建，并跳过不支持版本、提示查询错误', async () => {
    const versions = [version('1.21.4'), version('1.20.6'), version('1.20.1')]
    listLoaderVersions.mockImplementation(async (loader: ModLoaderType, mc: string) => {
      if (mc === '1.21.4') return catalog(loader, mc, ['0.18.0', '0.17.0'])
      if (mc === '1.20.6') return catalog(loader, mc, [])
      throw { code: 'LOADER_METADATA_001', message: '目录暂不可用' }
    })
    const loaders = { fabric: 'each' as const, quilt: 'none' as const, forge: 'none' as const, neoforge: 'none' as const }
    const result = await resolveBatchCreateTargets(versions, defaults({ includeVanilla: false, loaders }))
    expect(result.targets).toHaveLength(1)
    expect(result.targets[0]).toMatchObject({ mcVersion: '1.21.4', loader: 'fabric', loaderVersion: '0.18.0' })
    expect(result.unsupportedCount).toBe(1)
    expect(result.issues).toEqual([expect.stringContaining('Fabric 1.20.1')])
    expect(listLoaderVersions.mock.calls.every(([loader]) => loader === 'fabric')).toBe(true)
    expect(listLoaderVersions).toHaveBeenCalledTimes(3)
  })

  it('已存在目标按 Minecraft 版本、加载器和加载器版本判断，不依赖名称', () => {
    const targets = [
      { mcVersion: '1.20.1', loader: 'vanilla' as const, loaderVersion: '' },
      { mcVersion: '1.20.1', loader: 'forge' as const, loaderVersion: '47.4.0' },
    ]
    expect(countExistingBatchTargets(targets, [
      { name: '自定义名称', mcVersion: '1.20.1', loader: 'vanilla', loaderVersion: '' },
      { name: '旧 Forge', mcVersion: '1.20.1', loader: 'forge', loaderVersion: '47.3.0' },
    ] as never)).toBe(1)
    expect(batchTargetKey(targets[0])).not.toBe(batchTargetKey(targets[1]))
  })
})
