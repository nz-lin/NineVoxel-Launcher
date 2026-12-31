import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { GameLogLineResult, GameLogQueryResult } from '../types/launch'

const fetchGameLog = vi.fn()
let eventHandler: ((event: {
  eventId: string
  payload: { launchId: string; lines: GameLogLineResult[]; droppedLines: number }
}) => void) | null = null
const unsubscribe = vi.fn()

vi.mock('../services/launch', () => ({
  fetchGameLog: (...args: unknown[]) => fetchGameLog(...args),
  subscribeLaunchLogAppended: (
    handler: (event: {
      eventId: string
      payload: { launchId: string; lines: GameLogLineResult[]; droppedLines: number }
    }) => void,
  ) => {
    eventHandler = handler
    return unsubscribe
  },
}))

import { useGameLog } from './useGameLog'

/** 构造一行后端日志。 */
function makeLine(sequence: number, text: string, overrides: Partial<GameLogLineResult> = {}): GameLogLineResult {
  return {
    sequence,
    timestampMs: 1_700_000_000_000 + sequence,
    stream: 'stdout',
    text,
    ...overrides,
  }
}

/** 构造一页查询结果。 */
function makeResult(overrides: Partial<GameLogQueryResult> = {}): GameLogQueryResult {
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

describe('useGameLog 实时日志', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    eventHandler = null
  })

  it('快照按时间正序展示，增量事件只追加未见过的序号，级别按日志文本解析', async () => {
    fetchGameLog.mockResolvedValue(makeResult({
      // 后端按时间倒序返回：最新在前。
      lines: [
        makeLine(2, '[12:00:00] [main/WARN]: slow chunk'),
        makeLine(1, '[12:00:00] [main/ERROR]: failed to load'),
      ],
      nextBeforeSeq: 1,
      totalLines: 2,
    }))

    const { result, unmount } = renderHook(() => useGameLog('launch-a'))
    await waitFor(() => expect(result.current.loading).toBe(false))

    expect(result.current.entries.map((entry) => entry.message)).toEqual([
      '[12:00:00] [main/ERROR]: failed to load',
      '[12:00:00] [main/WARN]: slow chunk',
    ])
    expect(result.current.entries.map((entry) => entry.level)).toEqual(['ERROR', 'WARN'])
    expect(result.current.totalLines).toBe(2)

    // 增量事件里混入快照已包含的序号 2：只追加序号 3。
    act(() => {
      eventHandler?.({
        eventId: 'evt-1',
        payload: {
          launchId: 'launch-a',
          lines: [
            makeLine(2, '[12:00:00] [main/WARN]: slow chunk'),
            makeLine(3, '[12:00:00] [Render thread/INFO]: joined world'),
          ],
          droppedLines: 0,
        },
      })
    })
    expect(result.current.entries).toHaveLength(3)
    expect(result.current.entries[2].level).toBe('INFO')

    // 重复投递同一事件不产生重复行。
    act(() => {
      eventHandler?.({
        eventId: 'evt-1',
        payload: { launchId: 'launch-a', lines: [makeLine(3, 'dup')], droppedLines: 0 },
      })
    })
    expect(result.current.entries).toHaveLength(3)

    unmount()
  })

  it('加载更早日志时使用序号游标，并把更早的行前置', async () => {
    fetchGameLog
      .mockResolvedValueOnce(makeResult({
        lines: [
          makeLine(3, '[12:00:00] [main/INFO]: c'),
          makeLine(2, '[12:00:00] [main/INFO]: b'),
        ],
        nextBeforeSeq: 2,
        nextBeforeMs: 1_700_000_000_002,
        totalLines: 3,
        hasMore: true,
      }))
      .mockResolvedValueOnce(makeResult({
        lines: [makeLine(1, '[12:00:00] [main/INFO]: a')],
        nextBeforeSeq: 1,
        totalLines: 3,
        hasMore: false,
      }))

    const { result } = renderHook(() => useGameLog('launch-b'))
    await waitFor(() => expect(result.current.loading).toBe(false))
    expect(result.current.hasMore).toBe(true)

    await act(async () => {
      await result.current.loadOlder()
    })

    expect(fetchGameLog).toHaveBeenCalledTimes(2)
    expect(fetchGameLog.mock.calls[1][0]).toEqual({
      launchId: 'launch-b',
      beforeMs: 0,
      beforeSeq: 2,
      limit: 1000,
    })
    expect(result.current.entries.map((entry) => entry.message.split(': ').pop())).toEqual(['a', 'b', 'c'])
    expect(result.current.hasMore).toBe(false)
  })

  it('清空当前显示后重置分页状态，不能再用“加载更早”把旧行拉回来', async () => {
    fetchGameLog.mockResolvedValue(makeResult({
      lines: [makeLine(3, 'c'), makeLine(2, 'b')],
      nextBeforeSeq: 2,
      totalLines: 3,
      hasMore: true,
    }))

    const { result } = renderHook(() => useGameLog('launch-c'))
    await waitFor(() => expect(result.current.loading).toBe(false))

    act(() => {
      result.current.clear()
    })
    expect(result.current.entries).toHaveLength(0)
    expect(result.current.hasMore).toBe(false)
    expect(result.current.totalLines).toBe(0)

    await act(async () => {
      await result.current.loadOlder()
    })
    expect(fetchGameLog).toHaveBeenCalledTimes(1)
  })
})
