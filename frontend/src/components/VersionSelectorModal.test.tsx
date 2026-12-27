import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { mockUseVersions, mockResolveRequirement, mockRuntimeList } = vi.hoisted(() => ({
  mockUseVersions: vi.fn(),
  mockResolveRequirement: vi.fn(),
  mockRuntimeList: vi.fn(),
}))

vi.mock('../hooks/useVersions', () => ({ useVersions: mockUseVersions }))
vi.mock('../services/runtime', () => ({
  runtimeService: {
    resolveRequirement: mockResolveRequirement,
    list: mockRuntimeList,
  },
}))

import { VersionSelectorModal } from './VersionSelectorModal'

describe('VersionSelectorModal Java requirement prompt', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseVersions.mockReturnValue({
      items: [{
        id: '26.1', type: 'release', releaseTime: '2026-12-01T00:00:00Z', sha1: 'abc', size: 1234,
        installed: false, verified: false,
        compat: { evaluated: false, metadataSupported: false, installSupported: false, launchSupported: false, loaderSupported: false },
      }],
      loading: false, errorCode: '', errorMessage: '', stale: false,
      setTypeFilter: vi.fn(), reload: vi.fn(),
    })
    mockRuntimeList.mockResolvedValue({
      items: [{ runtimeId: 'java-21', majorVersion: 21, compatible: true }],
      selectedRuntimeId: 'java-21',
    })
  })

  it('确认版本前显示实际 Java 要求，并说明已安装兼容版本', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    mockResolveRequirement.mockResolvedValue({ major: 21, source: 'metadata' })
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    expect(await screen.findByRole('alertdialog', { name: 'Minecraft 26.1 需要 Java 21' })).toBeTruthy()
    expect(screen.getByText('已找到兼容的 Java 21。选择该版本后可以继续创建实例。')).toBeTruthy()
    expect(onSelect).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '继续使用此版本' }))
    expect(onSelect).toHaveBeenCalledWith('26.1')
    expect(onClose).toHaveBeenCalledOnce()
  })

  it('元数据无法读取时显示未知要求，仍允许用户继续', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    mockResolveRequirement.mockRejectedValue(new Error('metadata unavailable'))
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    await waitFor(() => expect(screen.getByRole('alertdialog', { name: '暂时无法确认 Java 要求' })).toBeTruthy())
    fireEvent.click(screen.getByRole('button', { name: '继续使用此版本' }))
    expect(onSelect).toHaveBeenCalledWith('26.1')
    expect(onClose).toHaveBeenCalledOnce()
  })
})
