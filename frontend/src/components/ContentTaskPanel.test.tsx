import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { ContentTask } from '../types/content'
import { ContentTaskPanel, taskStatusLabel } from './ContentTaskPanel'

const runningTask: ContentTask = {
  taskId: 't-running', instanceId: 'inst-a', projectId: 'SODIUM', kind: 'mod',
  phase: 'downloading', current: 1, total: 2, status: 'running', attempt: 1,
  createdAtMs: 1, updatedAtMs: 2,
}

const failedTask: ContentTask = {
  taskId: 't-failed', instanceId: 'inst-a', projectId: 'IRIS', projectTitle: 'Iris Shaders', kind: 'shader',
  phase: 'verifying', current: 2, total: 2, status: 'failed', error: 'SHA-512 校验失败',
  attempt: 1, createdAtMs: 3, updatedAtMs: 4,
}

describe('ContentTaskPanel', () => {
  it('显示真实阶段进度与失败原因；运行中可取消，失败后可重试', () => {
    const onCancel = vi.fn()
    const onRetry = vi.fn()
    render(<ContentTaskPanel tasks={[runningTask, failedTask]} onCancel={onCancel} onRetry={onRetry} />)

    expect(screen.getByText('下载文件 1/2')).toBeTruthy()
    // 有项目标题时显示标题而不是项目 ID；无标题的任务回退显示项目 ID。
    expect(screen.getByText('Iris Shaders')).toBeTruthy()
    expect(screen.getByText('SODIUM')).toBeTruthy()
    expect(screen.getByText('SHA-512 校验失败')).toBeTruthy()
    expect(taskStatusLabel({ ...runningTask, status: 'cancelled' })).toBe('已取消')

    const cancelButtons = screen.getAllByRole('button', { name: /取消/ })
    expect(cancelButtons).toHaveLength(1)
    fireEvent.click(cancelButtons[0])
    expect(onCancel).toHaveBeenCalledWith(runningTask)

    const retryButtons = screen.getAllByRole('button', { name: /重试/ })
    expect(retryButtons).toHaveLength(1)
    fireEvent.click(retryButtons[0])
    expect(onRetry).toHaveBeenCalledWith(failedTask)
  })

  it('没有任务时不占位；成功任务不再显示取消/重试', () => {
    const { container, rerender } = render(<ContentTaskPanel tasks={[]} onCancel={vi.fn()} onRetry={vi.fn()} />)
    expect(container.textContent).toBe('')
    rerender(<ContentTaskPanel tasks={[{ ...runningTask, status: 'success', phase: 'completed' }]} onCancel={vi.fn()} onRetry={vi.fn()} />)
    expect(screen.queryByRole('button', { name: /取消/ })).toBeNull()
    expect(screen.queryByRole('button', { name: /重试/ })).toBeNull()
    expect(screen.getByText('已完成')).toBeTruthy()
  })
})
