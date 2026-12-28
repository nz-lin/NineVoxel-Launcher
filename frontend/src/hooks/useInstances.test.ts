import { act, renderHook, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'

const list = vi.fn()
const select = vi.fn()

vi.mock('../services/instance', () => ({
  instanceService: {
    list: (...args: unknown[]) => list(...args),
    select: (...args: unknown[]) => select(...args),
  },
}))

import {
  INSTANCE_POLL_INTERVAL_MS,
  VERIFICATION_POLL_INTERVAL_MS,
  useInstances,
} from './useInstances'

/** 构造一个最小实例视图。 */
function makeInstance(overrides: Partial<Instance> = {}): Instance {
  return {
    id: 'inst-a',
    name: '实例 A',
    mcVersion: '1.21.1',
    loader: 'fabric',
    loaderVersion: '0.20.1',
    partition: '默认分组',
    icon: '🟩',
    playTimeMinutes: 0,
    lastPlayed: '暂无记录',
    javaVersion: 'Java 17',
    memoryMode: 'global',
    memoryMb: 0,
    jvmMode: 'global',
    jvmArgs: '',
    javaMode: 'global',
    modsCount: 0,
    description: '',
    isFavorite: false,
    status: 'ready',
    folderPath: 'instances/inst-a/.minecraft',
    isolatedDirectory: true,
    installationState: 'installed',
    installationProgress: 1,
    verificationStatus: 'unknown',
    ...overrides,
  }
}

/** 等待当前挂起的微任务刷新。 */
async function flush() {
  await act(async () => {
    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
  })
}

describe('useInstances 加载、错误与轮询', () => {
  beforeEach(() => {
    vi.useRealTimers()
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('首次加载成功：初始 loading 为 true，返回后显示实例并清零 loading', async () => {
    list.mockResolvedValue({ items: [makeInstance()], selectedInstanceId: 'inst-a' })
    const { result } = renderHook(() => useInstances())
    expect(result.current.loading).toBe(true)
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.instances).toHaveLength(1)
    expect(result.current.selectedId).toBe('inst-a')
    expect(result.current.error).toBeNull()
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('读取失败：loading 结束并显示可读错误；手动 reload 成功后清除错误', async () => {
    list.mockRejectedValueOnce({ code: 'APP_STATE_001', message: '实例列表读取失败：索引损坏' })
    const { result } = renderHook(() => useInstances())
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.error).toBe('实例列表读取失败：索引损坏')
    expect(result.current.instances).toEqual([])
    expect(result.current.error).not.toContain('[object Object]')
    expect(result.current.error).not.toContain('undefined')

    list.mockResolvedValueOnce({ items: [makeInstance()], selectedInstanceId: 'inst-a' })
    await act(async () => {
      await result.current.reload()
    })
    await flush()
    expect(result.current.error).toBeNull()
    expect(result.current.instances).toHaveLength(1)
    expect(result.current.loading).toBe(false)
  })

  it('慢列表不会因固定超时被误报失败，请求完成后正常展示', async () => {
    vi.useFakeTimers()
    let resolveList: ((value: { items: ReturnType<typeof makeInstance>[]; selectedInstanceId: string }) => void) | undefined
    list.mockReturnValue(new Promise((resolve) => { resolveList = resolve }))
    const { result } = renderHook(() => useInstances())
    expect(result.current.loading).toBe(true)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(60_000)
    })
    await flush()
    expect(result.current.loading).toBe(true)
    expect(result.current.error).toBeNull()
    expect(result.current.instances).toEqual([])

    await act(async () => {
      resolveList?.({ items: [makeInstance()], selectedInstanceId: 'inst-a' })
      await flush()
    })
    await flush()
    expect(result.current.error).toBeNull()
    expect(result.current.loading).toBe(false)
    expect(result.current.instances).toHaveLength(1)
  })

  it('空列表：loading 结束、无错误、实例为空数组', async () => {
    list.mockResolvedValue({ items: [], selectedInstanceId: '' })
    const { result } = renderHook(() => useInstances())
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.instances).toEqual([])
    expect(result.current.error).toBeNull()
  })

  it('纯后台核验只做低频轮询，安装中保持高频轮询', async () => {
    vi.useFakeTimers()
    list
      .mockResolvedValueOnce({
        items: [makeInstance({ verificationStatus: 'unknown', verificationInProgress: true })],
        selectedInstanceId: 'inst-a',
      })
      .mockResolvedValueOnce({
        items: [makeInstance({ verificationStatus: 'ok', verificationInProgress: false })],
        selectedInstanceId: 'inst-a',
      })
    const { result } = renderHook(() => useInstances())
    await flush()
    expect(result.current.instances[0].verificationInProgress).toBe(true)
    expect(list).toHaveBeenCalledTimes(1)

    // 纯后台核验不再使用安装的 800ms 高频轮询。
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INSTANCE_POLL_INTERVAL_MS * 2)
    })
    expect(list).toHaveBeenCalledTimes(1)
    // 到达低频间隔后重新读取并更新为 ok。
    await act(async () => {
      await vi.advanceTimersByTimeAsync(VERIFICATION_POLL_INTERVAL_MS - INSTANCE_POLL_INTERVAL_MS * 2)
    })
    await flush()
    expect(result.current.instances[0].verificationStatus).toBe('ok')
    expect(result.current.instances[0].verificationInProgress).toBe(false)
    expect(list).toHaveBeenCalledTimes(2)

    // 核验结束后不再轮询。
    await act(async () => {
      await vi.advanceTimersByTimeAsync(VERIFICATION_POLL_INTERVAL_MS * 2)
    })
    expect(list).toHaveBeenCalledTimes(2)

    // installing 状态也会轮询。
    list.mockResolvedValueOnce({
      items: [makeInstance({ installationState: 'installing', installationProgress: 0.5 })],
      selectedInstanceId: 'inst-a',
    })
    await act(async () => {
      await result.current.reload()
    })
    await flush()
    expect(result.current.instances[0].installationState).toBe('installing')
    const before = list.mock.calls.length
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INSTANCE_POLL_INTERVAL_MS)
    })
    await flush()
    expect(list.mock.calls.length).toBe(before + 1)
  })

  it('损坏/不完整状态原样返回给界面，不被钩子改写为已安装', async () => {
    list.mockResolvedValue({
      items: [
        makeInstance({
          installationState: 'damaged',
          verificationStatus: 'damaged',
          verificationProblemCount: 2,
        }),
      ],
      selectedInstanceId: 'inst-a',
    })
    const { result } = renderHook(() => useInstances())
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.instances[0].installationState).toBe('damaged')
    expect(result.current.instances[0].verificationProblemCount).toBe(2)
  })

  it('已有数据时轮询刷新不会把 loading 重新置为 true', async () => {
    vi.useFakeTimers()
    list
      .mockResolvedValueOnce({
        items: [makeInstance({ installationState: 'installing', installationProgress: 0.2 })],
        selectedInstanceId: 'inst-a',
      })
      .mockImplementationOnce(() => new Promise(() => {}))
    const { result } = renderHook(() => useInstances())
    await flush()
    expect(result.current.loading).toBe(false)
    await act(async () => {
      await vi.advanceTimersByTimeAsync(INSTANCE_POLL_INTERVAL_MS)
    })
    expect(result.current.loading).toBe(false)
  })

  it('手动刷新合并进行中的列表读取，并在结束后串行补读一次', async () => {
    let resolveList: ((value: { items: Instance[]; selectedInstanceId: string }) => void) | undefined
    list.mockReturnValueOnce(new Promise((resolve) => { resolveList = resolve }))
    list.mockResolvedValue({ items: [makeInstance()], selectedInstanceId: 'inst-a' })
    const { result } = renderHook(() => useInstances())
    const first = result.current.reload()
    const second = result.current.reload()
    expect(list).toHaveBeenCalledTimes(1)
    resolveList?.({ items: [makeInstance()], selectedInstanceId: 'inst-a' })
    await act(async () => { await Promise.all([first, second]) })
    expect(list).toHaveBeenCalledTimes(2)
    expect(result.current.instances).toHaveLength(1)
  })
})

describe('useInstances 选择当前实例', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('选择成功时直接应用后端返回的列表与选中项', async () => {
    const first = makeInstance({ id: 'inst-a', name: '实例 A' })
    const second = makeInstance({ id: 'inst-b', name: '实例 B' })
    list.mockResolvedValue({ items: [first, second], selectedInstanceId: first.id })
    select.mockResolvedValue({ items: [first, second], selectedInstanceId: second.id })
    const { result } = renderHook(() => useInstances())
    await waitFor(() => expect(result.current.loading).toBe(false))

    await act(async () => {
      await result.current.select(second.id)
    })

    expect(select).toHaveBeenCalledWith(second.id)
    expect(result.current.selectedId).toBe(second.id)
    expect(result.current.instances.map(item => item.id)).toEqual([first.id, second.id])
    expect(result.current.error).toBeNull()
  })

  it('选择失败时保留原选中项并把错误交给调用方', async () => {
    const first = makeInstance({ id: 'inst-a' })
    list.mockResolvedValue({ items: [first], selectedInstanceId: first.id })
    select.mockRejectedValue({ code: 'INSTANCE_NOT_FOUND', message: '实例不存在' })
    const { result } = renderHook(() => useInstances())
    await waitFor(() => expect(result.current.loading).toBe(false))

    await expect(result.current.select('inst-missing')).rejects.toMatchObject({ message: '实例不存在' })
    expect(result.current.selectedId).toBe(first.id)
    expect(result.current.instances).toHaveLength(1)
  })
})
