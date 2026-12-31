import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'
import type { GameLogLineResult, GameLogQueryResult } from '../types/launch'

const fetchGameLog = vi.fn()
const fetchGameLogHistory = vi.fn()
const fetchGameLogHistoryPage = vi.fn()
let eventHandler: ((event: {
  eventId: string
  payload: { launchId: string; lines: GameLogLineResult[]; droppedLines: number }
}) => void) | null = null

vi.mock('../services/launch', () => ({
  fetchGameLog: (...args: unknown[]) => fetchGameLog(...args),
  subscribeLaunchLogAppended: (
    handler: (event: {
      eventId: string
      payload: { launchId: string; lines: GameLogLineResult[]; droppedLines: number }
    }) => void,
  ) => {
    eventHandler = handler
    return vi.fn()
  },
  fetchGameLogHistory: (...args: unknown[]) => fetchGameLogHistory(...args),
  fetchGameLogHistoryPage: (...args: unknown[]) => fetchGameLogHistoryPage(...args),
}))

import { ConsoleView } from './ConsoleView'

const instance = { id: 'inst-a', name: '测试实例' } as Instance

/** 构造一行日志。 */
function makeLine(sequence: number, text: string): GameLogLineResult {
  return { sequence, timestampMs: 1_700_000_000_000 + sequence, stream: 'stdout', text }
}

/** 构造一页查询结果。 */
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

const newestFile = { name: 'game-bbbb2222-20261231.log', modifiedAtMs: 2000, sizeBytes: 2048 }
const olderFile = { name: 'game-aaaa1111-20261230.log', modifiedAtMs: 1000, sizeBytes: 1024 }

describe('ConsoleView 游戏日志菜单', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    eventHandler = null
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: vi.fn().mockResolvedValue(undefined) },
      configurable: true,
    })
  })

  it('没有 launchId 时回看历史日志：列出文件、默认最新一份、可切换', async () => {
    fetchGameLogHistory.mockResolvedValue({ files: [newestFile, olderFile], errorCode: '', errorMessage: '' })
    fetchGameLogHistoryPage.mockImplementation(async (request: { name: string }) => {
      if (request.name === newestFile.name) {
        return makePage({
          lines: [makeLine(2, '[12:00:00] [main/ERROR]: boom'), makeLine(1, '[12:00:00] [main/INFO]: ready')],
          nextBeforeSeq: 1,
          totalLines: 2,
        })
      }
      return makePage({ lines: [makeLine(1, '[12:00:00] [main/WARN]: older file line')], nextBeforeSeq: 1, totalLines: 1 })
    })

    render(<ConsoleView currentInstance={instance} launchId="" />)

    expect(screen.getByText('游戏运行日志（历史）')).toBeTruthy()
    await screen.findByText('[12:00:00] [main/ERROR]: boom')
    expect(fetchGameLog).not.toHaveBeenCalled()
    expect(fetchGameLogHistoryPage).toHaveBeenCalledWith({ name: newestFile.name, beforeSeq: 0, limit: 1000 })

    const select = screen.getByRole('combobox', { name: '选择历史日志文件' }) as HTMLSelectElement
    expect(select.value).toBe(newestFile.name)

    fireEvent.change(select, { target: { value: olderFile.name } })
    await screen.findByText('[12:00:00] [main/WARN]: older file line')
    expect(fetchGameLogHistoryPage).toHaveBeenLastCalledWith({ name: olderFile.name, beforeSeq: 0, limit: 1000 })
  })

  it('级别筛选按日志文本里的真实级别生效，复制只复制筛选后的列表', async () => {
    fetchGameLogHistory.mockResolvedValue({ files: [newestFile], errorCode: '', errorMessage: '' })
    fetchGameLogHistoryPage.mockResolvedValue(makePage({
      lines: [makeLine(2, '[12:00:00] [main/ERROR]: boom'), makeLine(1, '[12:00:00] [main/INFO]: ready')],
      nextBeforeSeq: 1,
      totalLines: 2,
    }))

    render(<ConsoleView currentInstance={instance} launchId="" />)
    await screen.findByText('[12:00:00] [main/INFO]: ready')

    fireEvent.click(screen.getByRole('button', { name: 'ERROR' }))
    expect(screen.getByText('[12:00:00] [main/ERROR]: boom')).toBeTruthy()
    expect(screen.queryByText('[12:00:00] [main/INFO]: ready')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '复制当前列表中的 1 条日志' }))
    await waitFor(() => expect(navigator.clipboard.writeText).toHaveBeenCalledOnce())
    const copied = (navigator.clipboard.writeText as ReturnType<typeof vi.fn>).mock.calls[0][0] as string
    expect(copied).toContain('[12:00:00] [main/ERROR]: boom')
    expect(copied).not.toContain('ready')
  })

  it('点击打开日志文件夹按钮调用回调', async () => {
    fetchGameLogHistory.mockResolvedValue({ files: [], errorCode: '', errorMessage: '' })
    const onOpenLogFolder = vi.fn()
    render(<ConsoleView currentInstance={instance} launchId="" onOpenLogFolder={onOpenLogFolder} />)

    fireEvent.click(screen.getByRole('button', { name: '打开游戏日志文件夹' }))
    expect(onOpenLogFolder).toHaveBeenCalledOnce()
    await screen.findByText(/还没有保存的历史日志/)
  })

  it('实时模式：用户上翻暂停自动滚动并提示新日志，清空后重置分页', async () => {
    fetchGameLog.mockResolvedValue(makePage({
      lines: [makeLine(2, '[12:00:00] [main/INFO]: two'), makeLine(1, '[12:00:00] [main/INFO]: one')],
      nextBeforeSeq: 1,
      totalLines: 2,
      hasMore: true,
    }))

    render(<ConsoleView currentInstance={instance} launchId="launch-a" isRunning />)
    await screen.findByText('[12:00:00] [main/INFO]: two')
    expect(screen.getByText('游戏运行日志')).toBeTruthy()
    expect(screen.getByRole('button', { name: '加载更早日志' })).toBeTruthy()

    // 默认自动滚动：勾选且没有“回到底部”按钮。
    const checkbox = screen.getByRole('checkbox') as HTMLInputElement
    expect(checkbox.checked).toBe(true)
    expect(screen.queryByRole('button', { name: /回到底部/ })).toBeNull()

    // 模拟用户向上翻：离底部超过阈值后暂停自动滚动。
    const logRegion = screen.getByRole('log')
    Object.defineProperty(logRegion, 'scrollHeight', { value: 1000, configurable: true })
    Object.defineProperty(logRegion, 'clientHeight', { value: 300, configurable: true })
    Object.defineProperty(logRegion, 'scrollTop', { value: 100, configurable: true })
    fireEvent.scroll(logRegion)

    await waitFor(() => expect(checkbox.checked).toBe(false))
    const jumpButton = screen.getByRole('button', { name: '回到底部' })

    // 暂停期间新到的日志不抢滚动，只累计提示数。
    act(() => {
      eventHandler?.({
        eventId: 'evt-1',
        payload: { launchId: 'launch-a', lines: [makeLine(3, '[12:00:00] [main/WARN]: three')], droppedLines: 0 },
      })
    })
    await screen.findByText('[12:00:00] [main/WARN]: three')
    expect(screen.getByRole('button', { name: '1 条新日志 · 回到底部' })).toBeTruthy()

    // 点“回到底部”恢复自动滚动。
    fireEvent.click(jumpButton)
    await waitFor(() => expect(checkbox.checked).toBe(true))
    expect(screen.queryByRole('button', { name: /回到底部/ })).toBeNull()

    // 清空只清当前显示，并重置“加载更早”翻页状态。
    fireEvent.click(screen.getByRole('button', { name: '清空当前显示' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: '加载更早日志' })).toBeNull())
    expect(screen.queryByText('[12:00:00] [main/WARN]: three')).toBeNull()
  })
})
