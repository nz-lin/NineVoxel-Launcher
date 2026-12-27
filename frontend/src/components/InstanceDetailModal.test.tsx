import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'
import type { LoaderVersionList, ModLoaderType } from '../types/loader'

const mocks = vi.hoisted(() => ({
  listLoaderVersions: vi.fn(),
  updateLoader: vi.fn(),
  uninstallLoader: vi.fn(),
}))

vi.mock('../services/loader', () => ({ listLoaderVersions: mocks.listLoaderVersions }))
vi.mock('../services/launch', () => ({ pickJavaExecutable: vi.fn() }))
vi.mock('../services/instance', () => ({
  instanceService: {
    updateLoader: mocks.updateLoader,
    uninstallLoader: mocks.uninstallLoader,
  },
}))
vi.mock('../services/content', () => ({
  contentService: {
    setContentEnabled: vi.fn(),
    removeContent: vi.fn(),
    moveResourcePack: vi.fn(),
  },
  listContentTrash: vi.fn(),
  restoreContent: vi.fn(),
  deleteTrashContent: vi.fn(),
  emptyContentTrash: vi.fn(),
  reconcileInstanceContent: vi.fn(),
  identifyLocalContent: vi.fn(),
}))
vi.mock('../hooks/useInstanceContent', () => ({
  useInstanceContent: () => ({ data: null, loading: false, error: null, reload: vi.fn(), replace: vi.fn() }),
}))

import { InstanceDetailModal } from './InstanceDetailModal'

/** 构造一个与官方接口同形的加载器版本列表。 */
function catalog(loader: ModLoaderType, minecraftVersion: string, versions: string[]): LoaderVersionList {
  return {
    loader,
    minecraftVersion,
    versions: versions.map((version, index) => ({ version, stable: true, recommended: index === 0 })),
    recommended: versions[0] ?? '',
    stale: false,
  }
}

/** 1.20.1 四个加载器都有构建；1.7.10 官方只给 Forge 提供构建。 */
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

function resolveCatalog(loader: ModLoaderType, minecraftVersion: string): LoaderVersionList {
  return catalog(loader, minecraftVersion, CATALOG_VERSIONS[minecraftVersion]?.[loader] ?? [])
}

/** 构造一个字段完整、可按用例覆盖的实例。 */
function makeInstance(overrides: Partial<Instance> = {}): Instance {
  return {
    id: 'inst-1',
    name: '加载器测试实例',
    mcVersion: '1.7.10',
    loader: 'fabric',
    loaderVersion: '0.15.11',
    partition: '默认',
    icon: '🟩',
    playTimeMinutes: 0,
    lastPlayed: '',
    javaVersion: '17',
    memoryMode: 'global',
    memoryMb: 4096,
    jvmMode: 'global',
    jvmArgs: '',
    javaMode: 'global',
    modsCount: 0,
    description: '',
    isFavorite: false,
    status: 'ready',
    folderPath: 'instances/inst-1/.minecraft',
    isolatedDirectory: true,
    ...overrides,
  }
}

function renderDetail(instance: Instance) {
  const onInstanceChanged = vi.fn()
  const onUpdateInstance = vi.fn().mockResolvedValue(undefined)
  render(
    <InstanceDetailModal
      instance={instance}
      onClose={vi.fn()}
      onUpdateInstance={onUpdateInstance}
      onInstanceChanged={onInstanceChanged}
      onOpenFolder={vi.fn()}
      javaRuntimes={[]}
      groups={[{ name: '默认', isDefault: true, instanceCount: 1, createdAtMs: 0 }]}
      defaultGroup="默认"
      onOpenContentHub={vi.fn()}
    />,
  )
  return { onInstanceChanged, onUpdateInstance }
}

function button(name: string | RegExp): HTMLButtonElement {
  return screen.getByRole('button', { name }) as HTMLButtonElement
}

function openLoadersTab(loader: string) {
  fireEvent.click(screen.getByRole('button', { name: `加载器 (${loader})` }))
}

beforeEach(() => {
  mocks.listLoaderVersions.mockReset()
  mocks.updateLoader.mockReset()
  mocks.uninstallLoader.mockReset()
  mocks.listLoaderVersions.mockImplementation(async (loader: ModLoaderType, minecraftVersion: string) => resolveCatalog(loader, minecraftVersion))
})

describe('InstanceDetailModal 加载器可用性过滤', () => {
  it('当前加载器在 1.7.10 不可用时保留展示与卸载入口，并只能选择可用加载器', async () => {
    const { onInstanceChanged } = renderDetail(makeInstance())
    openLoadersTab('FABRIC')

    await screen.findByText('当前加载器在该 Minecraft 版本下不可用')
    expect(screen.getByText('FABRIC 加载器')).toBeTruthy()
    expect(button('卸载加载器 (回退原版)').disabled).toBe(false)

    fireEvent.click(button('更换/安装新加载器'))
    expect(screen.getByRole('heading', { name: '安装 / 更换模组加载器' })).toBeTruthy()

    await waitFor(() => expect(screen.queryByRole('button', { name: 'Fabric' })).toBeNull())
    expect(screen.queryByRole('button', { name: 'Quilt' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'NeoForge' })).toBeNull()
    expect(button('Forge').getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(button('安装 Forge v10.13.4.1614').disabled).toBe(false))

    mocks.updateLoader.mockResolvedValue(makeInstance({ loader: 'forge', loaderVersion: '10.13.4.1614' }))
    fireEvent.click(button('安装 Forge v10.13.4.1614'))

    await waitFor(() => expect(mocks.updateLoader).toHaveBeenCalledWith('inst-1', 'forge', '10.13.4.1614'))
    await waitFor(() => expect(onInstanceChanged).toHaveBeenCalledWith(expect.objectContaining({ loader: 'forge' })))
    expect(screen.queryByRole('heading', { name: '安装 / 更换模组加载器' })).toBeNull()
  })

  it('1.20.1 实例的安装面板展示四个可用加载器', async () => {
    renderDetail(makeInstance({ mcVersion: '1.20.1', loader: 'fabric', loaderVersion: '0.15.11' }))
    openLoadersTab('FABRIC')
    fireEvent.click(button('更换/安装新加载器'))

    await waitFor(() => expect(button('Forge').disabled).toBe(false))
    for (const label of ['Fabric', 'Quilt', 'Forge', 'NeoForge']) {
      expect(button(label).disabled).toBe(false)
    }
    expect(button('Fabric').getAttribute('aria-pressed')).toBe('true')
    await waitFor(() => expect(button('安装 Fabric v0.15.11').disabled).toBe(false))
  })

  it('加载器可用性请求失败时仍保留该选项并展示可重试的错误', async () => {
    mocks.listLoaderVersions.mockImplementation(async (loader: ModLoaderType, minecraftVersion: string) => {
      if (loader === 'fabric') throw new Error('Fabric 网络异常')
      return resolveCatalog(loader, minecraftVersion)
    })
    renderDetail(makeInstance({ mcVersion: '1.20.1', loader: 'fabric', loaderVersion: '0.15.11' }))
    openLoadersTab('FABRIC')

    await waitFor(() => expect(screen.getByText(/无法读取 Fabric 官方版本/)).toBeTruthy())
    fireEvent.click(button('更换/安装新加载器'))

    await waitFor(() => expect(button('Fabric').disabled).toBe(false))
    expect(button('Fabric').getAttribute('aria-pressed')).toBe('true')
    expect(screen.getByText('Fabric 网络异常')).toBeTruthy()
    expect(button('重新读取')).toBeTruthy()
    expect(button('安装 Fabric').disabled).toBe(true)
  })
})
