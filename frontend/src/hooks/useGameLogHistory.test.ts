import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { GameLogLineResult, GameLogQueryResult } from '../types/launch'

const fetchGameLogHistory = vi.fn()
const fetchGameLogHistoryPage = vi.fn()

vi.mock('../services/launch', () => ({
  fetchGameLogHistory: (...args: unknown[]) => fetchGameLogHistory(...args),
  fetchGameLogHistoryPage: (...args: unknown[]) => fetchGameLogHistoryPage(...args),
}))

import { useGameLogHistoryFiles, useGameLogHistoryPage } from './useGameLogHistory'

/** 构造一行历史日志。 */
function makeLine(sequence: number, text: string): GameLogLineResult {
  return { sequence, timestampMs: 1_700_000_000_000 + sequence, stream: 'stdout', text }
}

/** 构造一页历史日志查询结果。 */
function makePage(overrides: Partial<GameLogQueryResult> = {}): GameLogQueryResult {
  return {
    lines: [],
    nextBeforeMs: 0,
    nextBeforeSeq: 0,
    totalLines: 0,
    droppedLines: 0,
    hasMore: false,
    errorCode: '',
    errorMessage: '',
    ...overrides,
  }
}

describe('useGameLogHistoryFiles 历史文件列表', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('启用时读取文件列表，关闭时清空且不请求', async () => {
    fetchGameLogHistory.mockResolvedValue({
      files: [
        { name: 'game-bbbb2222-20261231.log', modifiedAtMs: 2000, sizeBytes: 2048 },
        { name: 'game-aaaa1111-20261230.log', modifiedAtMs: 1000, sizeBytes: 1024 },
      ],
      errorCode: '',
      errorMessage: '',
    })

    const { result, rerender } = renderHook(({ enabled }) => useGameLogHistoryFiles(enabled), {
      initialProps: { enabled: true },
    })
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.files.map((file) => file.name)).toEqual([
      'game-bbbb2222-20261231.log',
      'game-aaaa1111-20261230.log',
    ])

    rerender({ enabled: false })
    expect(result.current.files).toHaveLength(0)
    expect(fetchGameLogHistory).toHaveBeenCalledTimes(1)
  })
})

describe('useGameLogHistoryPage 历史日志分页', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('首屏读取最新一页并按正序展示，加载更早时按行号游标前置', async () => {
    fetchGameLogHistoryPage
      .mockResolvedValueOnce(makePage({
        lines: [makeLine(3, '[12:00:00] [main/INFO]: c'), makeLine(2, '[12:00:00] [main/ERROR]: b')],
        nextBeforeSeq: 2,
        totalLines: 3,
        hasMore: true,
      }))
      .mockResolvedValueOnce(makePage({
        lines: [makeLine(1, '[12:00:00] [main/WARN]: a')],
        nextBeforeSeq: 1,
        totalLines: 3,
        hasMore: false,
      }))

    const { result } = renderHook(() => useGameLogHistoryPage('game-aaaa1111-20261231.log', true))
    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(fetchGameLogHistoryPage).toHaveBeenCalledWith({
      name: 'game-aaaa1111-20261231.log',
      beforeSeq: 0,
      limit: 1000,
    })
    expect(result.current.entries.map((entry) => entry.level)).toEqual(['ERROR', 'INFO'])
    expect(result.current.totalLines).toBe(3)
    expect(result.current.hasMore).toBe(true)

    await act(async () => {
      await result.current.loadOlder()
    })
    expect(fetchGameLogHistoryPage).toHaveBeenLastCalledWith({
      name: 'game-aaaa1111-20261231.log',
      beforeSeq: 2,
      limit: 1000,
    })
    expect(result.current.entries.map((entry) => entry.message.split(': ').pop())).toEqual(['a', 'b', 'c'])
    expect(result.current.hasMore).toBe(false)
  })

  it('切换文件时重新从第一页读取', async () => {
    fetchGameLogHistoryPage.mockImplementation(async (request: { name: string }) => makePage({
      lines: [makeLine(1, `[12:00:00] [main/INFO]: ${request.name}`)],
      nextBeforeSeq: 1,
      totalLines: 1,
    }))

    const { result, rerender } = renderHook(
      ({ fileName }) => useGameLogHistoryPage(fileName, true),
      { initialProps: { fileName: 'game-aaaa1111-20261230.log' } },
    )
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.entries[0].message).toContain('game-aaaa1111-20261230.log')

    rerender({ fileName: 'game-bbbb2222-20261231.log' })
    await waitFor(() => expect(result.current.entries[0]?.message).toContain('game-bbbb2222-20261231.log'))
    expect(fetchGameLogHistoryPage).toHaveBeenLastCalledWith({
      name: 'game-bbbb2222-20261231.log',
      beforeSeq: 0,
      limit: 1000,
    })
  })
})
