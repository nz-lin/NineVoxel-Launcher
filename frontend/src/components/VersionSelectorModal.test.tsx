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

  it('已有兼容 Java 时直接选中，不弹 Java 提示框', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    mockResolveRequirement.mockResolvedValue({ major: 21, source: 'metadata' })
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    await waitFor(() => expect(onSelect).toHaveBeenCalledWith('26.1'))
    expect(onClose).toHaveBeenCalledOnce()
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('没有兼容 Java 时提示所需大版本，可前往 Java 管理下载并保留已选版本', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    const onOpenJavaManager = vi.fn()
    mockResolveRequirement.mockResolvedValue({ major: 21, source: 'metadata' })
    mockRuntimeList.mockResolvedValue({ items: [{ runtimeId: 'java-17', majorVersion: 17, compatible: true }], selectedRuntimeId: 'java-17' })
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} onOpenJavaManager={onOpenJavaManager} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    expect(await screen.findByRole('alertdialog', { name: 'Minecraft 26.1 需要 Java 21' })).toBeTruthy()
    expect(screen.getByText(/当前没有检测到 Java 21/)).toBeTruthy()
    expect(onSelect).not.toHaveBeenCalled()
    expect(screen.queryByRole('button', { name: '继续使用此版本' })).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: '前往 Java 管理下载' }))
    expect(onSelect).toHaveBeenCalledWith('26.1')
    expect(onOpenJavaManager).toHaveBeenCalledWith(21)
    expect(onClose).toHaveBeenCalledOnce()
  })

  it('“返回选择”只关闭提示框，不选中版本也不打开 Java 管理', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    const onOpenJavaManager = vi.fn()
    mockResolveRequirement.mockResolvedValue({ major: 21, source: 'metadata' })
    mockRuntimeList.mockResolvedValue({ items: [], selectedRuntimeId: '' })
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} onOpenJavaManager={onOpenJavaManager} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    expect(await screen.findByRole('alertdialog')).toBeTruthy()

    fireEvent.click(screen.getByRole('button', { name: '返回选择' }))
    expect(screen.queryByRole('alertdialog')).toBeNull()
    expect(onSelect).not.toHaveBeenCalled()
    expect(onOpenJavaManager).not.toHaveBeenCalled()
    expect(onClose).not.toHaveBeenCalled()
  })

  it('元数据无法读取时不弹框，直接允许用户继续', async () => {
    const onSelect = vi.fn()
    const onClose = vi.fn()
    mockResolveRequirement.mockRejectedValue(new Error('metadata unavailable'))
    render(<VersionSelectorModal selectedVersion="" onSelect={onSelect} onClose={onClose} />)

    fireEvent.click(screen.getByText('26.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    await waitFor(() => expect(onSelect).toHaveBeenCalledWith('26.1'))
    expect(onClose).toHaveBeenCalledOnce()
    expect(screen.queryByRole('alertdialog')).toBeNull()
  })

  it('已回归验证的版本显示已测试可启动，未验证版本仍提示暂无法判断兼容性', () => {
    const baseItem = {
      type: 'release' as const, releaseTime: '2026-12-01T00:00:00Z', sha1: 'abc', size: 1234,
      installed: false, verified: false,
      compat: { evaluated: false, metadataSupported: false, installSupported: false, launchSupported: false, loaderSupported: false },
    }
    mockUseVersions.mockReturnValue({
      items: [
        { ...baseItem, id: '1.20.1' },
        { ...baseItem, id: '1.0', loaderSupport: { known: true, supported: [], blocked: { forge: 'forge_legacy_unsupported' } } },
        { ...baseItem, id: '99.9' },
      ],
      loading: false, errorCode: '', errorMessage: '', stale: false,
      setTypeFilter: vi.fn(), reload: vi.fn(),
    })
    render(<VersionSelectorModal selectedVersion="" onSelect={vi.fn()} onClose={vi.fn()} />)

    expect(screen.getAllByText('已测试可启动')).toHaveLength(2)
    expect(screen.getAllByText('暂无法判断兼容性')).toHaveLength(1)
  })
})
