import { fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance, InstanceGroup } from '../types/launcher'
import type { ModLoaderType } from '../types/loader'
import type { VersionSummary } from '../types/version'

const listAllVersions = vi.fn()
const listLoaderVersions = vi.fn()
vi.mock('../services/version', () => ({ listAllVersions: (...args: unknown[]) => listAllVersions(...args) }))
vi.mock('../services/loader', () => ({ listLoaderVersions: (...args: unknown[]) => listLoaderVersions(...args) }))

import { BatchCreateInstancesModal } from './BatchCreateInstancesModal'

function version(id: string, type: VersionSummary['type']): VersionSummary {
  return {
    id, type, releaseTime: '2026-01-02T00:00:00Z', sha1: '', size: 0, installed: false, verified: false,
    compat: { evaluated: false, metadataSupported: false, installSupported: false, launchSupported: false, loaderSupported: false },
  }
}

function loaderCatalog(loader: ModLoaderType, minecraftVersion: string, values: string[]) {
  return { loader, minecraftVersion, stale: false, recommended: values[0] ?? '', versions: values.map((version) => ({ version, stable: true, recommended: version === values[0] })) }
}

const groups: InstanceGroup[] = [{ name: '全版本收藏', isDefault: true, instanceCount: 0, createdAtMs: 1 }]

function existingVanilla(): Instance {
  return {
    id: 'inst-old', name: '我的旧实例', mcVersion: '1.20.1', loader: 'vanilla', loaderVersion: '', partition: '全版本收藏', icon: '🟩',
    playTimeMinutes: 0, lastPlayed: '', javaVersion: '', memoryMode: 'global', memoryMb: 0, jvmMode: 'global', jvmArgs: '', javaMode: 'global',
    modsCount: 0, description: '', isFavorite: false, status: 'ready', folderPath: '', isolatedDirectory: true, installationState: 'installed', installationProgress: 1,
  }
}

function renderModal(onBatchCreate = vi.fn()) {
  render(<BatchCreateInstancesModal onClose={vi.fn()} onBatchCreate={onBatchCreate} existingInstances={[existingVanilla()]} groups={groups} defaultGroup="全版本收藏" globalMemoryMb={8192} />)
  return { onBatchCreate }
}

describe('BatchCreateInstancesModal 批量新建', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    listAllVersions.mockResolvedValue([
      version('26.5-snapshot', 'snapshot'), version('1.21.4', 'release'), version('b1.7.3', 'old_beta'), version('1.20.1', 'release'),
    ])
    listLoaderVersions.mockImplementation(async (loader: ModLoaderType, mc: string) => {
      if (loader === 'fabric') return loaderCatalog(loader, mc, mc === '1.21.4' ? ['0.31.0'] : [])
      return loaderCatalog(loader, mc, [`${loader}-${mc}`])
    })
  })

  it('默认只勾全部正式版；预览不创建实例，并准确扣除已存在目标', async () => {
    const { onBatchCreate } = renderModal()
    await waitFor(() => expect((screen.getByLabelText('选择 Minecraft 1.21.4') as HTMLInputElement).checked).toBe(true))
    expect((screen.getByLabelText('选择 Minecraft 1.20.1') as HTMLInputElement).checked).toBe(true)
    expect((screen.getByLabelText('选择 Minecraft 26.5-snapshot') as HTMLInputElement).checked).toBe(false)
    expect((screen.getByLabelText('选择 Minecraft b1.7.3') as HTMLInputElement).checked).toBe(false)
    expect(screen.getByText(/已选 2 个/)).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    const preview = await screen.findByRole('region', { name: '批量新建预览' })
    await waitFor(() => expect(within(preview).getByText(/已存在 1 个将跳过/)).toBeTruthy())
    expect(within(preview).getByText(/共 6 个目标/)).toBeTruthy()
    expect(within(preview).getByText(/预计本次新建/).textContent).toContain('5')
    expect(within(preview).getByText('1.20.1 · 原版（已存在）')).toBeTruthy()
    expect(within(preview).getByText('1.21.4 · Fabric 0.31.0')).toBeTruthy()
    expect(screen.getByRole('button', { name: '开始批量新建 5 个实例' })).toBeTruthy()
    // 预览阶段不产生任何写入；只查询了每个已勾加载器的最新版。
    expect(onBatchCreate).not.toHaveBeenCalled()
    expect(listLoaderVersions.mock.calls.map(([loader]) => loader).sort()).toEqual(['fabric', 'forge', 'neoforge', 'quilt'])

    // 改动范围会作废旧预览，必须重新解析后才允许提交。
    fireEvent.click(screen.getByLabelText('选择 Minecraft 26.5-snapshot'))
    await waitFor(() => expect(screen.queryByRole('region', { name: '批量新建预览' })).toBeNull())
    expect(screen.getByRole('button', { name: '生成预览' })).toBeTruthy()
  })

  it('只有点击开始批量新建才提交明确配置；已存在目标也交后端权威跳过', async () => {
    const { onBatchCreate } = renderModal()
    await waitFor(() => expect((screen.getByLabelText('选择 Minecraft 1.21.4') as HTMLInputElement).checked).toBe(true))
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    await screen.findByRole('region', { name: '批量新建预览' })
    fireEvent.click(screen.getByRole('button', { name: '开始批量新建 5 个实例' }))
    await waitFor(() => expect(onBatchCreate).toHaveBeenCalledOnce())
    const inputs = onBatchCreate.mock.calls[0][0]
    expect(inputs).toHaveLength(6)
    expect(inputs.map((item: { name: string }) => item.name)).toContain('1.21.4 · 原版')
    expect(inputs.map((item: { name: string }) => item.name)).toContain('1.21.4 · Fabric 0.31.0')
    expect(inputs.every((item: { partition: string; memoryMode: string; jvmMode: string }) => item.partition === '全版本收藏' && item.memoryMode === 'global' && item.jvmMode === 'custom')).toBe(true)
  })

  it('可为单个加载器选择每个所选版本各取最新兼容版，并跳过不支持版本', async () => {
    const { onBatchCreate } = renderModal()
    await waitFor(() => expect((screen.getByLabelText('选择 Minecraft 1.21.4') as HTMLInputElement).checked).toBe(true))
    fireEvent.click(screen.getByLabelText('创建原版实例'))
    for (const loader of ['Quilt', 'Forge', 'NeoForge']) fireEvent.click(screen.getByLabelText(`创建 ${loader} 实例`))
    fireEvent.click(screen.getByRole('button', { name: 'Fabric 批量范围' }))
    fireEvent.click(screen.getByRole('option', { name: '每个所选版本各取最新兼容版' }))
    fireEvent.click(screen.getByRole('button', { name: '生成预览' }))
    const preview = await screen.findByRole('region', { name: '批量新建预览' })
    await waitFor(() => expect(within(preview).getByText(/共 1 个目标/)).toBeTruthy())
    expect(within(preview).getByText(/1 个（版本、加载器）组合不受支持/)).toBeTruthy()
    expect(within(preview).getByText('1.21.4 · Fabric 0.31.0')).toBeTruthy()
    expect(listLoaderVersions.mock.calls.map(([loader]) => loader)).toEqual(['fabric', 'fabric'])
    expect(onBatchCreate).not.toHaveBeenCalled()
  })
})
