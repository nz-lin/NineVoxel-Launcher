import { beforeEach, describe, expect, it, vi } from 'vitest'

const mocks = vi.hoisted(() => ({
  batchUpdate: vi.fn(),
  batchDelete: vi.fn(),
  batchCreate: vi.fn(),
  clearEndedInstallationTasks: vi.fn(),
}))
const { batchUpdate, batchDelete } = mocks

vi.mock('@wailsio/runtime', () => ({ Events: { On: vi.fn(() => () => {}) } }))
vi.mock('../../bindings/example.com/ninevoxel/launcher/internal/instance', () => ({
  InstanceService: {
    BatchUpdateInstances: (...args: unknown[]) => mocks.batchUpdate(...args),
    BatchDeleteInstances: (...args: unknown[]) => mocks.batchDelete(...args),
    BatchCreateInstances: (...args: unknown[]) => mocks.batchCreate(...args),
    ClearEndedInstallationTasks: (...args: unknown[]) => mocks.clearEndedInstallationTasks(...args),
  },
}))

import { instanceService } from './instance'

function storedInstance(id: string) {
  return {
    id,
    name: '实例',
    mcVersion: '1.21.4',
    loader: 'vanilla',
    loaderVersion: '',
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
    folderPath: 'instances/x/.minecraft',
    createdAtMs: 1,
    modsCount: 0,
  }
}

describe('实例服务批量接口映射', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('批量修改把请求字段传给后端，并逐项保留状态、原因与实例列表', async () => {
    batchUpdate.mockResolvedValue({
      items: [
        { instanceId: 'a', status: 'succeeded' },
        { instanceId: 'b', status: 'skipped', message: '实例正在运行，退出游戏后才能修改内容。' },
      ],
      list: { items: [storedInstance('a'), storedInstance('b')], selectedInstanceId: 'a' },
    })

    const result = await instanceService.batchUpdate(['a', 'b'], { isFavorite: true, partition: '待整理' })

    expect(batchUpdate).toHaveBeenCalledWith({ instanceIds: ['a', 'b'], isFavorite: true, partition: '待整理' })
    expect(result.items).toEqual([
      { instanceId: 'a', status: 'succeeded', message: undefined },
      { instanceId: 'b', status: 'skipped', message: '实例正在运行，退出游戏后才能修改内容。' },
    ])
    expect(result.list.items.map((item) => item.id)).toEqual(['a', 'b'])
    expect(result.list.selectedInstanceId).toBe('a')
  })

  it('批量删除使用独立后端方法并把空 items 归一为空数组', async () => {
    batchDelete.mockResolvedValue({
      items: [{ instanceId: 'a', status: 'failed', message: '实例不存在' }],
      list: { items: [], selectedInstanceId: '' },
    })
    const result = await instanceService.batchDelete(['a'])
    expect(batchDelete).toHaveBeenCalledWith({ instanceIds: ['a'] })
    expect(result.items).toEqual([{ instanceId: 'a', status: 'failed', message: '实例不存在' }])
    expect(result.list.items).toEqual([])
  })

  it('清理已结束任务调用实例服务收起安装记录并返回数量', async () => {
    mocks.clearEndedInstallationTasks.mockResolvedValue(3)
    await expect(instanceService.clearEndedInstallationTasks()).resolves.toBe(3)
    expect(mocks.clearEndedInstallationTasks).toHaveBeenCalledOnce()
  })

  it('批量新建把完整配置传给后端并保留逐项状态与名称', async () => {
    mocks.batchCreate.mockResolvedValue({
      items: [
        { index: 0, name: '1.21.4 · 原版', mcVersion: '1.21.4', loader: 'vanilla', loaderVersion: '', status: 'created', instanceId: 'inst-new', message: '' },
        { index: 1, name: '已有原版', mcVersion: '1.20.1', loader: 'vanilla', loaderVersion: '', status: 'skipped', instanceId: '', message: '已存在相同游戏版本与加载器的实例' },
      ],
      created: 1, skipped: 1, failed: 0,
    })
    const result = await instanceService.batchCreate([{
      name: '1.21.4 · 原版', mcVersion: '1.21.4', loader: 'vanilla', loaderVersion: '', partition: '全版本', icon: '🟩',
      memoryMode: 'global', memoryMb: 0, jvmMode: 'global', jvmArgs: '', javaMode: 'global', description: '', isFavorite: false,
    }])
    expect(mocks.batchCreate).toHaveBeenCalledWith({ items: [expect.objectContaining({
      name: '1.21.4 · 原版', mcVersion: '1.21.4', loader: 'vanilla', loaderVersion: '', partition: '全版本', customJavaPath: '', customJavaRuntimeId: '',
    })] })
    expect(result.created).toBe(1)
    expect(result.items[0]).toMatchObject({ status: 'created', instanceId: 'inst-new', loader: 'vanilla' })
    expect(result.items[1]).toMatchObject({ status: 'skipped', message: '已存在相同游戏版本与加载器的实例' })
  })
})
