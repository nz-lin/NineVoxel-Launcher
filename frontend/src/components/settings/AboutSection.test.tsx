import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { LegalComponent, LegalDocument, LegalOverview } from '../../types/legal'

/** 许可服务与外链打开函数统一 mock，避免测试加载真实 Wails 绑定与 @wailsio/runtime。 */
const { mockFetchLegalOverview, mockOpenExternalUrl } = vi.hoisted(() => ({
  mockFetchLegalOverview: vi.fn(),
  mockOpenExternalUrl: vi.fn(),
}))

vi.mock('../../services/legal', () => ({
  fetchLegalOverview: (...args: unknown[]) => mockFetchLegalOverview(...args),
}))

vi.mock('../../services/window', () => ({
  openExternalUrl: (...args: unknown[]) => mockOpenExternalUrl(...args),
}))

import { AboutSection } from './AboutSection'

/** WebView2 官方分发说明地址（与组件内常量保持一致）。 */
const WEBVIEW2_URL =
  'https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution'

/** 全部许可文件相对路径，前 7 个都有对应文档，最后一个组件故意缺文档。 */
const LICENSE_PATHS = [
  'licenses/go/github.com/adrg/xdg/LICENSE',
  'licenses/go/modernc.org/sqlite/LICENSE',
  'licenses/go/modernc.org/sqlite/LICENSE-3RD-PARTY.md',
  'licenses/go/modernc.org/sqlite/LICENSE-SQLITE',
  'licenses/go/modernc.org/sqlite/LICENSE-SQLITE_VEC',
  'licenses/frontend/@wailsio/runtime/LICENSE',
  'licenses/java/asm/LICENSE-ASM.txt',
]

/** 构造覆盖单许可、多许可、补充说明与缺文档四种情况的许可快照。 */
function buildOverview(): LegalOverview {
  const components: LegalComponent[] = [
    {
      id: 'go/github.com/adrg/xdg',
      group: 'go',
      name: 'github.com/adrg/xdg',
      version: 'v0.5.3',
      license: 'MIT',
      licenseFiles: [LICENSE_PATHS[0] as string],
    },
    {
      id: 'go/modernc.org/sqlite',
      group: 'go',
      name: 'modernc.org/sqlite',
      version: 'v1.61.0',
      license: 'BSD-3-Clause',
      licenseFiles: LICENSE_PATHS.slice(1, 5),
    },
    {
      id: 'frontend/@wailsio/runtime',
      group: 'frontend',
      name: '@wailsio/runtime',
      version: '3.0.0',
      license: 'MIT',
      note: '该 npm 包未随附 LICENSE 文件；许可文本回退复制自同源 Wails v3 仓库。',
      licenseFiles: [LICENSE_PATHS[5] as string],
    },
    {
      id: 'java/asm',
      group: 'java',
      name: 'ASM',
      version: '9.9.1',
      license: 'BSD-3-Clause',
      licenseFiles: [LICENSE_PATHS[6] as string],
    },
    {
      id: 'go/missing/example',
      group: 'go',
      name: 'missing/example',
      version: 'v0.0.1',
      license: 'MIT',
      licenseFiles: ['licenses/go/missing/example/LICENSE'],
    },
  ]

  const documents: LegalDocument[] = [
    {
      path: 'LICENSE',
      title: 'NineVoxel Launcher 许可（MIT）',
      group: 'project',
      content: 'MIT LICENSE TEXT\n\nPermission is hereby granted, free of charge.',
    },
    {
      path: 'THIRD_PARTY_NOTICES.md',
      title: '第三方声明与组件清单',
      group: 'notice',
      content: 'THIRD PARTY NOTICES BODY',
    },
    ...LICENSE_PATHS.map((path) => ({
      path,
      title: `许可全文：${path.split('/').pop()}`,
      group: path.includes('/go/') ? 'go' : path.includes('/frontend/') ? 'frontend' : 'java',
      content: `FULL TEXT: ${path}\n\n许可证正文内容。`,
    })),
  ]

  return { components, documents }
}

/** 渲染「关于与许可」页签主体。 */
function renderAbout(appVersion?: string) {
  return render(<AboutSection appVersion={appVersion} />)
}

describe('AboutSection 关于与许可', () => {
  beforeEach(() => {
    mockOpenExternalUrl.mockResolvedValue(true)
  })

  it('加载成功后展示版本、分组、组件、许可入口、补充说明与 WebView2 说明', async () => {
    mockFetchLegalOverview.mockResolvedValue(buildOverview())
    renderAbout('2.4.0')

    // 第一张卡片：应用信息与版本。
    expect(await screen.findByText('v2.4.0')).toBeTruthy()
    expect(screen.getByRole('heading', { name: /关于 NineVoxel Launcher/ })).toBeTruthy()
    expect(screen.getByText('Copyright (c) 2026 NineVoxel')).toBeTruthy()
    expect(
      (screen.getByRole('button', { name: 'NineVoxel Launcher 许可（MIT）' }) as HTMLButtonElement)
        .disabled,
    ).toBe(false)
    expect(
      (screen.getByRole('button', { name: '第三方声明' }) as HTMLButtonElement).disabled,
    ).toBe(false)

    // 第二张卡片：三个分组与组件明细。
    expect(screen.getByRole('heading', { name: '第三方组件与许可' })).toBeTruthy()
    expect(screen.getByText('Go 模块')).toBeTruthy()
    expect(screen.getByText('前端运行时')).toBeTruthy()
    expect(screen.getByText('Java Agent')).toBeTruthy()
    expect(screen.getByText('github.com/adrg/xdg')).toBeTruthy()
    expect(screen.getByText('v0.5.3')).toBeTruthy()
    expect(screen.getAllByText('MIT').length).toBeGreaterThanOrEqual(2)
    expect(screen.getAllByText('BSD-3-Clause').length).toBe(2)
    expect(screen.getByText('modernc.org/sqlite')).toBeTruthy()
    expect(screen.getByText('ASM')).toBeTruthy()

    // 组件补充说明。
    expect(screen.getByText(/该 npm 包未随附 LICENSE 文件/)).toBeTruthy()

    // 多许可组件逐文件提供按钮（同名 LICENSE 靠相对子路径区分）。
    expect(
      screen.getByRole('button', {
        name: '查看 modernc.org/sqlite 的许可文件：LICENSE-SQLITE',
      }),
    ).toBeTruthy()
    expect(
      screen.getByRole('button', {
        name: '查看 modernc.org/sqlite 的许可文件：LICENSE-SQLITE_VEC',
      }),
    ).toBeTruthy()
    expect(
      screen.getByRole('button', {
        name: '查看 modernc.org/sqlite 的许可文件：LICENSE-3RD-PARTY.md',
      }),
    ).toBeTruthy()
    // 单许可组件显示通用「查看许可」按钮。
    expect(screen.getByRole('button', { name: '查看 github.com/adrg/xdg 的许可文件' })).toBeTruthy()
    expect(screen.getByRole('button', { name: '查看 ASM 的许可文件' })).toBeTruthy()

    // 声明了文件但后端无全文时渲染禁用入口。
    const missingButton = screen.getByRole('button', { name: '许可文本暂不可用' })
    expect((missingButton as HTMLButtonElement).disabled).toBe(true)

    // 说明区：非官方声明 + WebView2 引导程序说明。
    expect(
      screen.getByText(/与 Mojang Studios、Microsoft 或 Minecraft 官方没有关联/),
    ).toBeTruthy()
    expect(screen.getByText('MicrosoftEdgeWebview2Setup.exe')).toBeTruthy()
    expect(
      screen.getByText(/仅在系统缺少 WebView2 运行时时由安装程序调用/),
    ).toBeTruthy()
    const externalLink = screen.getByRole('link', { name: /Microsoft WebView2 分发说明/ })
    expect(externalLink.getAttribute('href')).toBe(WEBVIEW2_URL)
    expect(screen.getByText(WEBVIEW2_URL)).toBeTruthy()

    fireEvent.click(externalLink)
    expect(mockOpenExternalUrl).toHaveBeenCalledWith(WEBVIEW2_URL)
  })

  it('多许可组件可按具体文件打开弹窗显示全文，Esc 关闭后可再次打开', async () => {
    mockFetchLegalOverview.mockResolvedValue(buildOverview())
    renderAbout()
    await screen.findByText('第三方组件与许可')

    fireEvent.click(
      screen.getByRole('button', {
        name: '查看 modernc.org/sqlite 的许可文件：LICENSE-SQLITE',
      }),
    )

    const dialog = await screen.findByRole('dialog')
    expect(dialog.getAttribute('aria-label')).toBe('许可全文：LICENSE-SQLITE')
    expect(dialog.textContent).toContain(
      'FULL TEXT: licenses/go/modernc.org/sqlite/LICENSE-SQLITE',
    )
    // 头部展示相对路径，正文使用等宽 pre 并允许换行。
    expect(dialog.textContent).toContain('licenses/go/modernc.org/sqlite/LICENSE-SQLITE')
    const pre = dialog.querySelector('pre')
    expect(pre).toBeTruthy()
    expect(pre?.className).toContain('whitespace-pre-wrap')

    fireEvent.keyDown(document.body, { key: 'Escape' })
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())

    // 关闭后可打开另一个许可文件。
    fireEvent.click(screen.getByRole('button', { name: '查看 ASM 的许可文件' }))
    const secondDialog = await screen.findByRole('dialog')
    expect(secondDialog.textContent).toContain(
      'FULL TEXT: licenses/java/asm/LICENSE-ASM.txt',
    )
  })

  it('点击遮罩可关闭许可弹窗', async () => {
    mockFetchLegalOverview.mockResolvedValue(buildOverview())
    renderAbout()
    await screen.findByText('第三方组件与许可')

    fireEvent.click(screen.getByRole('button', { name: '查看 ASM 的许可文件' }))
    const dialog = await screen.findByRole('dialog')
    // 点击弹窗内部不关闭。
    fireEvent.click(dialog)
    expect(screen.getByRole('dialog')).toBeTruthy()
    // 点击遮罩（dialog 的父节点）关闭。
    const backdrop = dialog.parentElement as HTMLElement
    fireEvent.click(backdrop)
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  })

  it('加载失败显示友好说明与重试，点击重试后重新请求并展示内容', async () => {
    mockFetchLegalOverview
      .mockRejectedValueOnce(new Error('binding unavailable'))
      .mockResolvedValueOnce(buildOverview())
    renderAbout('1.0.0')

    const alert = await screen.findByRole('alert')
    expect(alert.textContent).toContain('许可信息暂时无法加载')
    expect(mockFetchLegalOverview).toHaveBeenCalledTimes(1)
    // 失败时项目级入口保持禁用。
    expect(
      (screen.getByRole('button', { name: 'NineVoxel Launcher 许可（MIT）' }) as HTMLButtonElement)
        .disabled,
    ).toBe(true)

    fireEvent.click(screen.getByRole('button', { name: '重试' }))

    expect(await screen.findByText('Go 模块')).toBeTruthy()
    expect(mockFetchLegalOverview).toHaveBeenCalledTimes(2)
    expect(
      (screen.getByRole('button', { name: 'NineVoxel Launcher 许可（MIT）' }) as HTMLButtonElement)
        .disabled,
    ).toBe(false)
  })

  it('未传入版本号时显示 v—，许可数据加载后应用版本占位仍不被组件版本替换', async () => {
    mockFetchLegalOverview.mockResolvedValue(buildOverview())
    renderAbout()

    expect(screen.getByText('v—')).toBeTruthy()
    await screen.findByText('Go 模块')
    expect(screen.getByText('v—')).toBeTruthy()
  })
})
