import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { RuntimeInstallProgress } from '../types/runtime'
import { JavaRequiredDialog, type JavaRequiredDialogProps } from './JavaRequiredDialog'

function baseProps(overrides: Partial<JavaRequiredDialogProps> = {}) {
  return {
    isOpen: true,
    instanceName: '测试实例',
    requiredMajor: 21,
    installProgress: null as RuntimeInstallProgress | null,
    onDownload: vi.fn(),
    onCancelDownload: vi.fn(),
    onChooseLocal: vi.fn(async () => ({ ok: true, message: '' })),
    onOpenManager: vi.fn(),
    onClose: vi.fn(),
    ...overrides,
  }
}

describe('JavaRequiredDialog 下载取消与终态', () => {
  it('下载中显示取消下载并用进度 taskId 调用 onCancelDownload，重复点击只提交一次', () => {
    const onCancelDownload = vi.fn()
    const onDownload = vi.fn()
    render(
      <JavaRequiredDialog
        {...baseProps({
          onDownload,
          onCancelDownload,
          installProgress: {
            taskId: 'runtime-install-21', phase: 'downloading', progress: 0.4, errorCode: '',
          },
        })}
      />,
    )

    const downloadButton = screen.getByRole('button', { name: '正在下载…' }) as HTMLButtonElement
    expect(downloadButton.disabled).toBe(true)
    expect((screen.getByRole('checkbox') as HTMLInputElement).disabled).toBe(true)

    const cancelButton = screen.getByRole('button', { name: '取消下载' })
    fireEvent.click(cancelButton)
    fireEvent.click(cancelButton)
    expect(onCancelDownload).toHaveBeenCalledExactlyOnceWith('runtime-install-21')
    expect(onDownload).not.toHaveBeenCalled()
  })

  it('提交阶段显示正在完成、无法取消，不提供取消按钮', () => {
    const onCancelDownload = vi.fn()
    render(
      <JavaRequiredDialog
        {...baseProps({
          onCancelDownload,
          installProgress: {
            taskId: 'runtime-install-21', phase: 'committing', progress: 0.9, errorCode: '',
          },
        })}
      />,
    )
    expect(screen.getAllByText('正在校验并解压…').length).toBeGreaterThan(0)
    expect(screen.getByText('正在完成，无法取消')).toBeTruthy()
    expect(screen.queryByRole('button', { name: '取消下载' })).toBeNull()
    expect(screen.getByRole('button', { name: '正在校验并解压…' })).toBeTruthy()
    expect(onCancelDownload).not.toHaveBeenCalled()
  })

  it('cancelled 显示已取消下载而不是下载失败，且可重新勾选并再次点击下载', () => {
    const onDownload = vi.fn()
    const onCancelDownload = vi.fn()
    const props = baseProps({ onDownload, onCancelDownload, installProgress: null })
    const { rerender } = render(<JavaRequiredDialog {...props} />)

    const license = screen.getByRole('checkbox') as HTMLInputElement
    fireEvent.click(license)
    fireEvent.click(screen.getByRole('button', { name: '下载并安装 Java 21' }))
    expect(onDownload).toHaveBeenCalledExactlyOnceWith(21)

    rerender(
      <JavaRequiredDialog
        {...props}
        installProgress={{
          taskId: 'runtime-install-21', phase: 'downloading', progress: 0.3, errorCode: '',
        }}
      />,
    )
    fireEvent.click(screen.getByRole('button', { name: '取消下载' }))
    expect(onCancelDownload).toHaveBeenCalledExactlyOnceWith('runtime-install-21')

    rerender(
      <JavaRequiredDialog
        {...props}
        installProgress={{
          taskId: 'runtime-install-21', phase: 'cancelled', progress: 0.3, errorCode: '',
        }}
      />,
    )
    expect(screen.getByText('已取消下载 Java 运行时')).toBeTruthy()
    expect(screen.queryByText(/下载失败/)).toBeNull()
    expect(screen.queryByRole('button', { name: '取消下载' })).toBeNull()
    const retry = screen.getByRole('button', { name: '下载并安装 Java 21' }) as HTMLButtonElement
    expect(retry.disabled).toBe(false)
    expect((screen.getByRole('checkbox') as HTMLInputElement).disabled).toBe(false)
    fireEvent.click(retry)
    expect(onDownload).toHaveBeenLastCalledWith(21)
    expect(onDownload).toHaveBeenCalledTimes(2)
  })

  it('失败阶段仍显示失败文案且不显示已取消文案，可选择本机 Java 重试', () => {
    render(
      <JavaRequiredDialog
        {...baseProps({
          installProgress: {
            taskId: 'runtime-install-21', phase: 'failed', progress: 0.5, errorCode: 'RUNTIME_INSTALL_001',
          },
        })}
      />,
    )
    expect(screen.getByText(/下载失败（RUNTIME_INSTALL_001）/)).toBeTruthy()
    expect(screen.queryByText('已取消下载 Java 运行时')).toBeNull()
    expect(screen.queryByRole('button', { name: '取消下载' })).toBeNull()
  })

  it('未提供 onCancelDownload 时下载中不显示取消按钮', () => {
    render(
      <JavaRequiredDialog
        {...baseProps({
          onCancelDownload: undefined,
          installProgress: {
            taskId: 'runtime-install-21', phase: 'downloading', progress: 0.5, errorCode: '',
          },
        })}
      />,
    )
    expect(screen.getByRole('button', { name: '正在下载…' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: '取消下载' })).toBeNull()
  })
})
