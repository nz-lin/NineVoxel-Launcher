import React, { useState } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { InstanceGroup } from '../types/launcher'

const listLoaderVersions = vi.hoisted(() => vi.fn())
vi.mock('../services/loader', () => ({ listLoaderVersions }))

const mockUseVersions = vi.hoisted(() => vi.fn())
vi.mock('../hooks/useVersions', () => ({ useVersions: mockUseVersions }))

vi.mock('../services/runtime', () => ({
  runtimeService: {
    list: vi.fn(async () => ({ items: [], selectedRuntimeId: '' })),
    resolveRequirement: vi.fn(),
  },
}))

import { CreateInstanceModal } from './CreateInstanceModal'

const groups: InstanceGroup[] = [
  { name: '默认分组', isDefault: true, instanceCount: 1, createdAtMs: 0 },
  { name: '整合包测试', isDefault: false, instanceCount: 0, createdAtMs: 0 },
]

afterEach(() => {
  cleanup()
})

beforeEach(() => {
  listLoaderVersions.mockImplementation(async (loader: string, minecraftVersion: string) => ({
    loader,
    minecraftVersion,
    versions: [],
    recommended: '',
    stale: false,
  }))
  mockUseVersions.mockReturnValue({
    items: [{ id: '1.20.1', type: 'release', releaseTime: '2023-06-07T00:00:00Z' }],
    loading: false,
    errorCode: '',
    errorMessage: '',
    stale: false,
    hasMore: false,
    setTypeFilter: vi.fn(),
    reload: vi.fn(),
    loadMore: vi.fn(),
  })
})

describe('弹窗 Esc 层级栈集成', () => {
  it('版本选择子弹窗与分组下拉框的 Esc 只关各自那一层，不丢外层表单草稿', () => {
    const onClose = vi.fn()
    const Harness: React.FC = () => {
      const [open, setOpen] = useState(true)
      return (
        <>
          {!open && <span>外层弹窗已关闭</span>}
          {open && (
            <CreateInstanceModal
              onClose={() => { onClose(); setOpen(false) }}
              onCreate={vi.fn(async () => undefined)}
              groups={groups}
              defaultGroup="默认分组"
              globalMemoryMb={8192}
            />
          )}
        </>
      )
    }
    render(<Harness />)

    const nameInput = screen.getByDisplayValue('我的全新世界') as HTMLInputElement
    fireEvent.change(nameInput, { target: { value: '我的草稿实例' } })

    // 1. 打开“选择版本”子弹窗后按 Esc：子弹窗关闭，外层弹窗保留。
    fireEvent.click(screen.getByRole('button', { name: '选择版本' }))
    expect(screen.getByText('选择 Minecraft 版本')).toBeTruthy()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.queryByText('选择 Minecraft 版本')).toBeNull()
    expect(screen.getByText('新建 Minecraft 实例')).toBeTruthy()
    expect((screen.getByDisplayValue('我的草稿实例') as HTMLInputElement).value).toBe('我的草稿实例')
    expect(onClose).not.toHaveBeenCalled()

    // 2. 打开分组下拉框后按 Esc：下拉收起，外层弹窗保留。
    fireEvent.click(screen.getByRole('button', { name: '实例分组' }))
    expect(screen.getByRole('listbox')).toBeTruthy()
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(screen.queryByRole('listbox')).toBeNull()
    expect(screen.getByText('新建 Minecraft 实例')).toBeTruthy()
    expect(onClose).not.toHaveBeenCalled()

    // 3. 没有子层时按 Esc：才关闭外层新建弹窗。
    fireEvent.keyDown(document, { key: 'Escape' })
    expect(onClose).toHaveBeenCalledTimes(1)
    expect(screen.queryByText('新建 Minecraft 实例')).toBeNull()
  })
})
