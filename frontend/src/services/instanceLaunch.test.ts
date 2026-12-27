import { describe, expect, it, vi } from 'vitest'
import type { Instance } from '../types/launcher'
import { launchInstanceFromMenu } from './instanceLaunch'

const instance = { id: 'inst-b', name: '目标实例' } as Instance

describe('版本实例菜单启动顺序', () => {
  it('点击非当前实例时先等待持久化选择成功，再启动同一实例', async () => {
    const events: string[] = []
    let finishSelect: (() => void) | undefined
    const select = vi.fn((id: string) => new Promise<void>((resolve) => {
      events.push(`select:${id}`)
      finishSelect = resolve
    }))
    const start = vi.fn(async (target: Instance) => {
      events.push(`start:${target.id}`)
    })

    const pending = launchInstanceFromMenu(instance, 'inst-a', select, start)
    await Promise.resolve()
    expect(events).toEqual(['select:inst-b'])
    expect(start).not.toHaveBeenCalled()

    finishSelect?.()
    await pending
    expect(events).toEqual(['select:inst-b', 'start:inst-b'])
    expect(start).toHaveBeenCalledWith(instance)
  })

  it('目标已是当前实例时不重复选择，直接启动', async () => {
    const select = vi.fn().mockResolvedValue(undefined)
    const start = vi.fn().mockResolvedValue(undefined)
    await launchInstanceFromMenu(instance, instance.id, select, start)
    expect(select).not.toHaveBeenCalled()
    expect(start).toHaveBeenCalledOnce()
  })

  it('选择失败时中止启动，不运行错误的当前实例', async () => {
    const select = vi.fn().mockRejectedValue(new Error('选择实例失败'))
    const start = vi.fn().mockResolvedValue(undefined)
    await expect(launchInstanceFromMenu(instance, 'inst-a', select, start)).rejects.toThrow('选择实例失败')
    expect(start).not.toHaveBeenCalled()
  })
})
