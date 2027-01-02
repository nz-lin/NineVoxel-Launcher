import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { LauncherSettings } from '../types/launcher'
import type { LegalOverview } from '../types/legal'

vi.mock('../services/instance', () => ({
  instanceService: {},
  subscribeCoreRebuildProgress: vi.fn(() => () => {}),
}))

const { mockListVersions, mockFetchLegalOverview, mockOpenExternalUrl } = vi.hoisted(() => ({
  mockListVersions: vi.fn(),
  mockFetchLegalOverview: vi.fn(),
  mockOpenExternalUrl: vi.fn(),
}))
vi.mock('../services/runtime', () => ({
  runtimeService: { listVersions: mockListVersions },
}))

// 「关于与许可」在页签选中时才挂载，测试中统一 mock 许可服务，避免加载真实 Wails 绑定。
vi.mock('../services/legal', () => ({
  fetchLegalOverview: (...args: unknown[]) => mockFetchLegalOverview(...args),
}))

// AboutSection 的外链打开函数依赖 @wailsio/runtime，测试中替换为可断言的 mock。
vi.mock('../services/window', () => ({
  openExternalUrl: (...args: unknown[]) => mockOpenExternalUrl(...args),
}))

import { SettingsView } from './SettingsView'
import type { JavaRuntimePanelProps } from './JavaRuntimePanel'

/** 构造一份最小可用的许可快照，包含项目 LICENSE 与第三方声明两份文档。 */
function legalOverviewFixture(): LegalOverview {
  return {
    components: [
      {
        id: 'java/asm',
        group: 'java',
        name: 'ASM',
        version: '9.9.1',
        license: 'BSD-3-Clause',
        licenseFiles: ['licenses/java/asm/LICENSE-ASM.txt'],
      },
    ],
    documents: [
      {
        path: 'LICENSE',
        title: 'NineVoxel Launcher 许可（MIT）',
        group: 'project',
        content: 'MIT LICENSE TEXT\n\nPermission is hereby granted, free of charge.',
      },
      {
        path: 'THIRD_PARTY_NOTICES.md',
        title: '第三方声明与组件清单',
        group: 'notice',
        content: 'THIRD PARTY NOTICES BODY',
      },
      {
        path: 'licenses/java/asm/LICENSE-ASM.txt',
        title: 'ASM 许可（BSD-3-Clause）',
        group: 'java',
        content: 'ASM LICENSE FULL TEXT',
      },
    ],
  }
}

/** 构造完整设置项（新开放字段均有值）。 */
function settingsFixture(overrides: Partial<LauncherSettings> = {}): LauncherSettings {
  return {
    settingsNavMode: 'tabs',
    downloadSource: 'official',
    javaPath: '',
    maxMemoryMb: 8192,
    minMemoryMb: 2048,
    autoDownloadJava: false,
    instancesDirectory: 'Ninevoxel/instances/',
    javaRuntimeDirectory: 'Ninevoxel/javaruntime/',
    theme: 'dark',
    accentTheme: 'emerald',
    fullscreen: false,
    resolutionWidth: 854,
    resolutionHeight: 480,
    jvmPreset: 'standard',
    lwjgl2Arm64Mode: 'auto',
    enableDiscordRPC: false,
    closeOnLaunch: false,
    skipFileCheck: false,
    inGameOverlay: true,
    inGameOverlayAcknowledged: true,
    inGameOverlayHotkey: 'Shift+Tab',
    wallpaperMode: 'auto',
    customWallpaper: '',
    customWallpaperName: '',
    customWallpaperTone: 'light',
    ...overrides,
  }
}

function renderSettings(
  onUpdate = vi.fn(),
  unsupportedFields: string[] = ['enableDiscordRPC', 'instancesDirectory'],
  extraProps: Partial<React.ComponentProps<typeof SettingsView>> = {},
) {
  render(
    <SettingsView
      settings={settingsFixture()}
      onUpdateSettings={onUpdate}
      unsupportedFields={unsupportedFields}
      javaRuntimes={[]}
      onOpenJavaManager={vi.fn()}
      onOpenFolder={vi.fn()}
      totalMemoryMb={16384}
      {...extraProps}
    />,
  )
  return onUpdate
}

function openSection(label: string) {
  fireEvent.click(screen.getByRole('tab', { name: new RegExp(`^${label}`) }))
}

function buildJavaPanelProps(overrides: Partial<JavaRuntimePanelProps> = {}): JavaRuntimePanelProps {
  return {
    runtimes: [],
    onDownloadRuntime: vi.fn(),
    onDeleteRuntime: vi.fn(),
    onOpenFolder: vi.fn(),
    ...overrides,
  }
}

describe('SettingsView 真实能力与未持久化提示', () => {
  it('一级页面标题为全局设置，默认展示顶部页签且只渲染当前分类', () => {
    renderSettings()
    expect(screen.getByRole('heading', { level: 1, name: /全局设置/ })).toBeTruthy()
    const tablist = screen.getByRole('tablist', { name: '全局设置分类' })
    expect(tablist.getAttribute('aria-orientation')).toBeNull()
    const tabs = screen.getAllByRole('tab').map((tab) => tab.textContent)
    expect(tabs).toEqual([
      '运行与启动',
      'Java 环境',
      '下载源',
      '界面外观',
      '存储与维护',
      '关于与许可',
    ])
    expect(screen.getByRole('tab', { name: '运行与启动' }).getAttribute('aria-selected')).toBe('true')
    expect(screen.getByText('内存与 JVM')).toBeTruthy()
    expect(screen.getByText('启动选项')).toBeTruthy()
    expect(screen.queryByRole('radio', { name: /BMCLAPI 优先/ })).toBeNull()
  })

  it('下载源独立成子菜单：三态选择（自动 / 官方 / BMCLAPI）并写回新设置', () => {
    const onUpdate = renderSettings()
    expect(screen.queryByRole('radio', { name: /仅官方源/ })).toBeNull()
    openSection('下载源')
    const auto = screen.getByRole('radio', { name: /自动选择（推荐）/ }) as HTMLInputElement
    const official = screen.getByRole('radio', { name: /仅官方源/ }) as HTMLInputElement
    const bmclapi = screen.getByRole('radio', { name: /BMCLAPI 优先/ }) as HTMLInputElement
    expect(auto.checked).toBe(false)
    expect(official.checked).toBe(true)
    expect(bmclapi.checked).toBe(false)
    fireEvent.click(bmclapi)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ downloadSource: 'bmclapi' }))
    fireEvent.click(auto)
    expect(onUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ downloadSource: 'auto' }))
    expect(screen.queryByText('Minecraft 文件')).toBeNull()
    expect(screen.queryByText(/Java 下载源/)).toBeNull()
  })

  it('已开放的持久化字段可编辑，未开放字段禁用并标注尚未支持', () => {
    const onUpdate = renderSettings()
    openSection('Java 环境')
    const autoDownload = screen.getByRole('checkbox', { name: /缺少所需 Java 版本时自动下载/ })
    expect((autoDownload as HTMLInputElement).disabled).toBe(false)
    fireEvent.click(autoDownload)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ autoDownloadJava: true }))

    openSection('运行与启动')
    const fullscreen = screen.getByRole('checkbox', { name: /自动全屏模式/ })
    expect((fullscreen as HTMLInputElement).disabled).toBe(false)

    const closeOnLaunch = screen.getByRole('checkbox', { name: /最小化启动器主窗口/ })
    expect((closeOnLaunch as HTMLInputElement).disabled).toBe(false)

    const discord = screen.getByRole('checkbox', { name: /Discord Rich Presence/ })
    expect((discord as HTMLInputElement).disabled).toBe(true)
    expect(discord.closest('label')?.textContent).toContain('尚未支持')

    openSection('存储与维护')
    expect(screen.queryByRole('button', { name: /打开 instances 文件夹/ })).toBeNull()
    expect(screen.getByText(/文件夹位置暂不支持更改/)).toBeTruthy()
    expect(screen.getByText('更改会自动保存；暂不可用的选项会标明。')).toBeTruthy()
    expect(screen.queryByText(/temporary \/ 尚未支持/)).toBeNull()
  })

  it('修改最小内存下限、JVM 预设与分辨率会通过 onUpdateSettings 交给真实持久化钩子', () => {
    const onUpdate = renderSettings()
    const minInput = document.querySelector('input[value="2048"]') as HTMLInputElement
    expect(minInput).toBeTruthy()
    fireEvent.change(minInput, { target: { value: '3072' } })
    fireEvent.blur(minInput)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ minMemoryMb: 3072 }))

    fireEvent.click(screen.getByRole('button', { name: /Aikar's Flags/ }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ jvmPreset: 'aikar' }))

    fireEvent.click(screen.getByRole('button', { name: /强制开启 非 arm64 Java 拒绝启动/ }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ lwjgl2Arm64Mode: 'on' }))
    fireEvent.click(screen.getByRole('button', { name: /关闭 使用官方组件/ }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ lwjgl2Arm64Mode: 'off' }))

    const widthInput = document.querySelector('input[value="854"]') as HTMLInputElement
    expect(widthInput).toBeTruthy()
    fireEvent.change(widthInput, { target: { value: '1600' } })
    fireEvent.blur(widthInput)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ resolutionWidth: 1600 }))
  })

  it('选择 ZGC 时先弹出兼容性提示，确认后才保存', () => {
    const onUpdate = renderSettings()
    fireEvent.click(screen.getByRole('button', { name: /Java 11\+/ }))
    expect(screen.getByRole('dialog')).toBeTruthy()
    expect(screen.getByText(/使用 Java 8 的实例会自动改用默认回收方式/)).toBeTruthy()
    expect(onUpdate).not.toHaveBeenCalledWith(expect.objectContaining({ jvmPreset: 'zgc' }))

    fireEvent.click(screen.getByRole('button', { name: '使用 ZGC' }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ jvmPreset: 'zgc' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('选择 Shenandoah 时先弹出兼容性提示，确认后才保存', () => {
    const onUpdate = renderSettings()
    fireEvent.click(screen.getByRole('button', { name: /Java 12\+/ }))
    expect(screen.getByRole('dialog')).toBeTruthy()
    expect(screen.getByText(/包含该功能的 OpenJDK/)).toBeTruthy()
    expect(onUpdate).not.toHaveBeenCalledWith(expect.objectContaining({ jvmPreset: 'shenandoah' }))

    fireEvent.click(screen.getByRole('button', { name: '使用 Shenandoah' }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ jvmPreset: 'shenandoah' }))
    expect(screen.queryByRole('dialog')).toBeNull()
  })

  it('全局最大内存可直接输入，并与滑块共享数值', () => {
    const onUpdate = renderSettings()
    const number = screen.getByRole('spinbutton', { name: '最大内存（MB）' }) as HTMLInputElement
    const slider = screen.getByRole('slider', { name: '调整最大内存' }) as HTMLInputElement
    fireEvent.change(number, { target: { value: '' } })
    fireEvent.change(number, { target: { value: '12345' } })
    expect(slider.value).toBe('12345')
    expect(onUpdate).not.toHaveBeenCalled()
    fireEvent.keyDown(number, { key: 'Enter' })
    fireEvent.blur(number)
    expect(onUpdate).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ maxMemoryMb: 12345 }))
    fireEvent.change(slider, { target: { value: '4096' } })
    expect(number.value).toBe('4096')
    fireEvent.pointerUp(slider)
    expect(onUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ maxMemoryMb: 4096 }))
  })

  it('不会保存高于最大内存的分配下限', () => {
    const onUpdate = renderSettings()
    const input = screen.getByRole('spinbutton', { name: '内存分配下限（MB）' }) as HTMLInputElement
    fireEvent.change(input, { target: { value: '9000' } })
    fireEvent.blur(input)
    expect(onUpdate).not.toHaveBeenCalled()
    expect(input.value).toBe('2048')
    expect(screen.getByRole('alert').textContent).toContain('8192')
  })

  it('界面外观里可切换左侧二级菜单并持久化，切换后停留在界面外观可随时切回', () => {
    const onUpdate = renderSettings()
    openSection('界面外观')
    expect((screen.getByRole('radio', { name: '顶部页签' }) as HTMLButtonElement).getAttribute('aria-checked')).toBe('true')
    fireEvent.click(screen.getByRole('radio', { name: '左侧二级菜单' }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ settingsNavMode: 'sidebar' }))
    expect(screen.getByRole('tablist', { name: '全局设置分类' }).getAttribute('aria-orientation')).toBe('vertical')
    expect(screen.getByRole('tab', { name: /^界面外观/ }).getAttribute('aria-selected')).toBe('true')

    fireEvent.click(screen.getByRole('radio', { name: '顶部页签' }))
    expect(onUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ settingsNavMode: 'tabs' }))
    expect(screen.getByRole('tablist', { name: '全局设置分类' }).getAttribute('aria-orientation')).toBeNull()
  })

  it('持久化 settingsNavMode=sidebar 的快照会直接以左侧二级菜单渲染', () => {
    renderSettings(vi.fn(), [], { settings: settingsFixture({ settingsNavMode: 'sidebar' }) })
    expect(screen.getByRole('tablist', { name: '全局设置分类' }).getAttribute('aria-orientation')).toBe('vertical')
  })

  it('Java 环境传入 javaManager 时内嵌完整管理器，子弹窗 Esc 只关子弹窗不关页面面板', async () => {
    mockListVersions.mockResolvedValue([25, 21, 17, 16, 8])
    renderSettings(vi.fn(), [], { javaManager: buildJavaPanelProps() })
    openSection('Java 环境')
    expect(screen.getByText('Java 运行时管理')).toBeTruthy()
    expect(screen.queryByRole('dialog')).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '绑定本地 Java' }))
    expect(await screen.findByRole('dialog', { name: '绑定本地 Java' })).toBeTruthy()
    fireEvent.keyDown(document.body, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog', { name: '绑定本地 Java' })).toBeNull())
    expect(screen.getByText('Java 运行时管理')).toBeTruthy()
  })

  it('界面外观支持深色、浅色与跟随系统三态选择并写回 theme', () => {
    const onUpdate = renderSettings()
    openSection('界面外观')
    expect(screen.getByRole('radio', { name: '深色模式' }).getAttribute('aria-checked')).toBe('true')
    const system = screen.getByRole('radio', { name: '跟随系统' })
    expect(system.getAttribute('aria-checked')).toBe('false')
    fireEvent.click(system)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ theme: 'system' }))
    expect(screen.getByRole('radio', { name: '跟随系统' }).getAttribute('aria-checked')).toBe('true')
  })

  it('界面外观支持壁纸切换，且自定义壁纸可启用与移除', () => {
    const onUpdate = renderSettings()
    openSection('界面外观')
    expect(screen.getByRole('radio', { name: '跟随主题' }).getAttribute('aria-checked')).toBe('true')
    expect(screen.getByRole('radio', { name: '暗色主视觉' }).getAttribute('aria-checked')).toBe('false')
    fireEvent.click(screen.getByRole('radio', { name: '亮色主视觉' }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ wallpaperMode: 'light' }))
    fireEvent.click(screen.getByRole('radio', { name: '跟随主题' }))
    expect(onUpdate).toHaveBeenLastCalledWith(expect.objectContaining({ wallpaperMode: 'auto' }))
  })

  it('已有自定义壁纸时可切换为自定义壁纸或移除', () => {
    const onUpdate = renderSettings(vi.fn(), [], {
      settings: settingsFixture({
        wallpaperMode: 'auto',
        customWallpaper: 'data:image/jpeg;base64,AAAA',
        customWallpaperName: 'mine.jpg',
        customWallpaperTone: 'dark',
      }),
    })
    openSection('界面外观')
    expect(screen.getByAltText('自定义壁纸预览')).toBeTruthy()
    expect(screen.getByText(/mine\.jpg/)).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /使用自定义壁纸/ }))
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ wallpaperMode: 'custom' }))
    fireEvent.click(screen.getByRole('button', { name: /移除/ }))
    expect(onUpdate).toHaveBeenLastCalledWith(expect.objectContaining({
      wallpaperMode: 'auto',
      customWallpaper: '',
      customWallpaperName: '',
    }))
  })

  it('关于与许可：初始不请求许可服务，切到页签后显示版本并可打开许可弹窗，Esc 关闭', async () => {
    mockFetchLegalOverview.mockResolvedValue(legalOverviewFixture())
    renderSettings(vi.fn(), [], { appVersion: '1.2.3' })

    // 默认停留在「运行与启动」，关于页签未挂载，不应发起许可快照请求。
    expect(mockFetchLegalOverview).not.toHaveBeenCalled()

    openSection('关于与许可')
    expect(await screen.findByText('v1.2.3')).toBeTruthy()
    expect(await screen.findByText('第三方组件与许可')).toBeTruthy()
    expect(mockFetchLegalOverview).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'NineVoxel Launcher 许可（MIT）' }))
    const dialog = await screen.findByRole('dialog', {
      name: 'NineVoxel Launcher 许可（MIT）',
    })
    expect(dialog.textContent).toContain('MIT LICENSE TEXT')
    expect(dialog.textContent).toContain('LICENSE')

    fireEvent.keyDown(document.body, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
    expect(screen.getByText('v1.2.3')).toBeTruthy()
  })

  it('关于与许可：未传入版本号时显示 v—，第三方声明入口可打开声明全文', async () => {
    mockFetchLegalOverview.mockResolvedValue(legalOverviewFixture())
    renderSettings()
    openSection('关于与许可')

    expect(await screen.findByText('v—')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: '第三方声明' }))
    const dialog = await screen.findByRole('dialog', { name: '第三方声明与组件清单' })
    expect(dialog.textContent).toContain('THIRD PARTY NOTICES BODY')
  })
})
