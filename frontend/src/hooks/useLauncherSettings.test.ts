import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { LauncherSettings } from '../types/launcher'

const updateSingleSetting = vi.fn()
const updateSettingsRequest = vi.fn()
const persistTheme = vi.fn()
let snapshot: Record<string, unknown>

function buildSnapshot(overrides: Record<string, unknown> = {}) {
  return {
    theme: 'dark',
    settingsNavMode: 'tabs',
    language: 'zh-Hans',
    windowWidth: 1280,
    windowHeight: 800,
    windowMaximized: false,
    updateChannel: 'stable',
    downloadSourceMode: 'bmclapi',
    launchJavaPath: 'C:/java/bin/java.exe',
    launchMaxMemoryMb: 8192,
    launchMinMemoryMb: 2048,
    launchAutoDownloadJava: false,
    launchJvmPreset: 'standard',
    launchLwjgl2Arm64Mode: 'auto',
    launchFullscreen: false,
    launchResolutionWidth: 854,
    launchResolutionHeight: 480,
    launchCloseOnLaunch: false,
    launchInGameOverlay: false,
    launchInGameOverlayAcknowledged: false,
    launchInGameOverlayHotkey: 'Shift+Tab',
    updatedAtMs: 100,
    enabled: true,
    storageKind: 'sqlite',
    pathKind: 'appRoot',
    initErrorCode: '',
    ...overrides,
  }
}

vi.mock('../services/settings', async (importOriginal) => {
  const actual = await importOriginal<typeof import('../services/settings')>()
  return {
    ...actual,
    fetchSettingsSnapshot: vi.fn(async () => snapshot),
    persistTheme: (...args: unknown[]) => persistTheme(...args),
    updateSettings: (...args: unknown[]) => updateSettingsRequest(...args),
    updateSingleSetting: (...args: unknown[]) => updateSingleSetting(...args),
  }
})

import { useLauncherSettings, LOCAL_ONLY_FIELDS } from './useLauncherSettings'

describe('useLauncherSettings 持久化字段', () => {
  beforeEach(() => {
    window.localStorage.clear()
    snapshot = buildSnapshot()
    updateSingleSetting.mockReset().mockResolvedValue({})
    updateSettingsRequest.mockReset().mockResolvedValue(snapshot)
    persistTheme.mockReset().mockResolvedValue(true)
  })

  it('回显 SQLite 中已持久化的启动设置字段', async () => {
    snapshot = buildSnapshot({
      launchMinMemoryMb: 3072,
      launchAutoDownloadJava: true,
      launchJvmPreset: 'aikar',
      launchLwjgl2Arm64Mode: 'off',
      launchFullscreen: true,
      launchResolutionWidth: 1600,
      launchResolutionHeight: 900,
      launchCloseOnLaunch: true,
      launchInGameOverlay: false,
    })
    const { result } = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(result.current.loaded).toBe(true))
    expect(result.current.settings.minMemoryMb).toBe(3072)
    expect(result.current.settings.autoDownloadJava).toBe(true)
    expect(result.current.settings.jvmPreset).toBe('aikar')
    expect(result.current.settings.lwjgl2Arm64Mode).toBe('off')
    expect(result.current.settings.fullscreen).toBe(true)
    expect(result.current.settings.resolutionWidth).toBe(1600)
    expect(result.current.settings.resolutionHeight).toBe(900)
    expect(result.current.settings.closeOnLaunch).toBe(true)
    expect(result.current.settings.inGameOverlay).toBe(false)
  })

  it('下载源三态回显并写入持久化字段，已移除的 Java 镜像偏好不再存在', async () => {
    snapshot = buildSnapshot({ downloadSourceMode: 'bmclapi' })
    const { result } = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(result.current.loaded).toBe(true))
    expect(result.current.settings.downloadSource).toBe('bmclapi')
    expect('javaDownloadSource' in result.current.settings).toBe(false)
    updateSingleSetting.mockClear()
    act(() => { result.current.updateSettings({ ...result.current.settings, downloadSource: 'auto' }) })
    await waitFor(() => expect(updateSingleSetting).toHaveBeenCalledWith('download.sourceMode', 'auto'))
  })

  it('修改已开放设置时逐项写入后端，未开放字段保持仅本地且不写入', async () => {
    const { result } = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(result.current.loaded).toBe(true))
    updateSingleSetting.mockClear()
    const next: LauncherSettings = {
      ...result.current.settings,
      minMemoryMb: 4096,
      autoDownloadJava: true,
      jvmPreset: 'zgc',
      lwjgl2Arm64Mode: 'off',
      fullscreen: true,
      resolutionWidth: 1920,
      resolutionHeight: 1080,
      closeOnLaunch: true,
      inGameOverlay: true,
      inGameOverlayAcknowledged: true,
      settingsNavMode: 'sidebar',
      // 以下字段尚未开放：只应更新本地状态，不得发给后端伪装成已保存。
      enableDiscordRPC: true,
      instancesDirectory: 'D:/fake/instances',
    }
    act(() => { result.current.updateSettings(next) })
    await waitFor(() => expect(result.current.lastSavedAt).not.toBeNull())
    expect(result.current.saveError).toBeNull()
    const calls = updateSingleSetting.mock.calls.map((call) => [call[0], call[1]])
    expect(calls).toEqual(expect.arrayContaining([
      ['launch.minMemoryMb', 4096],
      ['launch.autoDownloadJava', true],
      ['launch.jvmPreset', 'zgc'],
      ['launch.lwjgl2Arm64Mode', 'off'],
      ['launch.fullscreen', true],
      ['launch.resolutionWidth', 1920],
      ['launch.resolutionHeight', 1080],
      ['launch.closeOnLaunch', true],
      ['appearance.settingsNavMode', 'sidebar'],
    ]))
    expect(updateSettingsRequest).toHaveBeenCalledWith({
      'launch.inGameOverlay': true,
      'launch.inGameOverlayAcknowledged': true,
    })
    expect(calls.some(([key]) => key === 'launch.inGameOverlay' || key === 'launch.inGameOverlayAcknowledged')).toBe(false)
    expect(calls.some(([key]) => key === 'launch.enableDiscordRPC' || key === 'launch.instancesDirectory')).toBe(false)
  })

  it('仅切换覆盖层开关时批量接口只提交变化的字段', async () => {
    const { result } = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(result.current.loaded).toBe(true))
    updateSettingsRequest.mockClear()
    act(() => { result.current.updateSettings({ ...result.current.settings, inGameOverlay: true }) })
    await waitFor(() => expect(updateSettingsRequest).toHaveBeenCalledWith({ 'launch.inGameOverlay': true }))
  })

  it('尚未开放的字段保留在 LOCAL_ONLY_FIELDS 中供界面显示「尚未支持」', () => {
    expect([...LOCAL_ONLY_FIELDS]).toEqual(expect.arrayContaining([
      'enableDiscordRPC',
      'instancesDirectory',
      'javaRuntimeDirectory',
      'accentTheme',
    ]))
    for (const supported of ['minMemoryMb', 'autoDownloadJava', 'jvmPreset', 'fullscreen', 'resolutionWidth', 'resolutionHeight', 'closeOnLaunch']) {
      expect([...LOCAL_ONLY_FIELDS]).not.toContain(supported)
    }
  })

  it('主题支持跟随系统回显，并在切换时持久化 system 值', async () => {
    snapshot = buildSnapshot({ theme: 'system' })
    const { result } = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(result.current.loaded).toBe(true))
    expect(result.current.settings.theme).toBe('system')

    act(() => { result.current.updateSettings({ ...result.current.settings, theme: 'light' }) })
    await waitFor(() => expect(persistTheme).toHaveBeenCalledWith('light'))
    await waitFor(() => expect(result.current.settings.theme).toBe('light'))

    act(() => { result.current.updateSettings({ ...result.current.settings, theme: 'system' }) })
    await waitFor(() => expect(persistTheme).toHaveBeenCalledWith('system'))
  })

  it('壁纸偏好写入本机存储并在重新挂载后回显，不写入后端设置', async () => {
    const first = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(first.result.current.loaded).toBe(true))
    updateSingleSetting.mockClear()

    act(() => {
      first.result.current.updateSettings({
        ...first.result.current.settings,
        wallpaperMode: 'light',
        customWallpaper: 'data:image/jpeg;base64,AAAA',
        customWallpaperName: 'mine.jpg',
        customWallpaperTone: 'dark',
      })
    })
    await waitFor(() => expect(first.result.current.lastSavedAt).not.toBeNull())
    const stored = JSON.parse(window.localStorage.getItem('ninevoxel.wallpaper.v1') || '{}')
    expect(stored).toMatchObject({
      wallpaperMode: 'light',
      customWallpaper: 'data:image/jpeg;base64,AAAA',
      customWallpaperName: 'mine.jpg',
      customWallpaperTone: 'dark',
    })
    expect(updateSingleSetting).not.toHaveBeenCalled()
    first.unmount()

    const second = renderHook(() => useLauncherSettings())
    await waitFor(() => expect(second.result.current.loaded).toBe(true))
    expect(second.result.current.settings.wallpaperMode).toBe('light')
    expect(second.result.current.settings.customWallpaper).toBe('data:image/jpeg;base64,AAAA')
    expect(second.result.current.settings.customWallpaperTone).toBe('dark')
  })
})
