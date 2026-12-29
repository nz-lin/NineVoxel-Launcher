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
    javaDownloadSource: 'official',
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
    skipFileCheck: false,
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
  it('下载源为单一三态选择（自动 / 官方 / BMCLAPI），并写回新设置', () => {
    const onUpdate = renderSettings()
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
  })

  it('可独立选择 Java 动态镜像源（自动测速），不改变 Minecraft 下载源', () => {
    const onUpdate = renderSettings()
    const official = screen.getByRole('radio', { name: /官方发布源（默认）/ }) as HTMLInputElement
    expect(official.checked).toBe(true)
    expect(screen.queryByText(/清华 TUNA 优先/)).toBeNull()

    const dynamicMirror = screen.getByRole('radio', { name: /动态镜像源（自动测速）/ }) as HTMLInputElement
    expect(dynamicMirror.checked).toBe(false)
    expect(screen.getByText(/下载前自动测速国内可用镜像（清华 TUNA、南京大学、中科大等）/)).toBeTruthy()
    expect(screen.getByText(/优先选择响应快的镜像；失败时自动回退其他镜像与官方发布源/)).toBeTruthy()
    expect(screen.getByText(/只影响新的 Adoptium\/Temurin 归档下载/)).toBeTruthy()
    expect(screen.getByText(/Zulu 等其他 Java 发行版使用各自的发布源/)).toBeTruthy()
    expect(screen.queryByText(/阿里云|腾讯云|大连东软/)).toBeNull()

    fireEvent.click(dynamicMirror)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({
      downloadSource: 'official',
      javaDownloadSource: 'tuna',
    }))
  })

  it('已开放的持久化字段可编辑，未开放字段禁用并标注尚未支持', () => {
    const onUpdate = renderSettings()

    const autoDownload = screen.getByRole('checkbox', { name: /缺少所需 Java 版本时自动下载/ })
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

    const widthInput = document.querySelector('input[value="854"]') as HTMLInputElement
    expect(widthInput).toBeTruthy()
    fireEvent.change(widthInput, { target: { value: '1600' } })
    fireEvent.blur(widthInput)
    expect(onUpdate).toHaveBeenCalledWith(expect.objectContaining({ resolutionWidth: 1600 }))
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
})
