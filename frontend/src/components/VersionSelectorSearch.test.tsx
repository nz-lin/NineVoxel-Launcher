import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { VersionSummary } from '../types/version'

const listAllVersions = vi.fn()
const mockUseVersions = vi.fn()
const resolveRequirement = vi.fn()
const runtimeList = vi.fn()

vi.mock('../services/version', () => ({
  listAllVersions: (...args: unknown[]) => listAllVersions(...args),
}))
vi.mock('../hooks/useVersions', () => ({
  useVersions: (...args: unknown[]) => mockUseVersions(...args),
}))
vi.mock('../services/runtime', () => ({
  runtimeService: {
    resolveRequirement: (...args: unknown[]) => resolveRequirement(...args),
    list: (...args: unknown[]) => runtimeList(...args),
  },
}))

import { VersionSelectorModal } from './VersionSelectorModal'

const versionItem = (id: string, type = 'old_beta'): VersionSummary => ({
  id, type: type as VersionSummary['type'], releaseTime: '2012-01-01T00:00:00Z', sha1: '', size: 0,
  installed: false, verified: false,
  compat: { evaluated: true, metadataSupported: true, installSupported: true, launchSupported: true, loaderSupported: true },
})

describe('VersionSelectorModal 全量搜索与内层 Esc', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockUseVersions.mockReturnValue({
      items: [versionItem('1.20.1', 'release')],
      total: 600,
      loading: false, errorCode: '', errorMessage: '', stale: false,
      typeFilter: 'release', setTypeFilter: vi.fn(), reload: vi.fn(),
    })
    listAllVersions.mockResolvedValue([versionItem('1.20.1', 'release'), versionItem('b1.7.3')])
    runtimeList.mockResolvedValue({ items: [] })
  })

  afterEach(() => {
    cleanup()
  })

  it('搜索框输入首屏 200 条之外的古老版本时，通过全量列表找到并显示', async () => {
    render(<VersionSelectorModal selectedVersion="1.20.1" onSelect={vi.fn()} onClose={vi.fn()} />)
    expect(screen.queryByText('b1.7.3')).toBeNull()

    fireEvent.change(screen.getByPlaceholderText(/搜索版本号/), { target: { value: 'b1.7.3' } })
    await waitFor(() => expect(screen.getByText('b1.7.3')).toBeTruthy(), { timeout: 2000 })
    expect(listAllVersions).toHaveBeenCalledWith('release')
  })

  it('未输入搜索时可手动点击“加载全部”，Java 提示框打开时 Esc 只关提示框', async () => {
    const onClose = vi.fn()
    resolveRequirement.mockResolvedValue({ major: 21, source: 'manifest' })
    render(<VersionSelectorModal selectedVersion="26.1" onSelect={vi.fn()} onClose={onClose} />)

    fireEvent.click(screen.getByRole('button', { name: '加载全部' }))
    await screen.findByText('b1.7.3')

    fireEvent.click(screen.getByText('1.20.1').closest('button')!)
    fireEvent.click(screen.getByRole('button', { name: '使用此版本' }))
    await screen.findByRole('alertdialog')

    fireEvent.keyDown(document, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
    expect(screen.getByText('选择 Minecraft 版本')).toBeTruthy()
    expect(onClose).not.toHaveBeenCalled()
  })
})
