import { act, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { InstanceConfig } from '../services/instance'
import type { InstanceGroup } from '../types/launcher'
import type { LoaderVersionList, ModLoaderType } from '../types/loader'

const testHarness = vi.hoisted(() => ({
  selectedVersion: '1.20.1',
  onOpenJavaManager: undefined as ((major: number) => void) | undefined,
}))

const listLoaderVersions = vi.hoisted(() => vi.fn())

vi.mock('../services/loader', () => ({ listLoaderVersions }))

vi.mock('./VersionSelectorModal', () => ({
  VersionSelectorModal: ({ onSelect, onClose, onOpenJavaManager }: {
    onSelect: (version: string) => void
    onClose: () => void
    onOpenJavaManager?: (major: number) => void
  }) => {
    testHarness.onOpenJavaManager = onOpenJavaManager
    return (
      <button
        type="button"
        onClick={() => { onSelect(testHarness.selectedVersion); onClose(); }}
      >测试选择版本</button>
    )
  },
}))

import { CreateInstanceModal } from './CreateInstanceModal'

const groups: InstanceGroup[] = [{ name: '默认', isDefault: true, instanceCount: 0, createdAtMs: 0 }]

/** 模拟官方元数据：1.20.1 四个加载器都有构建；1.7.10 只有 Forge。 */
const CATALOG_VERSIONS: Record<string, Partial<Record<ModLoaderType, string[]>>> = {
  '1.20.1': {
    fabric: ['0.15.11'],
    quilt: ['0.27.0'],
    forge: ['47.2.0'],
    neoforge: ['20.4.237'],
  },
  '1.7.10': {
    fabric: [],
    quilt: [],
    forge: ['10.13.4.1614'],
    neoforge: [],
  },
}

/** 构造一个与官方接口同形的加载器版本列表。 */
function resolveCatalog(loader: ModLoaderType, minecraftVersion: string): LoaderVersionList {
  const versions = CATALOG_VERSIONS[minecraftVersion]?.[loader] ?? []
  return {
    loader,
    minecraftVersion,
    versions: versions.map((version, index) => ({ version, stable: true, recommended: index === 0 })),
    recommended: versions[0] ?? '',
    stale: false,
  }
}

/** 手动控制请求完成时机，用于验证加载中与过期响应。 */
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

/** 按无障碍名称取按钮，并返回可读取 disabled/aria-pressed 的原生元素。 */
function button(name: string): HTMLButtonElement {
  return screen.getByRole('button', { name }) as HTMLButtonElement
}

function renderModal(options: {
  onCreate?: (config: InstanceConfig) => Promise<void>
  onOpenJavaManager?: (major: number) => void
} = {}) {
  const onCreate = options.onCreate ?? vi.fn<(config: InstanceConfig) => Promise<void>>().mockResolvedValue(undefined)
  render(
    <CreateInstanceModal
      onClose={vi.fn()}
      onCreate={onCreate}
      groups={groups}
      defaultGroup="默认"
      globalMemoryMb={8192}
      onOpenJavaManager={options.onOpenJavaManager}
    />,
  )
  return onCreate
}

function openVersionSelector() {
  fireEvent.click(screen.getByRole('button', { name: '选择版本' }))
  fireEvent.click(screen.getByRole('button', { name: '测试选择版本' }))
}

beforeEach(() => {
  testHarness.selectedVersion = '1.20.1'
  testHarness.onOpenJavaManager = undefined
  listLoaderVersions.mockReset()
  listLoaderVersions.mockImplementation(async (loader: ModLoaderType, minecraftVersion: string) => resolveCatalog(loader, minecraftVersion))
})

describe('CreateInstanceModal memory settings', () => {
  it('defaults to global memory and saves the current global value', async () => {
    const onCreate = renderModal()

    expect(screen.getByRole('button', { name: '跟随全局（8192 MB）' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByLabelText('最大内存（MB）')).toBeNull()
    openVersionSelector()
    fireEvent.click(screen.getByRole('button', { name: '创建并安装' }))

    await waitFor(() => expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ memoryMode: 'global', memoryMb: 8192 })))
  })

  it('allows an explicit custom memory value', async () => {
    const onCreate = vi.fn<(config: InstanceConfig) => Promise<void>>().mockResolvedValue(undefined)
    renderModal({ onCreate })

    fireEvent.click(screen.getByRole('button', { name: '自定义' }))
    const memoryInput = screen.getByLabelText('最大内存（MB）')
    fireEvent.change(memoryInput, { target: { value: '6144' } })
    openVersionSelector()
    fireEvent.click(screen.getByRole('button', { name: '创建并安装' }))

    await waitFor(() => expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ memoryMode: 'custom', memoryMb: 6144 })))
  })
})

describe('CreateInstanceModal loader availability', () => {
  it('选择 1.7.10 后只展示 Vanilla 与已确认可用的 Forge', async () => {
    testHarness.selectedVersion = '1.7.10'
    renderModal()
    openVersionSelector()

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Fabric' })).toBeNull())
    expect(screen.queryByRole('button', { name: 'Quilt' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'NeoForge' })).toBeNull()
    expect(button('Forge').disabled).toBe(false)
    expect(button('Vanilla')).toBeTruthy()
    expect(screen.getByText(/仅显示该 Minecraft 版本有可用构建的加载器/)).toBeTruthy()
  })

  it('选择 1.20.1 后四个加载器均可选', async () => {
    renderModal()
    openVersionSelector()

    await waitFor(() => expect(button('NeoForge').disabled).toBe(false))
    for (const label of ['Fabric', 'Quilt', 'Forge', 'NeoForge']) {
      expect(button(label).disabled).toBe(false)
    }
  })

  it('可用性加载中保留全部按钮并禁用，不把它们误判为不支持', async () => {
    testHarness.selectedVersion = '1.7.10'
    const gates = new Map<string, ReturnType<typeof deferred<LoaderVersionList>>>()
    listLoaderVersions.mockImplementation((loader: ModLoaderType, minecraftVersion: string) => {
      const gate = deferred<LoaderVersionList>()
      gates.set(`${loader}:${minecraftVersion}`, gate)
      return gate.promise
    })
    renderModal()
    openVersionSelector()

    await waitFor(() => expect(gates.size).toBe(4))
    for (const label of ['Fabric', 'Quilt', 'Forge', 'NeoForge']) {
      expect(button(label).disabled).toBe(true)
    }
    expect(screen.getByRole('status').textContent).toContain('正在检查 Minecraft 1.7.10 可用的加载器')

    await act(async () => {
      for (const [key, gate] of [...gates.entries()]) {
        const [loader, minecraftVersion] = key.split(':') as [ModLoaderType, string]
        gate.resolve(resolveCatalog(loader, minecraftVersion))
      }
    })

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Fabric' })).toBeNull())
    expect(screen.queryByRole('button', { name: 'Quilt' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'NeoForge' })).toBeNull()
    expect(button('Forge').disabled).toBe(false)
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('从 1.20.1 + Fabric 切到 1.7.10 后自动回退 Vanilla 并清空加载器版本', async () => {
    const onCreate = renderModal()
    openVersionSelector()
    await waitFor(() => expect(button('Fabric').disabled).toBe(false))
    fireEvent.click(button('Fabric'))
    expect(button('Fabric').getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(button('创建并安装').disabled).toBe(false))

    testHarness.selectedVersion = '1.7.10'
    openVersionSelector()

    await waitFor(() => expect(button('Vanilla').getAttribute('aria-pressed')).toBe('true'))
    expect(screen.queryByRole('button', { name: 'Fabric' })).toBeNull()
    expect(screen.queryByText('Fabric 版本')).toBeNull()

    fireEvent.click(button('创建并安装'))
    await waitFor(() => expect(onCreate).toHaveBeenCalledTimes(1))
    expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({
      mcVersion: '1.7.10',
      loader: 'vanilla',
      loaderVersion: '',
    }))
  })

  it('切换 Minecraft 版本时保留仍然可用的 Forge 选择', async () => {
    const onCreate = renderModal()
    openVersionSelector()
    await waitFor(() => expect(button('Forge').disabled).toBe(false))
    fireEvent.click(button('Forge'))
    await waitFor(() => expect(button('创建并安装').disabled).toBe(false))

    testHarness.selectedVersion = '1.7.10'
    openVersionSelector()

    await waitFor(() => expect(button('Forge').disabled).toBe(false))
    expect(button('Forge').getAttribute('aria-pressed')).toBe('true')
    expect(button('Vanilla').getAttribute('aria-pressed')).toBe('false')
    await waitFor(() => expect(button('创建并安装').disabled).toBe(false))

    fireEvent.click(button('创建并安装'))
    await waitFor(() => expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({
      mcVersion: '1.7.10',
      loader: 'forge',
      loaderVersion: '10.13.4.1614',
    })))
  })

  it('加载器请求失败时保留按钮、展示错误并支持重试', async () => {
    let failFabric = true
    listLoaderVersions.mockImplementation(async (loader: ModLoaderType, minecraftVersion: string) => {
      if (loader === 'fabric' && failFabric) throw new Error('Fabric 服务暂时不可用')
      return resolveCatalog(loader, minecraftVersion)
    })
    renderModal()
    openVersionSelector()

    await waitFor(() => expect(button('Quilt').disabled).toBe(false))
    expect(button('Fabric').disabled).toBe(false)
    fireEvent.click(button('Fabric'))

    await waitFor(() => expect(screen.getByRole('alert').textContent).toContain('Fabric 服务暂时不可用'))
    expect(screen.getByRole('button', { name: 'Fabric' })).toBeTruthy()
    expect(button('创建并安装').disabled).toBe(true)

    failFabric = false
    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    await waitFor(() => expect(button('创建并安装').disabled).toBe(false))
    expect(screen.queryByRole('alert')).toBeNull()
    expect(button('Fabric').getAttribute('aria-pressed')).toBe('true')
  })

  it('切换 Minecraft 版本后忽略旧版本请求的迟到结果', async () => {
    const calls: Array<{ loader: ModLoaderType; version: string; gate: ReturnType<typeof deferred<LoaderVersionList>> }> = []
    listLoaderVersions.mockImplementation((loader: ModLoaderType, version: string) => {
      const gate = deferred<LoaderVersionList>()
      calls.push({ loader, version, gate })
      return gate.promise
    })
    testHarness.selectedVersion = '1.7.10'
    renderModal()
    openVersionSelector()
    await waitFor(() => expect(calls.length).toBe(4))
    const staleCalls = calls.slice()

    testHarness.selectedVersion = '1.20.1'
    openVersionSelector()
    await waitFor(() => expect(calls.length).toBe(8))

    await act(async () => {
      for (const call of calls.slice(4)) call.gate.resolve(resolveCatalog(call.loader, call.version))
    })
    await waitFor(() => expect(button('NeoForge').disabled).toBe(false))

    await act(async () => {
      for (const call of staleCalls) call.gate.resolve(resolveCatalog(call.loader, call.version))
    })

    for (const label of ['Fabric', 'Quilt', 'Forge', 'NeoForge']) {
      expect(button(label).disabled).toBe(false)
    }
    expect(button('Vanilla').getAttribute('aria-pressed')).toBe('true')
  })

  it('向版本选择弹窗透传可选的 Java 管理入口', () => {
    const onOpenJavaManager = vi.fn()
    renderModal({ onOpenJavaManager })
    openVersionSelector()
    expect(testHarness.onOpenJavaManager).toBe(onOpenJavaManager)
  })
})
