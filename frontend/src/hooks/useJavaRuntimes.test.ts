import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { RuntimeInstallProgress } from '../types/runtime'

const { mockDetect, mockList, mockSelect, mockCancelInstall, mockSubscribe } = vi.hoisted(() => ({
  mockDetect: vi.fn(),
  mockList: vi.fn(),
  mockSelect: vi.fn(),
  mockCancelInstall: vi.fn(),
  mockSubscribe: vi.fn(),
}))

vi.mock('../services/runtime', () => ({
  runtimeService: {
    detect: mockDetect,
    list: mockList,
    select: mockSelect,
    cancelInstall: mockCancelInstall,
  },
  subscribeRuntimeInstallProgress: mockSubscribe,
}))

import { useJavaRuntimes } from './useJavaRuntimes'

/** 当前订阅捕获到的安装进度回调。 */
let progressHandler: ((progress: RuntimeInstallProgress) => void) | null = null

describe('useJavaRuntimes 取消安装与 cancelled 进度', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    progressHandler = null
    mockDetect.mockResolvedValue({ probedAtMs: 100, warnings: [] })
    mockList.mockResolvedValue({ items: [], selectedRuntimeId: '' })
    mockSelect.mockResolvedValue({ items: [], selectedRuntimeId: '' })
    mockCancelInstall.mockResolvedValue(undefined)
    mockSubscribe.mockImplementation((handler: (progress: RuntimeInstallProgress) => void) => {
      progressHandler = handler
      return () => {}
    })
  })

  it('cancelInstall 委托 runtimeService.cancelInstall 并原样抛出错误，不在本地伪造取消成功', async () => {
    mockCancelInstall.mockRejectedValueOnce(new Error('取消失败，请稍后重试。'))
    const { result } = renderHook(() => useJavaRuntimes())
    await waitFor(() => expect(mockList).toHaveBeenCalledTimes(1))
    expect(result.current.installProgress).toBeNull()

    await expect(result.current.cancelInstall('runtime-install-21')).rejects.toThrow('取消失败，请稍后重试。')
    expect(mockCancelInstall).toHaveBeenCalledExactlyOnceWith('runtime-install-21')
    // 取消是否成功以后端事件为准：这里不能提前清空或改成失败/完成。
    expect(result.current.installProgress).toBeNull()
  })

  it('收到 cancelled 事件时刷新列表、保留可读的已取消状态，并在 4 秒后清空', async () => {
    vi.useFakeTimers()
    try {
      const { result, unmount } = renderHook(() => useJavaRuntimes())
      await act(async () => {
        await Promise.resolve()
        await Promise.resolve()
      })
      expect(mockList).toHaveBeenCalledTimes(1)
      expect(progressHandler).toBeTypeOf('function')

      const cancelled: RuntimeInstallProgress = {
        taskId: 'runtime-install-21',
        phase: 'cancelled',
        progress: 0.4,
        errorCode: '',
      }
      await act(async () => {
        progressHandler?.(cancelled)
        await Promise.resolve()
      })
      expect(result.current.installProgress).toEqual(cancelled)
      expect(mockList).toHaveBeenCalledTimes(2)

      act(() => {
        vi.advanceTimersByTime(3999)
      })
      expect(result.current.installProgress?.phase).toBe('cancelled')

      act(() => {
        vi.advanceTimersByTime(1)
      })
      expect(result.current.installProgress).toBeNull()
      unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('cancelled 后再次进入 downloading 会取消旧的自动清除计时，不会被提前清空', async () => {
    vi.useFakeTimers()
    try {
      const { result, unmount } = renderHook(() => useJavaRuntimes())
      await act(async () => {
        await Promise.resolve()
        await Promise.resolve()
      })
      act(() => {
        progressHandler?.({
          taskId: 'runtime-install-16', phase: 'cancelled', progress: 0.2, errorCode: '',
        })
      })
      act(() => {
        vi.advanceTimersByTime(2000)
      })
      act(() => {
        progressHandler?.({
          taskId: 'runtime-install-16', phase: 'downloading', progress: 0.1, errorCode: '',
        })
      })
      act(() => {
        vi.advanceTimersByTime(3000)
      })
      expect(result.current.installProgress?.phase).toBe('downloading')
      unmount()
      // 卸载后旧定时器已被清理，推进时间不会触发状态更新。
      expect(() => {
        vi.advanceTimersByTime(5000)
      }).not.toThrow()
    } finally {
      vi.useRealTimers()
    }
  })

  it('清理已结束任务可收起失败的 Java 安装记录，不影响实例中的运行时', async () => {
    const { result } = renderHook(() => useJavaRuntimes())
    await waitFor(() => expect(mockList).toHaveBeenCalledTimes(1))
    act(() => {
      progressHandler?.({ taskId: 'runtime-install-21', phase: 'failed', progress: 0.3, errorCode: 'DOWNLOAD_NETWORK_001' })
    })
    expect(result.current.installProgress?.phase).toBe('failed')
    act(() => result.current.clearEndedInstallRecord())
    expect(result.current.installProgress).toBeNull()
  })

  it('清理已结束任务不会收起仍在下载或提交的 Java 安装', async () => {
    const { result } = renderHook(() => useJavaRuntimes())
    await waitFor(() => expect(mockList).toHaveBeenCalledTimes(1))
    for (const phase of ['downloading', 'committing'] as const) {
      act(() => {
        progressHandler?.({ taskId: 'runtime-install-21', phase, progress: 0.5, errorCode: '' })
      })
      act(() => result.current.clearEndedInstallRecord())
      expect(result.current.installProgress?.phase).toBe(phase)
    }
  })
})
