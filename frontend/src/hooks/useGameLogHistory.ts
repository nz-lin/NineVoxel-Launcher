import { useCallback, useEffect, useRef, useState } from 'react'
import type { LogEntry } from '../types/launcher'
import type { GameLogHistoryFile } from '../types/launch'
import { fetchGameLogHistory, fetchGameLogHistoryPage } from '../services/launch'
import { toAppError } from '../services/errors'
import { toGameLogEntry } from '../utils/gameLogFormat'

const GAME_LOG_PAGE_SIZE = 1000

/** 历史游戏日志文件列表状态。 */
export interface GameLogHistoryFilesState {
  files: GameLogHistoryFile[]
  loading: boolean
  error: string | null
  reload: () => void
}

/**
 * 列出落盘的历史游戏日志文件（最多保留最近几次启动）。
 *
 * 仅在 `enabled` 为 true（页面上没有可用的实时 launchId）时读取；
 * 关闭时清空状态，避免切回实时模式后还残留旧列表。
 */
export function useGameLogHistoryFiles(enabled: boolean): GameLogHistoryFilesState {
  const [files, setFiles] = useState<GameLogHistoryFile[]>([])
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [tick, setTick] = useState(0)
  const mountedRef = useRef(false)
  const generationRef = useRef(0)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    if (!enabled) {
      generationRef.current++
      setFiles([])
      setLoading(false)
      setError(null)
      return
    }
    const generation = ++generationRef.current
    setLoading(true)
    setError(null)
    fetchGameLogHistory()
      .then((result) => {
        if (!mountedRef.current || generation !== generationRef.current) return
        setFiles(result.files)
      })
      .catch((cause) => {
        if (!mountedRef.current || generation !== generationRef.current) return
        setFiles([])
        setError(toAppError(cause).message)
      })
      .finally(() => {
        if (mountedRef.current && generation === generationRef.current) setLoading(false)
      })
  }, [enabled, tick])

  const reload = useCallback(() => setTick((value) => value + 1), [])

  return { files, loading, error, reload }
}

/** 单个历史游戏日志文件的阅读状态。 */
export interface GameLogHistoryPageState {
  entries: LogEntry[]
  loading: boolean
  loadingMore: boolean
  error: string | null
  hasMore: boolean
  /** 文件总行数。 */
  totalLines: number
  reload: () => void
  loadOlder: () => void
}

/**
 * 读取一个历史游戏日志文件（按时间倒序分页，最新在前）。
 *
 * 与实时日志一致：首次读取最新一页，`loadOlder` 以文件内行号为游标往前翻，
 * 返回的行在界面里按时间正序展示（最新在最下方）。
 */
export function useGameLogHistoryPage(fileName: string, enabled: boolean): GameLogHistoryPageState {
  const [entries, setEntries] = useState<LogEntry[]>([])
  const [loading, setLoading] = useState(false)
  const [loadingMore, setLoadingMore] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [hasMore, setHasMore] = useState(false)
  const [totalLines, setTotalLines] = useState(0)
  const [tick, setTick] = useState(0)
  const mountedRef = useRef(false)
  const generationRef = useRef(0)
  const nextBeforeSeqRef = useRef(0)
  const fallbackSequenceRef = useRef(0)
  const loadingMoreRef = useRef(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  useEffect(() => {
    const generation = ++generationRef.current
    nextBeforeSeqRef.current = 0
    fallbackSequenceRef.current = 0
    loadingMoreRef.current = false
    setEntries([])
    setHasMore(false)
    setTotalLines(0)
    setLoadingMore(false)
    setError(null)
    if (!enabled || !fileName) {
      setLoading(false)
      return
    }

    setLoading(true)
    fetchGameLogHistoryPage({ name: fileName, beforeSeq: 0, limit: GAME_LOG_PAGE_SIZE })
      .then((result) => {
        if (!mountedRef.current || generation !== generationRef.current) return
        const ordered = result.lines.slice().reverse()
        setEntries(ordered.map((line) => toGameLogEntry(line, ++fallbackSequenceRef.current, `history-${fileName}`)))
        setHasMore(result.hasMore)
        setTotalLines(result.totalLines)
        nextBeforeSeqRef.current = result.nextBeforeSeq
      })
      .catch((cause) => {
        if (!mountedRef.current || generation !== generationRef.current) return
        setError(toAppError(cause).message)
      })
      .finally(() => {
        if (mountedRef.current && generation === generationRef.current) setLoading(false)
      })
  }, [enabled, fileName, tick])

  const loadOlder = useCallback(async () => {
    if (!enabled || !fileName || loadingMoreRef.current || !hasMore || nextBeforeSeqRef.current <= 0) return
    const generation = generationRef.current
    loadingMoreRef.current = true
    setLoadingMore(true)
    try {
      const result = await fetchGameLogHistoryPage({
        name: fileName,
        beforeSeq: nextBeforeSeqRef.current,
        limit: GAME_LOG_PAGE_SIZE,
      })
      if (!mountedRef.current || generation !== generationRef.current) return
      const older = result.lines.slice().reverse()
      if (older.length > 0) {
        const olderEntries = older.map((line) => toGameLogEntry(line, ++fallbackSequenceRef.current, `history-${fileName}`))
        setEntries((current) => [...olderEntries, ...current])
      }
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
  }, [enabled, fileName, hasMore])

  const reload = useCallback(() => setTick((value) => value + 1), [])

  return { entries, loading, loadingMore, error, hasMore, totalLines, reload, loadOlder }
}
