/** 验证切换登录来源时保留独立页面布局与表单滚动容器，且不再以弹窗呈现。 */
import { fireEvent, render, screen, within } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { AccountsController, ProviderView } from '../types/account'
import { AccountsView } from './AccountsView'

function provider(kind: string, displayName: string): ProviderView {
  return {
    kind, displayName, implemented: true, description: '',
    capabilities: { interactive: kind === 'microsoft', refresh: false, validate: false, logout: false, skinUpload: false, multipleProfiles: false },
  }
}

it('切换微软和离线账号时，保留页面布局与表单滚动区', () => {
  const action = vi.fn(async () => {})
  const controller: AccountsController = {
    providers: [provider('microsoft', '微软账号'), provider('offline', '离线账号')],
    accounts: [], selectedAccountId: '', currentAccount: null, login: null, error: null,
    loading: false, loginBusy: false, clearError: vi.fn(), reload: action, startLogin: action,
    pollLogin: action, selectProfile: action, cancelLogin: action, selectAccount: action,
    deleteAccount: action, refreshAccount: action, resolveSite: async () => null,
  }
  render(<AccountsView controller={controller} />)
  // 页面形态：标题是 h1，不再有 dialog 角色。
  const heading = screen.getByRole('heading', { level: 1, name: '账号管理' })
  expect(heading).toBeTruthy()
  expect(screen.queryByRole('dialog')).toBeNull()
  const savedPane = screen.getByRole('region', { name: '已保存账号列表' })
  const addPane = screen.getByRole('region', { name: '添加账号' })
  const offline = within(addPane).getByRole('tab', { name: '离线账号' })
  const formScroll = offline.closest('.overflow-y-auto')
  expect(formScroll).not.toBeNull()
  fireEvent.click(offline)
  expect(offline.getAttribute('aria-selected')).toBe('true')
  expect(screen.getByRole('heading', { level: 1, name: '账号管理' })).toBe(heading)
  expect(screen.getByRole('region', { name: '已保存账号列表' })).toBe(savedPane)
  expect(screen.getByRole('region', { name: '添加账号' })).toBe(addPane)
  expect(offline.closest('.overflow-y-auto')).toBe(formScroll)
})
