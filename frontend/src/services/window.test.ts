import { beforeEach, describe, expect, it, vi } from 'vitest'

const minimise = vi.fn()
const openURL = vi.fn()

vi.mock('@wailsio/runtime', () => ({
  Window: { Minimise: (...args: unknown[]) => minimise(...args) },
  Browser: { OpenURL: (...args: unknown[]) => openURL(...args) },
}))

import { minimizeLauncherWindowIfRequested, openExternalUrl } from './window'

describe('closeOnLaunch 设置消费', () => {
  beforeEach(() => {
    minimise.mockReset()
    minimise.mockResolvedValue(undefined)
  })

  it('closeOnLaunch=false 时启动游戏后不最小化主窗口', async () => {
    const called = await minimizeLauncherWindowIfRequested(false)
    expect(called).toBe(false)
    expect(minimise).not.toHaveBeenCalled()
  })

  it('closeOnLaunch=true 时启动游戏后调用 Wails Window.Minimise', async () => {
    const called = await minimizeLauncherWindowIfRequested(true)
    expect(called).toBe(true)
    expect(minimise).toHaveBeenCalledTimes(1)
  })

  it('窗口最小化失败不抛出，游戏已启动的事实不受影响', async () => {
    minimise.mockRejectedValue(new Error('window unavailable'))
    await expect(minimizeLauncherWindowIfRequested(true)).resolves.toBe(false)
  })
})

describe('openExternalUrl 外部链接打开', () => {
  beforeEach(() => {
    openURL.mockReset()
    openURL.mockResolvedValue(undefined)
    vi.spyOn(window, 'open').mockRestore()
  })

  it('优先调用 Wails Browser.OpenURL 交给系统浏览器', async () => {
    expect(await openExternalUrl(' https://modrinth.com/mod/xaeros-world-map ')).toBe(true)
    expect(openURL).toHaveBeenCalledWith('https://modrinth.com/mod/xaeros-world-map')
  })

  it('Wails 运行时不可用时回退 window.open，非 http(s) 地址直接拒绝', async () => {
    openURL.mockRejectedValue(new Error('no wails runtime'))
    const spy = vi.spyOn(window, 'open').mockReturnValue({} as Window)
    expect(await openExternalUrl('https://modrinth.com/mod/test')).toBe(true)
    expect(spy).toHaveBeenCalledWith('https://modrinth.com/mod/test', '_blank', 'noopener,noreferrer')
    expect(await openExternalUrl('javascript:alert(1)')).toBe(false)
    spy.mockRestore()
  })
})
