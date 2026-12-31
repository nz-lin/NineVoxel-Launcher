import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { Instance, InstanceGroup } from '../types/launcher'
import { InstancesView } from './InstancesView'

function makeInstance(overrides: Partial<Instance> = {}): Instance {
  return {
    id: 'inst-a',
    name: '实例 A',
    mcVersion: '1.21.4',
    loader: 'vanilla',
    loaderVersion: '',
    partition: '默认分组',
    icon: '🟩',
    playTimeMinutes: 0,
    lastPlayed: '暂无记录',
    javaVersion: 'Java 21',
    memoryMode: 'global',
    memoryMb: 0,
    jvmMode: 'global',
    jvmArgs: '',
    javaMode: 'global',
    modsCount: 0,
    description: '',
    isFavorite: false,
    status: 'ready',
    folderPath: 'instances/inst-a/.minecraft',
    isolatedDirectory: true,
    installationState: 'installed',
    installationProgress: 1,
    verificationStatus: 'unknown',
    verificationProblemCount: 0,
    ...overrides,
  }
}

const groups: InstanceGroup[] = [
  { name: '默认分组', isDefault: true, instanceCount: 3, createdAtMs: 1 },
  { name: '待整理', isDefault: false, instanceCount: 0, createdAtMs: 2 },
]

function renderInstances(overrides: {
  instances?: Instance[]
  currentInstanceId?: string
  activeLaunchInstanceId?: string
  onBatchUpdate?: (ids: string[], patch: { partition?: string; isFavorite?: boolean }) => Promise<boolean>
  onBatchDelete?: (ids: string[]) => void
  onLaunchInstance?: (instance: Instance) => void
  onOpenBatchCreateModal?: () => void
  onRetryInstall?: (instance: Instance) => void
  onCancelInstall?: (instance: Instance) => void
  onRepairCore?: (instance: Instance) => Promise<unknown>
} = {}) {
  const onBatchUpdate = overrides.onBatchUpdate ?? vi.fn().mockResolvedValue(true)
  const onBatchDelete = overrides.onBatchDelete ?? vi.fn()
  const onLaunchInstance = overrides.onLaunchInstance ?? vi.fn()
  const onOpenBatchCreateModal = overrides.onOpenBatchCreateModal ?? vi.fn()
  const onRetryInstall = overrides.onRetryInstall ?? vi.fn()
  const onCancelInstall = overrides.onCancelInstall ?? vi.fn()
  const onRepairCore = overrides.onRepairCore ?? vi.fn().mockResolvedValue(undefined)
  render(
    <InstancesView
      instances={overrides.instances ?? [
        makeInstance({ id: 'inst-a', name: '实例 A' }),
        makeInstance({ id: 'inst-b', name: '实例 B', mcVersion: '1.12.2', loader: 'forge', loaderVersion: '14.23.5.2860', partition: '待整理' }),
        makeInstance({ id: 'inst-c', name: '实例 C', mcVersion: '26.4.1', loader: 'neoforge', loaderVersion: '26.4.1.7-beta' }),
      ]}
      currentInstanceId={overrides.currentInstanceId ?? 'inst-a'}
      activeLaunchInstanceId={overrides.activeLaunchInstanceId}
      onSelectCurrent={vi.fn()}
      onLaunchInstance={onLaunchInstance}
      onOpenManageInstance={vi.fn()}
      onOpenCreateModal={vi.fn()}
      onOpenBatchCreateModal={onOpenBatchCreateModal}
      onOpenTrash={vi.fn()}
      onDeleteInstance={vi.fn()}
      onRetryInstall={onRetryInstall}
      onCancelInstall={onCancelInstall}
      onRepairCore={onRepairCore}
      onBatchUpdate={onBatchUpdate}
      onBatchDelete={onBatchDelete}
      onDuplicateInstance={vi.fn()}
      onOpenFolder={vi.fn()}
      groups={groups}
      defaultGroup="默认分组"
      globalMemoryMb={8192}
      onCreateGroup={vi.fn().mockResolvedValue(undefined)}
      onDeleteGroup={vi.fn().mockResolvedValue(undefined)}
    />,
  )
  return { onBatchUpdate, onBatchDelete, onLaunchInstance, onOpenBatchCreateModal, onRetryInstall, onCancelInstall, onRepairCore }
}

describe('InstancesView 表格视图与批量管理', () => {
  it('切换到表格视图后展示结构化列，并可用行内按钮启动非当前实例', () => {
    const { onLaunchInstance } = renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    const table = screen.getByRole('table')
    for (const header of ['实例', 'MC 版本', '加载器', '分组', '状态', '分配内存', 'Java 要求', '操作']) {
      expect(within(table).getByRole('columnheader', { name: header })).toBeTruthy()
    }
    const rowB = within(table).getByText('实例 B').closest('tr')!
    fireEvent.click(within(rowB).getByRole('button', { name: '启动' }))
    expect(onLaunchInstance).toHaveBeenCalledWith(expect.objectContaining({ id: 'inst-b' }))
  })

  it('批量收藏只提交勾选的实例，与当前实例无关；完成后清空选择', async () => {
    const { onBatchUpdate } = renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByLabelText('选择实例 实例 B'))
    fireEvent.click(screen.getByLabelText('选择实例 实例 C'))
    expect(screen.getByText('已选 2 个实例')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: '批量收藏' }))

    await waitFor(() => expect(onBatchUpdate).toHaveBeenCalledWith(['inst-b', 'inst-c'], { isFavorite: true }))
    await waitFor(() => expect(screen.getByText('已选 0 个实例')).toBeTruthy())
  })

  it('批量修改分组传递目标分组，取消收藏传 false', async () => {
    const { onBatchUpdate } = renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByLabelText('选择实例 实例 A'))
    fireEvent.click(screen.getByRole('button', { name: '批量设置分组' }))
    fireEvent.click(screen.getByRole('option', { name: '待整理' }))
    await waitFor(() => expect(onBatchUpdate).toHaveBeenCalledWith(['inst-a'], { partition: '待整理' }))
    await waitFor(() => expect(screen.getByText('已选 0 个实例')).toBeTruthy())

    fireEvent.click(screen.getByLabelText('选择实例 实例 B'))
    fireEvent.click(screen.getByRole('button', { name: '取消收藏' }))
    await waitFor(() => expect(onBatchUpdate).toHaveBeenCalledWith(['inst-b'], { isFavorite: false }))
  })

  it('全选只覆盖当前筛选的可用实例，运行中实例不可勾选', async () => {
    const { onBatchUpdate } = renderInstances({ activeLaunchInstanceId: 'inst-b' })
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    const runningCheckbox = screen.getByLabelText('选择实例 实例 B') as HTMLInputElement
    expect(runningCheckbox.disabled).toBe(true)

    fireEvent.click(screen.getByLabelText('选择当前筛选的全部可用实例'))
    expect((screen.getByLabelText('选择实例 实例 A') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('选择实例 实例 C') as HTMLInputElement).checked).toBe(true)
    expect(screen.getByText('已选 2 个实例')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: '批量收藏' }))
    await waitFor(() => expect(onBatchUpdate).toHaveBeenCalledWith(['inst-a', 'inst-c'], { isFavorite: true }))

    // 在“待整理”筛选下全选只能选到该分组的 B，但 B 正在运行，因此没有可用项。
    fireEvent.click(screen.getByRole('button', { name: /待整理 \(1\)/ }))
    expect((screen.getByLabelText('选择当前筛选的全部可用实例') as HTMLInputElement).disabled).toBe(true)
  })

  it('搜索条件或视图变化会清空多选，避免对隐藏实例批量操作', () => {
    renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByLabelText('选择实例 实例 B'))
    expect(screen.getByText('已选 1 个实例')).toBeTruthy()

    fireEvent.change(screen.getByPlaceholderText(/搜索实例名称/), { target: { value: '实例 A' } })
    expect(screen.getByText('已选 0 个实例')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: '网格视图' }))
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    expect(screen.getByText('已选 0 个实例')).toBeTruthy()
  })

  it('完整实例名搜索把同名排在首位但保留前缀相近的实例', () => {
    renderInstances({
      instances: [
        makeInstance({ id: 'inst-111', name: '1.11 · 原版', mcVersion: '1.11' }),
        makeInstance({ id: 'inst-1112', name: '1.11.2 · 原版', mcVersion: '1.11.2' }),
      ],
    })
    fireEvent.change(screen.getByPlaceholderText(/搜索实例名称/), { target: { value: '1.11 · 原版' } })
    expect(screen.getAllByRole('heading', { level: 3 }).map((el) => el.textContent)).toEqual(['1.11 · 原版'])
  })

  it('搜索版本前缀时同名精确匹配排最前且不隐藏其它匹配', () => {
    renderInstances({
      instances: [
        makeInstance({ id: 'inst-pref', name: '1.20.1-整合包', mcVersion: '1.20.1' }),
        makeInstance({ id: 'inst-exact', name: '1.20.1', mcVersion: '1.20.1' }),
      ],
    })
    fireEvent.change(screen.getByPlaceholderText(/搜索实例名称/), { target: { value: '1.20.1' } })
    expect(screen.getAllByRole('heading', { level: 3 }).map((el) => el.textContent)).toEqual(['1.20.1', '1.20.1-整合包'])
  })

  it('批量移入回收站把选中 ID 交给上层确认，确认前保留选择以便取消后继续操作', () => {
    const { onBatchDelete } = renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByLabelText('选择实例 实例 B'))
    fireEvent.click(screen.getByLabelText('选择实例 实例 C'))
    fireEvent.click(screen.getByRole('button', { name: '移入回收站' }))
    expect(onBatchDelete).toHaveBeenCalledWith(['inst-b', 'inst-c'])
    expect(screen.getByText('已选 2 个实例')).toBeTruthy()
  })

  it('批量修改失败时保留选择，便于用户重试', async () => {
    const { onBatchUpdate } = renderInstances({
      onBatchUpdate: vi.fn().mockResolvedValue(false),
    })
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    fireEvent.click(screen.getByLabelText('选择实例 实例 B'))
    fireEvent.click(screen.getByRole('button', { name: '批量收藏' }))
    await waitFor(() => expect(onBatchUpdate).toHaveBeenCalledWith(['inst-b'], { isFavorite: true }))
    await waitFor(() => expect(screen.getByText('已选 1 个实例')).toBeTruthy())
  })

  it('版本实例页提供独立的批量新建入口，不误触发单个新建', () => {
    const { onOpenBatchCreateModal } = renderInstances()
    fireEvent.click(screen.getByRole('button', { name: '批量新建' }))
    expect(onOpenBatchCreateModal).toHaveBeenCalledOnce()
  })

  it('长加载器版本号副标题可省略收缩，不把当前选用徽章挤出卡片', () => {
    const longVer = makeInstance({
      name: '1.7.10 Forge 工业',
      mcVersion: '1.7.10',
      loader: 'forge',
      loaderVersion: '10.13.4.1614-1.7.10',
    })
    renderInstances({ instances: [longVer] })
    const badge = screen.getByText('当前选用')
    const leftGroup = badge.previousElementSibling as HTMLElement
    expect(leftGroup.className).toContain('min-w-0')
    expect(leftGroup.className).toContain('flex-1')
    const versionSpan = screen.getByText(/forge 10\.13\.4\.1614-1\.7\.10/i)
    expect(versionSpan.className).toContain('truncate')
    expect(versionSpan.parentElement?.getAttribute('title')).toContain('10.13.4.1614-1.7.10')
  })

  it('核心损坏实例的主按钮执行校验修复而不是直接重装下载', async () => {
    const damaged = makeInstance({ id: 'inst-bad', name: '损坏实例', installationState: 'damaged' })
    const { onRepairCore, onRetryInstall } = renderInstances({ instances: [damaged] })
    const btn = screen.getByRole('button', { name: '校验并修复' })
    fireEvent.click(btn)
    await waitFor(() => expect(onRepairCore).toHaveBeenCalledWith(damaged))
    expect(onRetryInstall).not.toHaveBeenCalled()
  })

  it('表格视图在其他实例运行时禁用启动，并为安装中的实例提供取消按钮', () => {
    const { onCancelInstall, onLaunchInstance } = renderInstances({
      activeLaunchInstanceId: 'inst-running',
      instances: [
        makeInstance({ id: 'inst-a', name: '实例 A', installationState: 'installed' }),
        makeInstance({ id: 'inst-running', name: '运行中实例', installationState: 'installed' }),
        makeInstance({ id: 'inst-b', name: '实例 B', installationState: 'installing' }),
      ],
    })
    fireEvent.click(screen.getByRole('button', { name: '表格视图' }))
    const rowA = screen.getByRole('row', { name: /实例 A/ })
    expect((within(rowA).getByRole('button', { name: '启动' }) as HTMLButtonElement).disabled).toBe(true)
    expect(onLaunchInstance).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '取消安装 实例 B' }))
    expect(onCancelInstall).toHaveBeenCalledWith(expect.objectContaining({ id: 'inst-b' }))
  })
})
