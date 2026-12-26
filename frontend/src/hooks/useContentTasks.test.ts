import { act, renderHook } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ContentTask } from '../types/content'

const listContentTasks = vi.fn()
const getContentTask = vi.fn()
const cancelContentTask = vi.fn()
const subscribeContentTaskChanged = vi.fn()
let eventHandler: ((event: { payload: Record<string, unknown> }) => void) | null = null
const unsubscribeSpy = vi.fn()

vi.mock('../services/content', () => ({
  listContentTasks: (...args: unknown[]) => listContentTasks(...args),
  getContentTask: (...args: unknown[]) => getContentTask(...args),
  cancelContentTask: (...args: unknown[]) => cancelContentTask(...args),
  subscribeContentTaskChanged: (handler: (event: { payload: Record<string, unknown> }) => void) => {
    eventHandler = handler
    return unsubscribeSpy
  },
}))

import { useContentTasks } from './useContentTasks'

const INSTANCE = 'inst-test'

/** 构造一个任务快照。 */
function makeTask(overrides: Partial<ContentTask> = {}): ContentTask {
  return {
    taskId: 'task-1',
    instanceId: INSTANCE,
    projectId: 'ROOT',
    kind: 'mod',
    phase: 'downloading',
    current: 1,
    total: 2,
    status: 'running',
    attempt: 1,
    createdAtMs: 1,
    updatedAtMs: 2,
    ...overrides,
  }
}

/** 等待挂起的 Promise 微任务刷新。 */
async function flush() {
  await act(async () => {
    await Promise.resolve()
    await Promise.resolve()
    await Promise.resolve()
  })
}

describe('useContentTasks 事件与轮询', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    eventHandler = null
    listContentTasks.mockResolvedValue([])
    cancelContentTask.mockResolvedValue(makeTask({ status: 'cancelled', phase: 'downloading', error: '正在取消任务…' }))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('首次读取任务列表，事件驱动进度；活动期间低频补偿轮询，任务结束后停止', async () => {
    const running = makeTask()
    const completed = makeTask({ status: 'success', phase: 'completed', current: 2, result: { files: [], message: '完成' } })
    getContentTask.mockResolvedValueOnce(running).mockResolvedValueOnce(completed)
    const { result, unmount } = renderHook(() => useContentTasks(INSTANCE))
    await flush()
    expect(listContentTasks).toHaveBeenCalledTimes(1)
    expect(eventHandler).not.toBeNull()

    // 收到下载进度事件：即时更新载荷字段，并异步读取完整快照进入任务列表。
    await act(async () => {
      eventHandler?.({
        payload: {
          taskId: 'task-1', instanceId: INSTANCE, projectId: 'ROOT', kind: 'mod',
          phase: 'downloading', status: 'running', current: 1, total: 2, updatedAtMs: 3,
        },
      })
    })
    await flush()
    expect(result.current.tasks).toHaveLength(1)
    expect(result.current.tasks[0].status).toBe('running')
    expect(result.current.tasks[0].total).toBe(2)

    // 有活动任务时，补偿轮询每 2 秒触发一次。
    const callsAfterStart = listContentTasks.mock.calls.length
    await act(async () => { vi.advanceTimersByTime(2100) })
    await flush()
    expect(listContentTasks.mock.calls.length).toBe(callsAfterStart + 1)

    // 终态事件 + 完整快照使 hasActive=false，之后的定时器不再轮询。
    await act(async () => {
      eventHandler?.({
        payload: {
          taskId: 'task-1', instanceId: INSTANCE, projectId: 'ROOT', kind: 'mod',
          phase: 'completed', status: 'success', current: 2, total: 2, updatedAtMs: 5,
        },
      })
    })
    await flush()
    expect(result.current.tasks[0].status).toBe('success')
    const callsAfterFinish = listContentTasks.mock.calls.length
    await act(async () => { vi.advanceTimersByTime(10_000) })
    await flush()
    expect(listContentTasks.mock.calls.length).toBe(callsAfterFinish)

    unmount()
    expect(unsubscribeSpy).toHaveBeenCalledTimes(1)
  })

  it('取消任务以后端返回快照更新，不提前伪造终态', async () => {
    const running = makeTask()
    getContentTask.mockResolvedValue(running)
    const { result } = renderHook(() => useContentTasks(INSTANCE))
    await flush()
    await act(async () => {
      eventHandler?.({
        payload: {
          taskId: 'task-1', instanceId: INSTANCE, projectId: 'ROOT', kind: 'mod',
          phase: 'downloading', status: 'running', current: 1, total: 2, updatedAtMs: 3,
        },
      })
    })
    await flush()
    const updated = makeTask({ status: 'queued', phase: 'downloading', error: '正在取消任务…' })
    cancelContentTask.mockResolvedValueOnce(updated)
    let resultTask: ContentTask | null = null
    await act(async () => {
      resultTask = await result.current.cancelTask('task-1')
    })
    expect(cancelContentTask).toHaveBeenCalledWith('task-1')
    expect(resultTask).toMatchObject({ status: 'queued', error: '正在取消任务…' })
    expect(result.current.tasks.find((task) => task.taskId === 'task-1')?.status).toBe('queued')
  })

  it('按单调序号丢弃迟到的旧事件与旧快照，不回退进度/状态', async () => {
    const running = { ...makeTask({ status: 'running', phase: 'downloading', current: 2, total: 2 }), sequence: 5 }
    const staleQueued = { ...makeTask({ status: 'queued', phase: 'resolving', current: 0, total: 0 }), sequence: 3 }
    getContentTask.mockResolvedValueOnce(running).mockResolvedValueOnce(staleQueued)
    const { result } = renderHook(() => useContentTasks(INSTANCE))
    await flush()
    await act(async () => {
      eventHandler?.({
        payload: {
          taskId: 'task-1', instanceId: INSTANCE, projectId: 'ROOT', kind: 'mod',
          phase: 'downloading', status: 'running', current: 2, total: 2, updatedAtMs: 5, sequence: 5,
        },
      })
    })
    await flush()
    expect(result.current.tasks[0]).toMatchObject({ status: 'running', phase: 'downloading', current: 2, sequence: 5 })

    // 迟到的 queued 事件以及该事件触发的旧快照（sequence 3）都不能覆盖 running(5)。
    await act(async () => {
      eventHandler?.({
        payload: {
          taskId: 'task-1', instanceId: INSTANCE, projectId: 'ROOT', kind: 'mod',
          phase: 'resolving', status: 'queued', current: 0, total: 0, updatedAtMs: 3, sequence: 3,
        },
      })
    })
    await flush()
    expect(result.current.tasks[0]).toMatchObject({ status: 'running', phase: 'downloading', current: 2, sequence: 5 })
  })
})
