import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { ComponentProps } from 'react'
import { beforeEach, describe, expect, it, vi } from 'vitest'

const { mockListVersions } = vi.hoisted(() => ({
  mockListVersions: vi.fn(),
}))

vi.mock('../services/runtime', () => ({
  runtimeService: {
    listVersions: mockListVersions,
  },
}))

import { JavaRuntimeManagerModal } from './JavaRuntimeManagerModal'
import type { JavaRuntime } from '../types/launcher'
import type { RuntimeInstallProgress } from '../types/runtime'

function baseProps(overrides: Partial<ComponentProps<typeof JavaRuntimeManagerModal>> = {}) {
  return {
    isOpen: true,
    onClose: vi.fn(),
    runtimes: [],
    onDownloadRuntime: vi.fn(),
    onDeleteRuntime: vi.fn(),
    onOpenFolder: vi.fn(),
    ...overrides,
  }
}

describe('JavaRuntimeManagerModal 动态下载与取消', () => {
  beforeEach(() => {
    mockListVersions.mockReset()
    mockListVersions.mockResolvedValue([25, 21, 17, 16, 8])
  })

  it('下载阶段点击取消下载会用进度 taskId 调用 onCancelInstall，重复点击只提交一次', () => {
    const onCancelInstall = vi.fn()
    const progress: RuntimeInstallProgress = {
      taskId: 'runtime-install-21',
      phase: 'downloading',
      progress: 0.35,
      errorCode: '',
    }
    render(
      <JavaRuntimeManagerModal
        {...baseProps({ installProgress: progress, onCancelInstall })}
      />,
    )

    const cancelButton = screen.getByRole('button', { name: '取消下载' })
    fireEvent.click(cancelButton)
    fireEvent.click(cancelButton)
    expect(onCancelInstall).toHaveBeenCalledExactlyOnceWith('runtime-install-21')
  })

  it('提交阶段显示正在完成、无法取消；已取消阶段显示已取消文案且不再提供取消按钮', () => {
    const onCancelInstall = vi.fn()
    const props = baseProps({ onCancelInstall })
    const { rerender } = render(
      <JavaRuntimeManagerModal
        {...props}
        installProgress={{
          taskId: 'runtime-install-21', phase: 'committing', progress: 0.9, errorCode: '',
        }}
      />,
    )
    expect(screen.getByText('正在完成，无法取消')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /取消/ })).toBeNull()
    expect(onCancelInstall).not.toHaveBeenCalled()

    rerender(
      <JavaRuntimeManagerModal
        {...props}
        installProgress={{
          taskId: 'runtime-install-21', phase: 'cancelled', progress: 0.4, errorCode: '',
        }}
      />,
    )
    expect(screen.getByText('已取消下载 Java 运行时')).toBeTruthy()
    expect(screen.queryByText(/安装失败/)).toBeNull()
    expect(screen.queryByRole('button', { name: /取消/ })).toBeNull()
  })

  it('未提供 onCancelInstall 时下载中也不显示取消按钮', () => {
    render(
      <JavaRuntimeManagerModal
        {...baseProps({
          installProgress: {
            taskId: 'runtime-install-21', phase: 'downloading', progress: 0.2, errorCode: '',
          },
        })}
      />,
    )
    expect(screen.getByText('正在下载 Java 运行时…')).toBeTruthy()
    expect(screen.queryByRole('button', { name: '取消下载' })).toBeNull()
  })

  it('initialDownloadMajor 为正数时自动展开下载子面板并预选该版本，许可默认不勾选', async () => {
    const onDownloadRuntime = vi.fn()
    render(
      <JavaRuntimeManagerModal
        {...baseProps({ initialDownloadMajor: 17, onDownloadRuntime })}
      />,
    )

    expect(await screen.findByText('一键下载本地 Java 运行时')).toBeTruthy()
    await waitFor(() => expect(screen.getAllByRole('combobox')).toHaveLength(1))
    const [majorSelect] = screen.getAllByRole('combobox') as HTMLSelectElement[]
    expect(majorSelect.value).toBe('17')

    const license = screen.getByRole('checkbox') as HTMLInputElement
    expect(license.checked).toBe(false)
    const start = screen.getByRole('button', { name: /立即开始下载/ }) as HTMLButtonElement
    expect(start.disabled).toBe(true)
    expect(start.textContent).toContain('Java 17')
    expect(screen.getByText(/Java 由 Azul Zulu 提供/)).toBeTruthy()

    fireEvent.click(license)
    expect(start.disabled).toBe(false)
    fireEvent.click(start)
    expect(onDownloadRuntime).toHaveBeenCalledExactlyOnceWith(17)
  })

  it('initialDownloadMajor=16 在固定版本列表中可触发下载', async () => {
    mockListVersions.mockResolvedValue([25, 21, 17, 16, 8])
    const onDownloadRuntime = vi.fn()
    render(
      <JavaRuntimeManagerModal
        {...baseProps({ initialDownloadMajor: 16, onDownloadRuntime })}
      />,
    )

    expect(await screen.findByText('一键下载本地 Java 运行时')).toBeTruthy()
    await waitFor(() => expect(screen.getAllByRole('combobox')).toHaveLength(1))
    const [majorSelect] = screen.getAllByRole('combobox') as HTMLSelectElement[]
    expect(majorSelect.value).toBe('16')
    expect(Array.from(majorSelect.options).map((option) => Number(option.value))).toContain(16)
    expect(majorSelect.selectedOptions[0]?.textContent).toContain('Java 16')

    fireEvent.click(screen.getByRole('checkbox'))
    const start = screen.getByRole('button', {
      name: /立即开始下载 Azul Zulu Java 16/,
    }) as HTMLButtonElement
    expect(start.disabled).toBe(false)
    fireEvent.click(start)
    expect(onDownloadRuntime).toHaveBeenCalledExactlyOnceWith(16)
  })

  it('不再提供发行版供应商选择，版本列表固定来自后端', async () => {
    render(<JavaRuntimeManagerModal {...baseProps({ initialDownloadMajor: 16 })} />)

    expect(await screen.findByText('一键下载本地 Java 运行时')).toBeTruthy()
    await waitFor(() => expect(mockListVersions).toHaveBeenCalledTimes(1))
    expect(mockListVersions).toHaveBeenCalledWith()
    expect(screen.queryByText(/发行版供应商/)).toBeNull()
    expect(screen.getAllByRole('combobox')).toHaveLength(1)
    const [majorSelect] = screen.getAllByRole('combobox') as HTMLSelectElement[]
    expect(majorSelect.value).toBe('16')
    expect(Array.from(majorSelect.options).map((option) => Number(option.value))).toEqual([25, 21, 17, 16, 8])
    expect(screen.queryByText(/Temurin|Adoptium/)).toBeNull()
  })

  it('关闭后以同一 initialDownloadMajor 再次打开会重新展开并重置许可勾选', async () => {
    const props = baseProps({ initialDownloadMajor: 16 })
    const { rerender } = render(
      <JavaRuntimeManagerModal {...props} isOpen={false} />,
    )
    expect(screen.queryByText('一键下载本地 Java 运行时')).toBeNull()

    rerender(<JavaRuntimeManagerModal {...props} isOpen />)
    expect(await screen.findByText('一键下载本地 Java 运行时')).toBeTruthy()
    await waitFor(() => expect(screen.getAllByRole('combobox')).toHaveLength(1))
    const license = screen.getByRole('checkbox') as HTMLInputElement
    fireEvent.click(license)
    expect(license.checked).toBe(true)

    rerender(<JavaRuntimeManagerModal {...props} isOpen={false} initialDownloadMajor={null} />)
    rerender(<JavaRuntimeManagerModal {...props} isOpen initialDownloadMajor={16} />)
    expect(await screen.findByText('一键下载本地 Java 运行时')).toBeTruthy()
    const reopenedLicense = screen.getByRole('checkbox') as HTMLInputElement
    expect(reopenedLicense.checked).toBe(false)
    expect((screen.getByRole('button', { name: /立即开始下载/ }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('initialDownloadMajor 为空或非正数时保持普通主弹窗，不自动展开下载子面板', () => {
    const props = baseProps()
    const { rerender } = render(
      <JavaRuntimeManagerModal {...props} initialDownloadMajor={null} />,
    )
    expect(screen.getByText('Java 管理')).toBeTruthy()
    expect(screen.queryByText('一键下载本地 Java 运行时')).toBeNull()

    rerender(<JavaRuntimeManagerModal {...props} initialDownloadMajor={0} />)
    expect(screen.getByText('Java 管理')).toBeTruthy()
    expect(screen.queryByText('一键下载本地 Java 运行时')).toBeNull()

    rerender(<JavaRuntimeManagerModal {...props} initialDownloadMajor={-3} />)
    expect(screen.getByText('Java 管理')).toBeTruthy()
    expect(screen.queryByText('一键下载本地 Java 运行时')).toBeNull()
  })

  it('多个本机 Java 并列展示，移除只调用本机解绑回调', () => {
    const onRemoveLocalRuntime = vi.fn()
    const onDeleteRuntime = vi.fn()
    const locals: JavaRuntime[] = [17, 21].map((major) => ({
      id: `local-${major}`,
      majorVersion: major,
      vendor: 'Adoptium',
      versionString: `${major}.0.9`,
      architecture: 'x64',
      isDownloadedByLauncher: false,
      status: 'ready',
    }))
    render(<JavaRuntimeManagerModal {...baseProps({
      runtimes: locals,
      onRemoveLocalRuntime,
      onDeleteRuntime,
    })} />)

    expect(screen.getByText('Java 17 运行时')).toBeTruthy()
    expect(screen.getByText('Java 21 运行时')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: '移除本机 Java 17 绑定' }))
    expect(onRemoveLocalRuntime).toHaveBeenCalledExactlyOnceWith('local-17')
    expect(onDeleteRuntime).not.toHaveBeenCalled()

    fireEvent.click(screen.getByRole('button', { name: '绑定本地 Java' }))
    expect(screen.getByText(/每次选择都会新增一条独立绑定/)).toBeTruthy()
    expect(screen.getByText('当前已手动绑定 2 个本机 Java；可继续添加其他版本。')).toBeTruthy()
  })
})
