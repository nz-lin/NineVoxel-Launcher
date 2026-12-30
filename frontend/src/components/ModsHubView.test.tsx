import { act, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'
import type { SearchResult } from '../types/content'

const searchProjects = vi.fn()
const listContentTasks = vi.fn()
const subscribeContentTaskChanged = vi.fn()
const getContentTask = vi.fn()
const cancelContentTask = vi.fn()
const startInstallTask = vi.fn()
const retryContentTask = vi.fn()
const planInstall = vi.fn()
const openExternalUrl = vi.fn()

vi.mock('../services/window', () => ({
  openExternalUrl: (...args: unknown[]) => openExternalUrl(...args),
}))

vi.mock('../services/content', () => ({
  searchProjects: (...args: unknown[]) => searchProjects(...args),
  listContentTasks: (...args: unknown[]) => listContentTasks(...args),
  subscribeContentTaskChanged: (...args: unknown[]) => subscribeContentTaskChanged(...args),
  getContentTask: (...args: unknown[]) => getContentTask(...args),
  cancelContentTask: (...args: unknown[]) => cancelContentTask(...args),
  startInstallTask: (...args: unknown[]) => startInstallTask(...args),
  retryContentTask: (...args: unknown[]) => retryContentTask(...args),
  planInstall: (...args: unknown[]) => planInstall(...args),
}))

import { ModsHubView } from './ModsHubView'

const INSTANCE: Instance = {
  id: 'inst-a', name: '实例 A', mcVersion: '1.21.1', loader: 'fabric', loaderVersion: '0.16.14',
  partition: '默认分组', icon: '🟩', playTimeMinutes: 0, lastPlayed: '暂无记录', javaVersion: 'Java 21',
  memoryMode: 'global', memoryMb: 0, jvmMode: 'global', jvmArgs: '', javaMode: 'global',
  modsCount: 0, description: '', isFavorite: false, status: 'ready',
  folderPath: 'instances/inst-a/.minecraft', isolatedDirectory: true,
  installationState: 'installed', installationProgress: 1,
}

/** 构造一条搜索结果。 */
function resultWith(title: string): SearchResult {
  return {
    hits: [{
      projectId: title, slug: title.toLowerCase(), title, description: `${title} 描述`, author: '作者',
      projectType: 'mod', downloads: 1, follows: 1, categories: ['fabric'], loaders: ['fabric'],
      versions: ['1.21.1'], installed: false, compatible: true,
    }],
    totalHits: 1, offset: 0, limit: 18,
  }
}

/** 等待已被 mock 的 Promise 链刷新到 React 状态。 */
async function flush() {
  await act(async () => {
    for (let i = 0; i < 6; i++) await Promise.resolve()
  })
}

describe('ModsHubView 搜索请求竞态', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.clearAllMocks()
    listContentTasks.mockResolvedValue([])
    subscribeContentTaskChanged.mockReturnValue(() => {})
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('旧搜索响应晚到时不会覆盖新搜索条件的结果', async () => {
    const deferred: Array<{ resolve: (value: SearchResult) => void; reject: (cause: unknown) => void }> = []
    searchProjects.mockImplementation(() => new Promise<SearchResult>((resolve, reject) => {
      deferred.push({ resolve, reject })
    }))
    render(<ModsHubView currentInstance={INSTANCE} />)

    // 首次进入：空查询立即触发一次搜索。
    await act(async () => { vi.advanceTimersByTime(10) })
    await flush()
    expect(searchProjects).toHaveBeenCalledTimes(1)

    const input = screen.getByRole('searchbox')
    fireEvent.change(input, { target: { value: 'old' } })
    await act(async () => { vi.advanceTimersByTime(400) })
    await flush()
    expect(searchProjects).toHaveBeenCalledTimes(2)
    const oldSearch = deferred[1]

    fireEvent.change(input, { target: { value: 'new' } })
    await act(async () => { vi.advanceTimersByTime(400) })
    await flush()
    expect(searchProjects).toHaveBeenCalledTimes(3)
    const newSearch = deferred[2]

    // 新请求先返回，界面显示 NewMod。
    await act(async () => { newSearch.resolve(resultWith('NewMod')) })
    await flush()
    expect(screen.getByText('NewMod')).toBeTruthy()

    // 旧请求随后返回：必须被效果清理逻辑丢弃，不能覆盖 NewMod。
    await act(async () => { oldSearch.resolve(resultWith('OldMod')) })
    await flush()
    expect(screen.getByText('NewMod')).toBeTruthy()
    expect(screen.queryByText('OldMod')).toBeNull()
  })

  it('点击右上角外链图标调用系统浏览器打开函数而不是依赖 a[target=_blank]', async () => {
    openExternalUrl.mockResolvedValue(true)
    searchProjects.mockResolvedValue(resultWith('XaeroMap'))
    render(<ModsHubView currentInstance={INSTANCE} />)
    await act(async () => { vi.advanceTimersByTime(10) })
    await flush()

    const linkButton = screen.getByRole('button', { name: '在浏览器打开 XaeroMap 的 Modrinth 项目页' })
    fireEvent.click(linkButton)
    expect(openExternalUrl).toHaveBeenCalledWith('https://modrinth.com/mod/xaeromap')
  })
})
