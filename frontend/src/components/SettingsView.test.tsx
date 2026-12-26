import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { LauncherSettings } from '../types/launcher'

vi.mock('../services/instance', () => ({
  instanceService: {},
  subscribeCoreRebuildProgress: vi.fn(() => () => {}),
}))

import { SettingsView } from './SettingsView'

/** 构造完整设置项（新开放字段均有值）。 */
function settingsFixture(overrides: Partial<LauncherSettings> = {}): LauncherSettings {
  return {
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
    enableDiscordRPC: false,
    closeOnLaunch: false,
    ...overrides,
  }
}

function renderSettings(onUpdate = vi.fn(), unsupportedFields: string[] = ['enableDiscordRPC', 'instancesDirectory']) {
  render(
    <SettingsView
      settings={settingsFixture()}
      onUpdateSettings={onUpdate}
      unsupportedFields={unsupportedFields}
      javaRuntimes={[]}
      onOpenJavaManager={vi.fn()}
      onOpenFolder={vi.fn()}
      totalMemoryMb={16384}
    />,
  )
  return onUpdate
}

describe('SettingsView 真实能力与未持久化提示', () => {
  it('已开放的持久化字段可编辑，未开放字段禁用并标注尚未支持', () => {
    const onUpdate = renderSettings()

    const autoDownload = screen.getByRole('checkbox', { name: /自动从镜像源/ })
    expect((autoDownload as HTMLInputElement).disabled).toBe(false)
    fireEvent.click(autoDownload)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ autoDownloadJava: true }))

    const fullscreen = screen.getByRole('checkbox', { name: /自动全屏模式/ })
    expect((fullscreen as HTMLInputElement).disabled).toBe(false)

    const closeOnLaunch = screen.getByRole('checkbox', { name: /最小化启动器主窗口/ })
    expect((closeOnLaunch as HTMLInputElement).disabled).toBe(false)

    const discord = screen.getByRole('checkbox', { name: /Discord Rich Presence/ })
    expect((discord as HTMLInputElement).disabled).toBe(true)
    expect(discord.closest('label')?.textContent).toContain('尚未支持')

    const instancesButton = screen.getByRole('button', { name: /打开 instances 文件夹/ })
    expect((instancesButton as HTMLButtonElement).disabled).toBe(true)
    expect(screen.getByText(/尚未支持修改/)).toBeTruthy()
    expect(screen.getByText(/来源：global 全局设置（SQLite 持久化，启动时读取）/)).toBeTruthy()
    expect(screen.getByText(/temporary \/ 尚未支持/)).toBeTruthy()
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

    const widthInput = document.querySelector('input[value="854"]') as HTMLInputElement
    expect(widthInput).toBeTruthy()
    fireEvent.change(widthInput, { target: { value: '1600' } })
    fireEvent.blur(widthInput)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ resolutionWidth: 1600 }))
  })
})
