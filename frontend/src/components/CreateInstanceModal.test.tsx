import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { InstanceConfig } from '../services/instance'
import type { InstanceGroup } from '../types/launcher'

vi.mock('../hooks/useLoaderVersions', () => ({
  useLoaderVersions: () => ({ data: null, loading: false, error: null }),
}))

vi.mock('./VersionSelectorModal', () => ({
  VersionSelectorModal: ({ onSelect, onClose }: { onSelect: (version: string) => void; onClose: () => void }) => (
    <button type="button" onClick={() => { onSelect('1.20.1'); onClose(); }}>测试选择版本</button>
  ),
}))

import { CreateInstanceModal } from './CreateInstanceModal'

const groups: InstanceGroup[] = [{ name: '默认', isDefault: true, instanceCount: 0, createdAtMs: 0 }]

function openVersionSelector() {
  fireEvent.click(screen.getByRole('button', { name: '选择版本' }))
  fireEvent.click(screen.getByRole('button', { name: '测试选择版本' }))
}

describe('CreateInstanceModal memory settings', () => {
  it('defaults to global memory and saves the current global value', async () => {
    const onCreate = vi.fn<(config: InstanceConfig) => Promise<void>>().mockResolvedValue(undefined)
    render(<CreateInstanceModal onClose={vi.fn()} onCreate={onCreate} groups={groups} defaultGroup="默认" globalMemoryMb={8192} />)

    expect(screen.getByRole('button', { name: '跟随全局（8192 MB）' }).getAttribute('aria-pressed')).toBe('true')
    expect(screen.queryByLabelText('最大内存（MB）')).toBeNull()
    openVersionSelector()
    fireEvent.click(screen.getByRole('button', { name: '创建并安装' }))

    await waitFor(() => expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ memoryMode: 'global', memoryMb: 8192 })))
  })

  it('allows an explicit custom memory value', async () => {
    const onCreate = vi.fn<(config: InstanceConfig) => Promise<void>>().mockResolvedValue(undefined)
    render(<CreateInstanceModal onClose={vi.fn()} onCreate={onCreate} groups={groups} defaultGroup="默认" globalMemoryMb={8192} />)

    fireEvent.click(screen.getByRole('button', { name: '自定义' }))
    const memoryInput = screen.getByLabelText('最大内存（MB）')
    fireEvent.change(memoryInput, { target: { value: '6144' } })
    openVersionSelector()
    fireEvent.click(screen.getByRole('button', { name: '创建并安装' }))

    await waitFor(() => expect(onCreate).toHaveBeenCalledWith(expect.objectContaining({ memoryMode: 'custom', memoryMb: 6144 })))
  })
})
