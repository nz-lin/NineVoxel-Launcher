import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MOD_LOADER_OPTIONS, type LoaderVersionList, type ModLoaderType } from '../types/loader'

const listLoaderVersions = vi.hoisted(() => vi.fn())

vi.mock('../services/loader', () => ({ listLoaderVersions }))

import { useLoaderAvailability } from './useLoaderVersions'

/** 构造一个与官方接口同形的加载器版本列表。 */
function catalog(loader: ModLoaderType, minecraftVersion: string, versions: string[]): LoaderVersionList {
  return {
    loader,
    minecraftVersion,
    versions: versions.map((version) => ({ version, stable: true, recommended: false })),
    recommended: versions[0] ?? '',
    stale: false,
  }
}

/** 手动控制请求完成时机，用于验证加载中与过期响应。 */
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

beforeEach(() => {
  listLoaderVersions.mockReset()
})

describe('useLoaderAvailability', () => {
  it('未选择 Minecraft 版本时不请求，状态为 idle', () => {
    const { result } = renderHook(() => useLoaderAvailability(''))

    expect(listLoaderVersions).not.toHaveBeenCalled()
    expect(result.current.loading).toBe(false)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value]).toEqual({ status: 'idle', error: null })
    }
  })

  it('并发查询四个加载器，并区分可用、明确不支持与请求失败', async () => {
    const gates = new Map<ModLoaderType, ReturnType<typeof deferred<LoaderVersionList>>>()
    listLoaderVersions.mockImplementation((loader: ModLoaderType) => {
      const gate = deferred<LoaderVersionList>()
      gates.set(loader, gate)
      return gate.promise
    })
    const { result } = renderHook(() => useLoaderAvailability('1.7.10'))

    expect(listLoaderVersions).toHaveBeenCalledTimes(4)
    expect(new Set(listLoaderVersions.mock.calls.map(([loader]) => loader)))
      .toEqual(new Set(['fabric', 'quilt', 'forge', 'neoforge']))
    expect(result.current.loading).toBe(true)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('loading')
    }

    await act(async () => {
      gates.get('forge')!.resolve(catalog('forge', '1.7.10', ['10.13.4.1614']))
    })
    expect(result.current.statuses.forge).toEqual({ status: 'available', error: null })
    expect(result.current.statuses.fabric.status).toBe('loading')
    expect(result.current.loading).toBe(true)

    await act(async () => {
      gates.get('fabric')!.resolve(catalog('fabric', '1.7.10', []))
      gates.get('quilt')!.reject(new Error('Quilt 请求失败'))
      gates.get('neoforge')!.resolve(catalog('neoforge', '1.7.10', []))
    })

    expect(result.current.statuses.fabric).toEqual({ status: 'unsupported', error: null })
    expect(result.current.statuses.neoforge).toEqual({ status: 'unsupported', error: null })
    expect(result.current.statuses.quilt).toEqual({ status: 'error', error: 'Quilt 请求失败' })
    expect(result.current.loading).toBe(false)
  })

  it('切换版本后只采纳新版本的响应，过期结果不覆盖', async () => {
    const calls: Array<{ loader: ModLoaderType; version: string; gate: ReturnType<typeof deferred<LoaderVersionList>> }> = []
    listLoaderVersions.mockImplementation((loader: ModLoaderType, version: string) => {
      const gate = deferred<LoaderVersionList>()
      calls.push({ loader, version, gate })
      return gate.promise
    })
    const { result, rerender } = renderHook(
      ({ version }: { version: string }) => useLoaderAvailability(version),
      { initialProps: { version: '1.7.10' } },
    )
    expect(calls.length).toBe(4)
    const staleCalls = calls.slice()

    rerender({ version: '1.20.1' })
    expect(calls.length).toBe(8)
    expect(calls.slice(4).every((call) => call.version === '1.20.1')).toBe(true)
    expect(result.current.loading).toBe(true)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('loading')
    }

    await act(async () => {
      for (const call of calls.slice(4)) call.gate.resolve(catalog(call.loader, call.version, ['1.0.0']))
    })
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('available')
    }
    expect(result.current.loading).toBe(false)

    await act(async () => {
      for (const call of staleCalls) call.gate.resolve(catalog(call.loader, call.version, []))
    })
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('available')
    }
    expect(result.current.loading).toBe(false)
  })

  it('reload 会重新并发请求并清除上一次的失败状态', async () => {
    let failFabric = true
    listLoaderVersions.mockImplementation(async (loader: ModLoaderType, version: string) => {
      if (loader === 'fabric' && failFabric) throw new Error('Fabric 暂时失败')
      return catalog(loader, version, loader === 'fabric' ? ['0.15.11'] : [])
    })
    const { result } = renderHook(() => useLoaderAvailability('1.20.1'))

    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.statuses.fabric).toEqual({ status: 'error', error: 'Fabric 暂时失败' })

    failFabric = false
    act(() => { result.current.reload() })

    await waitFor(() => expect(result.current.statuses.fabric.status).toBe('available'))
    expect(result.current.loading).toBe(false)
    expect(listLoaderVersions).toHaveBeenCalledTimes(8)
  })
})
