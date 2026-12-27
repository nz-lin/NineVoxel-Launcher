import { act, renderHook, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { InstanceTrashItem } from '../types/launcher'

const listTrash = vi.fn()
const restoreTrash = vi.fn()
vi.mock('../services/instance', () => ({
  instanceService: {
    listTrash: (...args: unknown[]) => listTrash(...args),
    restoreTrash: (...args: unknown[]) => restoreTrash(...args),
  },
}))

import { useInstanceTrash } from './useInstanceTrash'

function trashItem(id: string): InstanceTrashItem {
  return {
    trashId: id,
    instanceId: `instance-${id}`,
    name: `实例 ${id}`,
    mcVersion: '1.5.2',
    loader: 'vanilla',
    icon: '🟩',
    deletedAtMs: 1,
    sizeBytes: 1024,
    restorable: true,
  }
}

describe('实例回收站局部还原', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  it('还原成功后只移除该项，不重新读取整个回收站或显示整窗 loading', async () => {
    listTrash.mockResolvedValue([trashItem('a'), trashItem('b')])
    let finishRestore: (() => void) | undefined
    restoreTrash.mockReturnValue(new Promise<void>((resolve) => { finishRestore = resolve }))
    const { result } = renderHook(() => useInstanceTrash(true))
    await waitFor(() => expect(result.current.items).toHaveLength(2))

    let pending: Promise<void> | undefined
    act(() => { pending = result.current.restore('a') })
    expect(result.current.busy).toBe('restore:a')
    expect(result.current.loading).toBe(false)
    await act(async () => {
      finishRestore?.()
      await pending
    })

    expect(result.current.items.map((item) => item.trashId)).toEqual(['b'])
    expect(result.current.busy).toBe('')
    expect(result.current.loading).toBe(false)
    expect(listTrash).toHaveBeenCalledTimes(1)
  })

  it('还原失败时保留条目并显示后端错误', async () => {
    listTrash.mockResolvedValue([trashItem('a')])
    restoreTrash.mockRejectedValue(new Error('原实例目录已存在，无法还原'))
    const { result } = renderHook(() => useInstanceTrash(true))
    await waitFor(() => expect(result.current.items).toHaveLength(1))
    await act(async () => {
      await expect(result.current.restore('a')).rejects.toThrow('原实例目录已存在')
    })
    await waitFor(() => expect(result.current.error).toContain('原实例目录已存在'))
    expect(result.current.items).toHaveLength(1)
    expect(result.current.busy).toBe('')
    expect(listTrash).toHaveBeenCalledTimes(1)
  })
})
