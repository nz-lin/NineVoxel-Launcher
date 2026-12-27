/** 验证切换登录来源时保留同一个固定尺寸、内部滚动的弹窗。 */
import { fireEvent, render, screen, within } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import type { AccountsController, ProviderView } from '../types/account'
import { AccountManagerModal } from './AccountManagerModal'

function provider(kind: string, displayName: string): ProviderView {
  return {
    kind, displayName, implemented: true, description: '',
    capabilities: { interactive: kind === 'microsoft', refresh: false, validate: false, logout: false, skinUpload: false, multipleProfiles: false },
  }
}

it('切换微软和离线账号时，保留弹窗外框、关闭按钮和表单滚动区', () => {
  const action = vi.fn(async () => {})
  const controller: AccountsController = {
    providers: [provider('microsoft', '微软账号'), provider('offline', '离线账号')],
    accounts: [], selectedAccountId: '', currentAccount: null, login: null, error: null,
    loading: false, loginBusy: false, clearError: vi.fn(), reload: action, startLogin: action,
    pollLogin: action, selectProfile: action, cancelLogin: action, selectAccount: action,
    deleteAccount: action, refreshAccount: action, resolveSite: async () => null,
  }
  render(<AccountManagerModal isOpen controller={controller} onClose={vi.fn()} />)
  const dialog = screen.getByRole('dialog', { name: '账号管理' })
  const close = within(dialog).getByRole('button', { name: '关闭账号管理' })
  const offline = within(dialog).getByRole('tab', { name: '离线账号' })
  const formScroll = offline.closest('.overflow-y-auto')
  expect(formScroll).not.toBeNull()
  expect(dialog.classList.contains('h-[min(760px,85vh)]')).toBe(true)
  fireEvent.click(offline)
  expect(offline.getAttribute('aria-selected')).toBe('true')
  expect(screen.getByRole('dialog', { name: '账号管理' })).toBe(dialog)
  expect(within(dialog).getByRole('button', { name: '关闭账号管理' })).toBe(close)
  expect(offline.closest('.overflow-y-auto')).toBe(formScroll)
})
