import { describe, expect, it } from 'vitest'
import {
  formatGameLogTimestamp,
  formatHistoryFileLabel,
  formatLogFileSize,
  inferGameLogLevel,
} from './gameLogFormat'

describe('inferGameLogLevel 日志级别推断', () => {
  it('从 Minecraft 的 [线程/级别] 标签解析级别', () => {
    expect(inferGameLogLevel('[12:00:00] [Render thread/INFO]: Loading', 'stdout')).toBe('INFO')
    expect(inferGameLogLevel('[12:00:00] [main/WARN]: Slow', 'stdout')).toBe('WARN')
    expect(inferGameLogLevel('[12:00:00] [Server thread/ERROR]: Failed', 'stdout')).toBe('ERROR')
    expect(inferGameLogLevel('[12:00:00] [main/FATAL]: Crash', 'stdout')).toBe('FATAL')
    expect(inferGameLogLevel('[12:00:00] [main/DEBUG]: detail', 'stdout')).toBe('DEBUG')
  })

  it('TRACE 归入 DEBUG，兼容只有 [级别] 的旧格式', () => {
    expect(inferGameLogLevel('[12:00:00] [main/TRACE]: detail', 'stdout')).toBe('DEBUG')
    expect(inferGameLogLevel('[WARN] legacy warning', 'stdout')).toBe('WARN')
  })

  it('以行首前缀里的第一个标签为准，不被正文中的方括号误导', () => {
    expect(inferGameLogLevel('[12:00:00] [main/INFO]: saw [ERROR] text', 'stdout')).toBe('INFO')
  })

  it('没有级别标签时按输出来源兜底：stderr 告警前缀归 WARN，其余归 ERROR', () => {
    expect(inferGameLogLevel('Exception in thread "main" java.lang.NullPointerException', 'stderr')).toBe('ERROR')
    expect(inferGameLogLevel('WARNING: A restricted method has been called', 'stderr')).toBe('WARN')
    expect(inferGameLogLevel('plain stdout line', 'stdout')).toBe('INFO')
  })
})

describe('日志时间与文件大小格式化', () => {
  it('时间戳 0 表示来源没有时间信息', () => {
    expect(formatGameLogTimestamp(0)).toBe('--:--:--.---')
    expect(formatGameLogTimestamp(Number.NaN)).toBe('--:--:--.---')
  })

  it('时间戳按本地时间输出毫秒精度', () => {
    const stamp = new Date(2026, 11, 31, 9, 5, 7, 42).getTime()
    expect(formatGameLogTimestamp(stamp)).toBe('09:05:07.042')
  })

  it('文件大小按 B/KB/MB 展示', () => {
    expect(formatLogFileSize(512)).toBe('512 B')
    expect(formatLogFileSize(2048)).toBe('2.0 KB')
    expect(formatLogFileSize(3 * 1024 * 1024)).toBe('3.0 MB')
  })

  it('历史文件标签包含时间与大小', () => {
    const modifiedAtMs = new Date(2026, 11, 31, 21, 19).getTime()
    expect(formatHistoryFileLabel({ name: 'game-aaaa1111-20261231.log', modifiedAtMs, sizeBytes: 2048 }))
      .toBe('2026-12-31 21:19 · 2.0 KB')
  })
})
