import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { InstanceContent } from '../types/content'

const listContentTrash = vi.fn()
const restoreContent = vi.fn()
const deleteTrashContent = vi.fn()
const emptyContentTrash = vi.fn()
const reconcileInstanceContent = vi.fn()
const identifyLocalContent = vi.fn()

vi.mock('../services/content', () => ({
  listContentTrash: (...args: unknown[]) => listContentTrash(...args),
  restoreContent: (...args: unknown[]) => restoreContent(...args),
  deleteTrashContent: (...args: unknown[]) => deleteTrashContent(...args),
  emptyContentTrash: (...args: unknown[]) => emptyContentTrash(...args),
  reconcileInstanceContent: (...args: unknown[]) => reconcileInstanceContent(...args),
  identifyLocalContent: (...args: unknown[]) => identifyLocalContent(...args),
}))

import { ContentToolsPanel } from './ContentToolsPanel'

/** 构造内容回收站列表。 */
function trashList() {
  return {
    items: [{
      trashId: 'mods/1700000000000000000-demo.jar',
      kind: 'mod' as const,
      originalFileName: 'demo.jar',
      deletedAtMs: 1_700_000_000_000,
      sizeBytes: 2048,
      restorable: true,
    }],
    totalBytes: 2048,
  }
}

/** 构造最小内容快照。 */
function contentSnapshot(): InstanceContent {
  return {
    instance: { id: 'inst-a', name: 'A', mcVersion: '1.21.1', loader: 'fabric', loaderVersion: '0.16.14' },
    mods: [{
      id: 'demo.jar', kind: 'mod', name: 'Demo', fileName: 'demo.jar', enabled: true, sizeBytes: 2048,
      source: 'modrinth', origin: 'launcher', status: 'ok', projectId: 'demo', versionId: 'v1',
    }],
    shaders: [],
    resourcePacks: [],
    trashCount: 0,
    trashBytes: 0,
  }
}

const SUMMARY = '本地导入 1 项，其中 1 项已关联 Modrinth 项目。'

describe('ContentToolsPanel 内容回收站与本地识别入口', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listContentTrash.mockResolvedValue(trashList())
    restoreContent.mockResolvedValue(contentSnapshot())
    deleteTrashContent.mockResolvedValue({ items: [], totalBytes: 0 })
    emptyContentTrash.mockResolvedValue({ items: [], totalBytes: 0 })
    reconcileInstanceContent.mockResolvedValue({ ...contentSnapshot(), indexProblems: ['索引记录的文件不存在：lost.jar（mod）'] })
    const identified = contentSnapshot()
    identified.mods[0] = { ...identified.mods[0], origin: 'imported', projectId: 'demo', versionId: 'v1' }
    identifyLocalContent.mockResolvedValue(identified)
  })

  it('查看回收站、显示类别/文件名/时间/大小/占用并恢复后刷新内容', async () => {
    const onContentUpdated = vi.fn()
    const onRefresh = vi.fn()
    render(<ContentToolsPanel instanceId="inst-a" onContentUpdated={onContentUpdated} onRefresh={onRefresh} />)

    expect(screen.getByRole('button', { name: /重新扫描/ })).toBeTruthy()
    expect(screen.getByRole('button', { name: /识别本地内容/ })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /内容回收站/ }))

    await screen.findByText('demo.jar')
    expect(screen.getAllByText('模组').length).toBeGreaterThan(0)
    expect(screen.getByText('2.0 KB')).toBeTruthy()
    expect(screen.getByText(/占用 2\.0 KB/)).toBeTruthy()
    expect(screen.getByText(/删除于/)).toBeTruthy()
    expect(listContentTrash).toHaveBeenCalledWith('inst-a')

    fireEvent.click(screen.getByRole('button', { name: /恢复/ }))
    await waitFor(() => expect(restoreContent).toHaveBeenCalledWith('inst-a', 'mods/1700000000000000000-demo.jar'))
    await waitFor(() => expect(onContentUpdated).toHaveBeenCalledWith(contentSnapshot()))
    await waitFor(() => expect(listContentTrash.mock.calls.length).toBeGreaterThanOrEqual(2))
  })

  it('永久删除与清空回收站需要二次确认，且不会改动内容列表索引', async () => {
    const onContentUpdated = vi.fn()
    const onRefresh = vi.fn()
    render(<ContentToolsPanel instanceId="inst-a" onContentUpdated={onContentUpdated} onRefresh={onRefresh} />)
    fireEvent.click(screen.getByRole('button', { name: /内容回收站/ }))
    await screen.findByText('demo.jar')

    fireEvent.click(screen.getByRole('button', { name: /永久删除/ }))
    expect(screen.getByText('永久删除回收站内容')).toBeTruthy()
    fireEvent.click(screen.getAllByRole('button', { name: /永久删除/ }).at(-1)!)
    await waitFor(() => expect(deleteTrashContent).toHaveBeenCalledWith('inst-a', 'mods/1700000000000000000-demo.jar'))
    expect(onRefresh).toHaveBeenCalled()
    expect(onContentUpdated).not.toHaveBeenCalled()

    // 下一次读取返回已有条目以测试「清空」二次确认。
    listContentTrash.mockResolvedValue(trashList())
    fireEvent.click(screen.getByRole('button', { name: /内容回收站/ }))
    fireEvent.click(screen.getByRole('button', { name: /内容回收站/ }))
    await screen.findByText('demo.jar')
    fireEvent.click(screen.getByRole('button', { name: '清空回收站' }))
    expect(screen.getByText('清空内容回收站')).toBeTruthy()
    fireEvent.click(screen.getAllByRole('button', { name: '清空' }).at(-1)!)
    await waitFor(() => expect(emptyContentTrash).toHaveBeenCalledWith('inst-a'))
  })

  it('重新扫描与识别本地内容显示进度提示并刷新状态', async () => {
    const onContentUpdated = vi.fn()
    render(<ContentToolsPanel instanceId="inst-a" onContentUpdated={onContentUpdated} />)
    fireEvent.click(screen.getByRole('button', { name: /重新扫描/ }))
    await waitFor(() => expect(reconcileInstanceContent).toHaveBeenCalledWith('inst-a'))
    await waitFor(() => expect(onContentUpdated).toHaveBeenCalled())
    expect(await screen.findByText(/扫描完成，已对账 1 条索引问题/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: /识别本地内容/ }))
    expect(screen.getByText(/正在计算本地文件 SHA-512/)).toBeTruthy()
    await waitFor(() => expect(identifyLocalContent).toHaveBeenCalledWith('inst-a'))
    expect(await screen.findByText(/本地导入 1 项，其中 1 项已关联 Modrinth 项目/)).toBeTruthy()
  })
})
