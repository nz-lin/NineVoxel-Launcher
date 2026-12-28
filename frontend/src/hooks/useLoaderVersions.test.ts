import { renderHook } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { MOD_LOADER_OPTIONS } from '../types/loader'

const listLoaderVersions = vi.hoisted(() => vi.fn())

vi.mock('../services/loader', () => ({ listLoaderVersions }))

import { useLoaderAvailability } from './useLoaderVersions'

beforeEach(() => {
  listLoaderVersions.mockReset()
})

describe('useLoaderAvailability', () => {
  it('未选择 Minecraft 版本时不查询，状态为 idle', () => {
    const { result } = renderHook(() => useLoaderAvailability(''))

    expect(listLoaderVersions).not.toHaveBeenCalled()
    expect(result.current.loading).toBe(false)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value]).toEqual({ status: 'idle', error: null })
    }
  })

  it('已知版本立即按构建期快照给出可用性，不等待加载器请求', () => {
    const { result } = renderHook(() => useLoaderAvailability('1.7.10'))

    expect(listLoaderVersions).not.toHaveBeenCalled()
    expect(result.current.loading).toBe(false)
    expect(result.current.known).toBe(true)
    expect(result.current.statuses.forge.status).toBe('available')
    for (const loader of ['fabric', 'quilt', 'neoforge'] as const) {
      expect(result.current.statuses[loader].status).toBe('unsupported')
    }
  })

  it('快照明确标记不支持 Forge 的 1.5.1 立即反馈不可用', () => {
    const { result } = renderHook(() => useLoaderAvailability('1.5.1'))

    expect(result.current.known).toBe(true)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('unsupported')
    }
    expect(listLoaderVersions).not.toHaveBeenCalled()
  })

  it('Forge 1.5.2 在快照中支持后立即可用，不等待网络', () => {
    const { result } = renderHook(() => useLoaderAvailability('1.5.2'))

    expect(result.current.statuses.forge.status).toBe('available')
    expect(result.current.loading).toBe(false)
    expect(listLoaderVersions).not.toHaveBeenCalled()
  })

  it('快照未知的新版本返回 unknown，不禁用加载器且不发探测请求', () => {
    const { result } = renderHook(() => useLoaderAvailability('99.0-future'))

    expect(result.current.known).toBe(false)
    expect(result.current.loading).toBe(false)
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('unknown')
    }
    expect(listLoaderVersions).not.toHaveBeenCalled()
  })

  it('切换版本后立即切换为对应快照状态', () => {
    const { result, rerender } = renderHook(
      ({ version }: { version: string }) => useLoaderAvailability(version),
      { initialProps: { version: '1.7.10' } },
    )
    expect(result.current.statuses.fabric.status).toBe('unsupported')
    expect(result.current.statuses.forge.status).toBe('available')

    rerender({ version: '99.0-future' })
    for (const option of MOD_LOADER_OPTIONS) {
      expect(result.current.statuses[option.value].status).toBe('unknown')
    }
    expect(listLoaderVersions).not.toHaveBeenCalled()
  })
})
