import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'
import type { ContentTask } from '../types/content'

const searchProjects = vi.fn()
const planInstall = vi.fn()
const startInstallTask = vi.fn()
const followTask = vi.fn()

vi.mock('../services/content', () => ({
  searchProjects: (...args: unknown[]) => searchProjects(...args),
  planInstall: (...args: unknown[]) => planInstall(...args),
  startInstallTask: (...args: unknown[]) => startInstallTask(...args),
  retryContentTask: vi.fn(),
}))

vi.mock('../hooks/useContentTasks', () => ({
  useContentTasks: () => ({
    tasks: [],
    followTask: (...args: unknown[]) => followTask(...args),
    cancelTask: vi.fn(),
  }),
}))

import { ModsHubView } from './ModsHubView'

const makeInstance = (id: string, name: string, mcVersion: string): Instance => ({
  id, name, mcVersion, loader: 'fabric', loaderVersion: '0.16.14',
  partition: '默认分组', icon: '🟩', playTimeMinutes: 0, lastPlayed: '暂无记录', javaVersion: 'Java 21',
  memoryMode: 'global', memoryMb: 0, jvmMode: 'global', jvmArgs: '', javaMode: 'global',
  modsCount: 0, description: '', isFavorite: false, status: 'ready',
  folderPath: `instances/${id}/.minecraft`, isolatedDirectory: true,
  installationState: 'installed', installationProgress: 1,
})

const INSTANCE_A = makeInstance('inst-a', '实例 A', '1.21.1')
const INSTANCE_B = makeInstance('inst-b', '实例 B', '1.20.1')

const HIT = {
  projectId: 'sodium', slug: 'sodium', title: 'Sodium', description: '渲染优化', author: '作者',
  projectType: 'mod', downloads: 100, follows: 10, categories: ['fabric'], loaders: ['fabric'],
  versions: ['1.21.1', '1.20.1'], installed: false, compatible: true,
}

const PLAN = {
  install: [
    { projectId: 'sodium', versionId: 'v-sodium', versionNumber: '0.6.13', fileName: 'sodium-0.6.13.jar' },
    { projectId: 'fabric-api', versionId: 'v-fapi', versionNumber: '0.102.0+1.21.1', fileName: 'fabric-api.jar', dependencyType: 'required' },
  ],
  keep: [],
  replace: [],
  optional: [
    { projectId: 'iris', versionId: 'v-iris', versionNumber: '1.7.0', fileName: 'iris.jar' },
  ],
  conflict: [],
}

const STARTED_TASK: ContentTask = {
  taskId: 'task-1', instanceId: 'inst-a', projectId: 'sodium', kind: 'mod',
  phase: 'downloading', current: 0, total: 1, status: 'running',
  attempt: 1, createdAtMs: 1, updatedAtMs: 1,
}

describe('ModsHubView 安装预览与目标实例切换', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    searchProjects.mockResolvedValue({ hits: [HIT], totalHits: 1, offset: 0, limit: 18 })
    planInstall.mockResolvedValue(PLAN)
    startInstallTask.mockResolvedValue(STARTED_TASK)
    followTask.mockResolvedValue({
      ...STARTED_TASK,
      status: 'success',
      result: { files: [{ projectId: 'sodium', fileName: 'sodium-0.6.13.jar' }], message: '安装完成' },
    })
  })

  afterEach(() => {
    cleanup()
  })

  it('点击安装先展示依赖计划确认框，确认后才真正启动安装任务', async () => {
    render(<ModsHubView currentInstance={INSTANCE_A} instances={[INSTANCE_A, INSTANCE_B]} />)
    const installBtn = await screen.findByRole('button', { name: '安装' })
    fireEvent.click(installBtn)

    await screen.findByText('0.102.0+1.21.1')
    expect(planInstall).toHaveBeenCalledWith({ instanceId: 'inst-a', kind: 'mod', projectId: 'sodium' })
    expect(startInstallTask).not.toHaveBeenCalled()
    expect(screen.getByText('必需依赖')).toBeTruthy()
    expect(screen.getByText('可选依赖（本次不自动安装）（1）')).toBeTruthy()

    // Esc 只关闭预览确认框，不触发安装。
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.queryByRole('dialog')).toBeNull()
    expect(startInstallTask).not.toHaveBeenCalled()

    // 再次打开并确认后，才调用 startInstallTask。
    fireEvent.click(screen.getByRole('button', { name: '安装' }))
    const confirmBtn = await screen.findByRole('button', { name: '确认安装并下载' })
    await waitFor(() => expect((confirmBtn as HTMLButtonElement).disabled).toBe(false))
    fireEvent.click(confirmBtn)
    await waitFor(() => expect(startInstallTask).toHaveBeenCalledTimes(1))
    expect(startInstallTask.mock.calls[0][0]).toMatchObject({ instanceId: 'inst-a', projectId: 'sodium' })
    await screen.findByText(/已装入目标实例/)
  })

  it('工坊内可切换安装目标实例并保留搜索词，新目标用于后续查询与预览', async () => {
    render(<ModsHubView currentInstance={INSTANCE_A} instances={[INSTANCE_A, INSTANCE_B]} />)
    await screen.findByRole('button', { name: '安装' })

    const searchInput = screen.getByRole('searchbox') as HTMLInputElement
    fireEvent.change(searchInput, { target: { value: 'sodium' } })

    fireEvent.click(screen.getByRole('button', { name: '选择安装目标实例' }))
    fireEvent.click(screen.getByRole('option', { name: /实例 B · MC 1.20.1/ }))

    await waitFor(() => {
      expect(searchProjects).toHaveBeenCalledWith(expect.objectContaining({ instanceId: 'inst-b', query: 'sodium' }))
    })
    expect((screen.getByRole('searchbox') as HTMLInputElement).value).toBe('sodium')

    const installBtn = await screen.findByRole('button', { name: '安装' })
    fireEvent.click(installBtn)
    await screen.findByText('确认安装模组')
    expect(planInstall).toHaveBeenCalledWith(expect.objectContaining({ instanceId: 'inst-b' }))
  })
})
