import { useCallback, useEffect, useRef, useState } from 'react'
import type { LogEntry } from '../types/launcher'
import type { GameLogLineResult } from '../types/launch'
import { fetchGameLog, subscribeLaunchLogAppended } from '../services/launch'
import { toAppError } from '../services/errors'
import { toGameLogEntry } from '../utils/gameLogFormat'

const GAME_LOG_PAGE_SIZE = 1000

export interface GameLogState {
  entries: LogEntry[]
  loading: boolean
  loadingMore: boolean
  error: string | null
  droppedLines: number
  hasMore: boolean
  /** 实时通道环形缓冲里的总行数；用于展示已加载进度。 */
  totalLines: number
  reload: () => Promise<void>
  loadOlder: () => Promise<void>
  clear: () => void
}

/**
 * Read real Minecraft process output. Snapshot reads recover from lost events;
 * `launch.log.appended.v1` only provides incremental lines.
 *
 * The two paths can overlap when a snapshot is in flight. Every line carries a
 * channel-local sequence, so the hook can merge buffered events without
 * rendering duplicate rows. Paging uses the same sequence as cursor: timestamps
 * only have millisecond precision and would skip lines sharing a millisecond.
 */
export function useGameLog(launchId: string): GameLogState {
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [droppedLines, setDroppedLines] = useState(0)
  const [hasMore, setHasMore] = useState(false)
  const [totalLines, setTotalLines] = useState(0)
  const nextBeforeSeqRef = useRef(0)
  const fallbackSequenceRef = useRef(0)
  const seenSequencesRef = useRef<Set<number>>(new Set())
  const seenEventsRef = useRef<Set<string>>(new Set())
  const pendingLinesRef = useRef<GameLogLineResult[]>([])
  const syncingRef = useRef(false)
  const loadingMoreRef = useRef(false)
  const generationRef = useRef(0)
  const currentLaunchIdRef = useRef('')
  const mountedRef = useRef(false)

  const takeUnseen = useCallback((lines: GameLogLineResult[]): GameLogLineResult[] => {
    const fresh: GameLogLineResult[] = []
    for (const line of lines) {
      if (line.sequence > 0) {
        if (seenSequencesRef.current.has(line.sequence)) continue
        seenSequencesRef.current.add(line.sequence)
      }
      fresh.push(line)
    }
    return fresh
  }, [])

  const toEntries = useCallback((lines: GameLogLineResult[]): LogEntry[] => {
    return lines.map((line) => toGameLogEntry(line, ++fallbackSequenceRef.current, 'game'))
  }, [])

  const appendLines = useCallback((lines: GameLogLineResult[]) => {
    const fresh = takeUnseen(lines)
    if (fresh.length === 0) return
    const appended = toEntries(fresh)
    setEntries((current) => [...current, ...appended])
  }, [takeUnseen, toEntries])

  const reload = useCallback(async () => {
    const launchChanged = currentLaunchIdRef.current !== launchId
    if (launchChanged) {
      currentLaunchIdRef.current = launchId
      seenSequencesRef.current = new Set()
      seenEventsRef.current = new Set()
      pendingLinesRef.current = []
      fallbackSequenceRef.current = 0
      nextBeforeSeqRef.current = 0
      setEntries([])
      setDroppedLines(0)
      setHasMore(false)
      setTotalLines(0)
    }

    if (!launchId) {
      syncingRef.current = false
      setLoading(false)
      setError(null)
      return
    }

    const generation = ++generationRef.current
    syncingRef.current = true
    pendingLinesRef.current = []
    setLoading(true)
    setError(null)
    try {
      const result = await fetchGameLog({
        launchId,
        beforeMs: 0,
        beforeSeq: 0,
        limit: GAME_LOG_PAGE_SIZE,
      })
      if (!mountedRef.current || generation !== generationRef.current) return

      const ordered = result.lines.slice().reverse()
      seenSequencesRef.current = new Set()
      fallbackSequenceRef.current = 0
      const snapshotEntries = toEntries(takeUnseen(ordered))

      // Lines emitted while the snapshot request was in flight may or may not
      // already be present in the snapshot. Merge only unseen sequences.
      const pending = takeUnseen(pendingLinesRef.current)
      pendingLinesRef.current = []

      setEntries([...snapshotEntries, ...toEntries(pending)])
      setDroppedLines(result.droppedLines)
      setHasMore(result.hasMore)
      setTotalLines(result.totalLines)
      nextBeforeSeqRef.current = result.nextBeforeSeq
    } catch (cause) {
      if (!mountedRef.current || generation !== generationRef.current) return
      // A failed refresh must not discard live lines that arrived meanwhile.
      appendLines(pendingLinesRef.current)
      pendingLinesRef.current = []
      setError(toAppError(cause).message)
    } finally {
      if (generation === generationRef.current) syncingRef.current = false
      if (mountedRef.current && generation === generationRef.current) setLoading(false)
    }
  }, [appendLines, launchId, takeUnseen, toEntries])

  useEffect(() => {
    mountedRef.current = true
    void reload()
    return () => {
      mountedRef.current = false
    }
  }, [reload])

  useEffect(() => {
    const unsubscribe = subscribeLaunchLogAppended((event) => {
      const payload = event.payload
      if (!launchId || payload.launchId !== launchId) return
      if (event.eventId && seenEventsRef.current.has(event.eventId)) return
      if (event.eventId) seenEventsRef.current.add(event.eventId)
      setDroppedLines(payload.droppedLines)
      if (syncingRef.current) {
        pendingLinesRef.current.push(...payload.lines)
        return
      }
      // 缓冲总行数随增量同步增长：已加载数 + 新到的行数不会超过它太多，
      // 这里只在后端快照里读取准确值，不在前端估算。
      appendLines(payload.lines)
    })
    return unsubscribe
  }, [appendLines, launchId])

  const loadOlder = useCallback(async () => {
    if (!launchId || loadingMoreRef.current || !hasMore || nextBeforeSeqRef.current <= 0 || syncingRef.current) return
    const generation = generationRef.current
    loadingMoreRef.current = true
    setLoadingMore(true)
    try {
      const result = await fetchGameLog({
        launchId,
        beforeMs: 0,
        beforeSeq: nextBeforeSeqRef.current,
        limit: GAME_LOG_PAGE_SIZE,
      })
      if (!mountedRef.current || generation !== generationRef.current) return
      const older = takeUnseen(result.lines.slice().reverse())
      if (older.length > 0) {
        const olderEntries = toEntries(older)
        setEntries((current) => [...olderEntries, ...current])
      }
      setDroppedLines(result.droppedLines)
      setHasMore(result.hasMore)
      setTotalLines(result.totalLines)
      nextBeforeSeqRef.current = result.nextBeforeSeq
      setError(null)
    } catch (cause) {
      if (mountedRef.current && generation === generationRef.current) {
        setError(toAppError(cause).message)
      }
    } finally {
      loadingMoreRef.current = false
      if (mountedRef.current && generation === generationRef.current) setLoadingMore(false)
    }
  }, [hasMore, launchId, takeUnseen, toEntries])

  const clear = useCallback(() => {
    setEntries([])
    setError(null)
    // 清空的是当前显示：翻页状态一并重置，避免清空后还能把旧行“加载更早”回来。
    setHasMore(false)
    setTotalLines(0)
    nextBeforeSeqRef.current = 0
  }, [])

  return { entries, loading, loadingMore, error, droppedLines, hasMore, totalLines, reload, loadOlder, clear }
}
