import { render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { AccountAvatar } from './AccountAvatar'

const fetchAccountAvatarMock = vi.fn()

vi.mock('../services/account', () => ({
  fetchAccountAvatar: (accountId: string) => fetchAccountAvatarMock(accountId),
}))

afterEach(() => {
  fetchAccountAvatarMock.mockReset()
})

describe('AccountAvatar', () => {
  it('传入 accountId 时优先展示后端裁剪的真实皮肤头像', async () => {
    const dataURL = 'data:image/png;base64,AAAA'
    fetchAccountAvatarMock.mockResolvedValue(dataURL)

    const { container } = render(
      <AccountAvatar
        name="Fall_forever"
        skinUrl="https://textures.minecraft.net/texture/abc"
        accountId="acc-real"
        size={32}
      />,
    )

    await waitFor(() => {
      const img = container.querySelector(`img[src="${dataURL}"]`)
      expect(img).not.toBeNull()
    })
    expect(fetchAccountAvatarMock).toHaveBeenCalledWith('acc-real')
    // 不应再退回首字母占位。
    expect(screen.queryByText('F')).toBeNull()
  })

  it('后端返回空串（离线账号无皮肤）时显示首字母占位', async () => {
    fetchAccountAvatarMock.mockResolvedValue('')

    render(<AccountAvatar name="dsada" skinUrl="" accountId="acc-offline" size={32} />)

    await waitFor(() => {
      expect(fetchAccountAvatarMock).toHaveBeenCalledWith('acc-offline')
    })
    expect(screen.getByText('D')).not.toBeNull()
  })

  it('未提供 accountId 时走后端之外的直连兜底，不调用后端接口', () => {
    const skinURL = 'https://textures.minecraft.net/texture/def'
    const { container } = render(
      <AccountAvatar name="LoginProfile" skinUrl={skinURL} size={40} />,
    )

    const img = container.querySelector(`img[src="${skinURL}"]`)
    expect(img).not.toBeNull()
    expect(fetchAccountAvatarMock).not.toHaveBeenCalled()
  })
})
