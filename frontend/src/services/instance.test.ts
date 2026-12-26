import { describe, expect, it, vi } from 'vitest'

vi.mock('@wailsio/runtime', () => ({ Events: { On: vi.fn(() => () => {}) } }))
vi.mock('../../bindings/example.com/ninevoxel/launcher/internal/instance/instanceservice', () => ({ InstanceService: {} }))

import { toInstance } from './instance'

/** 构造后端实例绑定对象的最小字段集。 */
function storedInstance(overrides: Record<string, unknown> = {}) {
  return {
    id: 'inst-test',
    name: '测试实例',
    mcVersion: '1.21.1',
    loader: 'fabric',
    loaderVersion: '0.16.14',
    partition: '默认分组',
    icon: '🟩',
    description: '',
    isFavorite: false,
    memoryMode: 'global',
    memoryMb: 0,
    jvmMode: 'global',
    jvmArgs: '',
    javaMode: 'global',
    customJavaPath: '',
    customJavaRuntimeId: '',
    javaVersion: '',
    installationState: 'installed',
    installationProgress: 1,
    installationError: '',
    installTaskId: '',
    versionId: 'fabric-loader-0.16.14-1.21.1',
    folderPath: 'instances/inst-test/.minecraft',
    createdAtMs: 1,
    modsCount: 7,
    shaderCount: 3,
    resourcePackCount: 2,
    playTimeSeconds: 3661,
    lastPlayedMs: 1_700_000_000_000,
    lastOutcome: 'crashed',
    ...overrides,
  }
}

describe('实例卡片真实统计映射', () => {
  it('使用后端返回的模组/光影/资源包数量与真实游玩时间，不写死 0', () => {
    const instance = toInstance(storedInstance() as never)
    expect(instance.modsCount).toBe(7)
    expect(instance.shaderCount).toBe(3)
    expect(instance.resourcePackCount).toBe(2)
    expect(instance.playTimeMinutes).toBe(61)
    expect(instance.lastPlayed).not.toBe('暂无记录')
    expect(instance.lastOutcome).toBe('crashed')
  })

  it('尚无游玩记录时显示「暂无记录」，缺失统计字段回落为 0', () => {
    const instance = toInstance(storedInstance({
      playTimeSeconds: 0,
      lastPlayedMs: 0,
      lastOutcome: undefined,
      modsCount: undefined,
      shaderCount: undefined,
      resourcePackCount: undefined,
    }) as never)
    expect(instance.playTimeMinutes).toBe(0)
    expect(instance.lastPlayed).toBe('暂无记录')
    expect(instance.modsCount).toBe(0)
    expect(instance.shaderCount).toBe(0)
    expect(instance.resourcePackCount).toBe(0)
  })
})
