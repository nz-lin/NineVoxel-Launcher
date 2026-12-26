/**
 * 实例内容安装任务状态钩子。
 *
 * - 首次进入或切换实例时读取一次任务列表；
 * - 订阅后端 `content.task.changed.v1` 事件即时更新进度与终态；
 * - 仅在存在 queued/running 任务时以低频补偿轮询兜底事件丢失，任务结束后停止；
 * - 页面卸载时取消事件监听与轮询；取消任务以 cancelContentTask 返回的快照为准。
 */
import { useCallback, useEffect, useRef, useState } from 'react'
import {
  cancelContentTask,
  getContentTask,
  listContentTasks,
  subscribeContentTaskChanged,
} from '../services/content'
import type { ContentTask } from '../types/content'

/** 仅保留最近 N 条任务，避免长时间运行后占满界面。 */
const MAX_VISIBLE_TASKS = 8
/** 补偿轮询间隔：仅事件丢失时兜底，正常由事件驱动。 */
const FALLBACK_POLL_MS = 2000
/** 查询任务终态快照的间隔（后端取消/提交最终状态需要时间）。 */
const FOLLOW_INTERVAL_MS = 350

function isTaskActive(task: ContentTask): boolean {
  return task.status === 'queued' || task.status === 'running'
}

function sortAndTrim(tasks: ContentTask[]): ContentTask[] {
  return [...tasks]
    .sort((left, right) => left.createdAtMs - right.createdAtMs)
    .slice(-MAX_VISIBLE_TASKS)
}

export interface ContentTasksState {
  /** 当前实例最近的任务（按创建时间升序）。 */
  tasks: ContentTask[]
  /** 把一个任务快照写入/替换到列表。 */
  upsert: (snapshot: ContentTask) => void
  /** 持续获取任务快照直到进入终态（事件丢失时的确定性兜底）。 */
  followTask: (initial: ContentTask) => Promise<ContentTask>
  /** 请求取消并以后端返回快照更新界面；最终状态由 followTask/事件确认。 */
  cancelTask: (taskId: string) => Promise<ContentTask | null>
  /** 主动刷新当前实例任务列表。 */
  refresh: () => Promise<void>
}

export function useContentTasks(instanceId: string): ContentTasksState {
  const [tasks, setTasks] = useState<ContentTask[]>([])
  /** 实例标识的最新值，供异步回调判断是否已切换实例。 */
  const instanceRef = useRef(instanceId)
  instanceRef.current = instanceId

  const upsert = useCallback((snapshot: ContentTask) => {
    if (snapshot.instanceId !== instanceRef.current) return
    setTasks((previous) => {
      const existing = previous.find((item) => item.taskId === snapshot.taskId)
      // 迟到的旧快照不得覆盖已观察到的更新状态。
      if (existing && (existing.sequence ?? 0) > (snapshot.sequence ?? 0)) return previous
      return sortAndTrim([
        ...previous.filter((item) => item.taskId !== snapshot.taskId),
        snapshot,
      ])
    })
  }, [])

  const refresh = useCallback(async () => {
    const target = instanceRef.current
    try {
      const all = await listContentTasks()
      if (instanceRef.current !== target) return
      setTasks(sortAndTrim(all.filter((task) => task.instanceId === target)))
    } catch {
      // 任务列表读取失败不阻断页面其他功能，下一次补偿轮询或事件仍会刷新。
    }
  }, [])

  // 首次读取 + 事件订阅；卸载/切换实例时取消监听并丢弃过期响应。
  useEffect(() => {
    let active = true
    setTasks([])
    void refresh()
    const unsubscribe = subscribeContentTaskChanged((event) => {
      if (!active) return
      const payload = event.payload
      if (payload.instanceId !== instanceRef.current) return
      const incomingSequence = payload.sequence ?? 0
      // 事件载荷用于即时显示阶段/进度；完整快照（结果、尝试次数）异步补齐。
      setTasks((previous) => previous.map((task) => {
        if (task.taskId !== payload.taskId) return task
        const currentSequence = task.sequence ?? 0
        if (incomingSequence > 0 && currentSequence > incomingSequence) return task
        return {
          ...task,
          phase: payload.phase as ContentTask['phase'],
          status: payload.status,
          current: payload.current,
          total: payload.total,
          error: payload.error,
          sequence: Math.max(currentSequence, incomingSequence),
        }
      }))
      void getContentTask(payload.taskId)
        .then((snapshot) => {
          if (active && snapshot.instanceId === instanceRef.current) {
            setTasks((previous) => {
              const existing = previous.find((item) => item.taskId === snapshot.taskId)
              if (existing && (existing.sequence ?? 0) > (snapshot.sequence ?? 0)) return previous
              return sortAndTrim([
                ...previous.filter((item) => item.taskId !== snapshot.taskId),
                snapshot,
              ])
            })
          }
        })
        .catch(() => { /* 任务可能已被清理或接口瞬时失败，保留现有状态 */ })
    })
    return () => {
      active = false
      unsubscribe()
    }
  }, [instanceId, refresh])

  const hasActiveTasks = tasks.some(isTaskActive)
  // 补偿轮询：只有存在活动任务时才启动，进入终态后依赖变化立即清除定时器。
  useEffect(() => {
    if (!hasActiveTasks) return undefined
    const timer = window.setInterval(() => { void refresh() }, FALLBACK_POLL_MS)
    return () => window.clearInterval(timer)
  }, [hasActiveTasks, refresh])

  const followTask = useCallback(async (initial: ContentTask): Promise<ContentTask> => {
    let current = initial
    upsert(current)
    while (isTaskActive(current)) {
      await new Promise<void>((resolve) => window.setTimeout(resolve, FOLLOW_INTERVAL_MS))
      current = await getContentTask(current.taskId)
      upsert(current)
    }
    return current
  }, [upsert])

  const cancelTask = useCallback(async (taskId: string): Promise<ContentTask | null> => {
    try {
      const updated = await cancelContentTask(taskId)
      upsert(updated)
      return updated
    } catch {
      return null
    }
  }, [upsert])

  return { tasks, upsert, followTask, cancelTask, refresh }
}
