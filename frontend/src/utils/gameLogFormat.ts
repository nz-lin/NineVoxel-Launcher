import type { LogEntry } from '../types/launcher'
import type { GameLogHistoryFile, GameLogLineResult, GameLogStream } from '../types/launch'

/**
 * 游戏日志的展示格式化：级别推断、时间戳、历史文件描述。
 *
 * 级别不能只看输出来源：Minecraft 的 log4j 默认把 INFO/WARN/ERROR/FATAL
 * 全部写到 stdout，stderr 只承载 JVM 异常堆栈；因此优先解析日志行前缀里的
 * 级别标签（如 `[Render thread/ERROR]`、`[WARN]`），解析不到再按来源兜底。
 */

/** 界面允许筛选的级别（TRACE 归入 DEBUG 展示）。 */
export const GAME_LOG_FILTER_LEVELS: readonly LogEntry['level'][] = [
  'DEBUG',
  'INFO',
  'WARN',
  'ERROR',
  'FATAL',
]

/** 行首级别标签：`[线程/级别]` 或 `[级别]`，兼容两种 log4j 输出格式。 */
const LEVEL_TAG_PATTERN = /\[(?:[^[\]\n]*\/)?(TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\]/

/** 只解析行首前缀，避免消息正文里的方括号被误判成级别。 */
const LEVEL_PREFIX_LIMIT = 160

/** 推断一行游戏日志的展示级别。 */
export function inferGameLogLevel(text: string, stream: GameLogStream): LogEntry['level'] {
  const prefix = text.slice(0, LEVEL_PREFIX_LIMIT)
  const match = LEVEL_TAG_PATTERN.exec(prefix)
  if (match) {
    const tag = match[1]
    if (tag === 'TRACE') return 'DEBUG'
    if (tag === 'DEBUG' || tag === 'INFO' || tag === 'WARN' || tag === 'ERROR' || tag === 'FATAL') {
      return tag
    }
  }
  if (stream === 'stderr') {
    // JVM 的告警前缀通常写作 `WARNING: ...`，其余 stderr 内容按错误展示。
    return /^(WARNING|WARN)\b/i.test(text.trim()) ? 'WARN' : 'ERROR'
  }
  return 'INFO'
}

/** 把毫秒时间戳格式化为本地时间 `HH:MM:SS.mmm`；0 表示来源没有时间信息。 */
export function formatGameLogTimestamp(timestampMs: number): string {
  if (!Number.isFinite(timestampMs) || timestampMs <= 0) return '--:--:--.---'
  const date = new Date(timestampMs)
  const pad = (value: number, width = 2) => String(value).padStart(width, '0')
  return `${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}.${pad(date.getMilliseconds(), 3)}`
}

/** 把一行后端日志转换为界面条目；级别由文本标签解析，识别不到时按来源兜底。 */
export function toGameLogEntry(
  line: GameLogLineResult,
  fallbackSequence: number,
  idPrefix = 'game',
): LogEntry {
  const identity = line.sequence > 0 ? String(line.sequence) : String(fallbackSequence)
  return {
    id: `${idPrefix}-${line.timestampMs}-${identity}`,
    timestamp: formatGameLogTimestamp(line.timestampMs),
    level: inferGameLogLevel(line.text, line.stream),
    source: line.stream,
    message: line.text,
  }
}

/** 把字节数格式化为易读大小。 */
export function formatLogFileSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes < 0) return '0 B'
  if (bytes < 1024) return `${Math.round(bytes)} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/** 把历史日志的修改时间格式化为本地 `YYYY-MM-DD HH:mm`。 */
export function formatHistoryTime(timestampMs: number): string {
  if (!Number.isFinite(timestampMs) || timestampMs <= 0) return '未知时间'
  const date = new Date(timestampMs)
  const pad = (value: number) => String(value).padStart(2, '0')
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}

/** 历史日志文件在下拉框与副标题中的展示文案。 */
export function formatHistoryFileLabel(file: GameLogHistoryFile): string {
  return `${formatHistoryTime(file.modifiedAtMs)} · ${formatLogFileSize(file.sizeBytes)}`
}
