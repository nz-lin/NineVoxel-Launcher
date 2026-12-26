import { beforeEach, describe, expect, it, vi } from 'vitest'

const minimise = vi.fn()

vi.mock('@wailsio/runtime', () => ({
  Window: { Minimise: (...args: unknown[]) => minimise(...args) },
}))

import { minimizeLauncherWindowIfRequested } from './window'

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
