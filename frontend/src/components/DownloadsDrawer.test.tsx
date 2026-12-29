import { fireEvent, render, screen, within } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { DownloadTask, Instance } from '../types/launcher'
import type { RuntimeInstallProgress } from '../types/runtime'
import { downloadSourceLabel, downloadStageLabel, DownloadsDrawer } from './DownloadsDrawer'

function task(id: string, rawState: string, overrides: Partial<DownloadTask> = {}): DownloadTask {
  return {
    id, name: id, category: 'core', progress: 0, downloadedBytes: 512, totalBytes: 1024,
    speed: '2 KB/s', speedBytesPerSecond: 2048, status: 'downloading', rawState,
    downloadProgress: 50, completedCount: 1, artifactCount: 3,
    ...overrides,
  }
}

const baseProps = {
  isOpen: true,
  onClose: vi.fn(),
  onClearCompleted: vi.fn(),
  instances: [],
  runtimeInstallProgress: null,
  onPauseTask: vi.fn(),
  onResumeTask: vi.fn(),
  onCancelTask: vi.fn(),
  onCancelInstall: vi.fn(),
  onCancelRuntimeInstall: vi.fn(),
  operationError: null,
}

const installing: Instance = {
  id: 'inst-forge', name: 'Forge 测试实例', loader: 'forge', loaderVersion: '47.3.12', mcVersion: '1.20.1',
  partition: '默认分组', icon: '', playTimeMinutes: 0, lastPlayed: '', javaVersion: 'Java 17',
  memoryMode: 'global', memoryMb: 0, jvmMode: 'global', jvmArgs: '', javaMode: 'global',
  modsCount: 0, description: '', isFavorite: false, status: 'ready', folderPath: '', isolatedDirectory: true,
  installationState: 'installing', installationProgress: 0.88,
  installationStage: { phase: 'running_processors', startedAtMs: 100, current: 2, total: 4 },
}

describe('DownloadsDrawer', () => {
  it('显示实际下载来源与回退，未知来源不伪造', () => {
    expect(downloadSourceLabel('bmclapi')).toBe('来源：BMCLAPI')
    expect(downloadSourceLabel('official', true)).toBe('来源：官方源（BMCLAPI 回退）')
    expect(downloadSourceLabel('mixed')).toBe('来源：BMCLAPI / 官方源')
    expect(downloadSourceLabel(undefined)).toBeNull()
    render(<DownloadsDrawer {...baseProps} tasks={[
      task('mirror', 'downloading', { sourceProvider: 'bmclapi' }),
      task('rollback', 'completed', { sourceProvider: 'official', sourceFallback: true }),
      task('mixed', 'completed', { sourceProvider: 'mixed' }),
      task('unknown', 'completed'),
    ]} />)
    expect(screen.getByText('来源：BMCLAPI')).toBeTruthy()
    expect(screen.getByText('来源：官方源（BMCLAPI 回退）')).toBeTruthy()
    expect(screen.getByText('来源：BMCLAPI / 官方源')).toBeTruthy()
    expect(screen.getAllByText(/来源：/)).toHaveLength(3)
  })

  it('为九种后端阶段显示中文标签', () => {
    expect(['queued', 'resolving', 'downloading', 'verifying', 'committing', 'completed', 'failed', 'cancelled']
      .map(downloadStageLabel)).toEqual(['排队中', '解析任务', '下载中', '校验文件', '写入目标目录', '已完成', '失败', '已取消'])
    expect(downloadStageLabel('paused')).toBe('已暂停')
  })

  it('显示真实下载字节、速度、文件数、错误，并调用对应任务操作', () => {
    const pause = vi.fn()
    const resume = vi.fn()
    const cancel = vi.fn()
    render(<DownloadsDrawer {...baseProps} onPauseTask={pause} onResumeTask={resume} onCancelTask={cancel} tasks={[
      task('download', 'downloading'),
      task('paused-task', 'paused'),
      task('failure', 'failed', { status: 'failed', errorMessage: '哈希校验失败' }),
      task('cancelled-task', 'cancelled', { status: 'failed' }),
      task('committing', 'committing'),
    ]} />)

    expect(screen.getAllByText('下载文件 512 B / 1.0 KB')).toHaveLength(5)
    expect(screen.getAllByText('1 / 3 个文件')).toHaveLength(5)
    expect(screen.getByText('2 KB/s')).toBeTruthy()
    expect(screen.getByText('哈希校验失败')).toBeTruthy()
    expect(screen.getByText('已取消')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: '暂停 download' }))
    fireEvent.click(screen.getByRole('button', { name: '继续 paused-task' }))
    fireEvent.click(screen.getByRole('button', { name: '取消 download' }))
    expect(pause).toHaveBeenCalledWith('download')
    expect(resume).toHaveBeenCalledWith('paused-task')
    expect(cancel).toHaveBeenCalledWith('download')
    expect(screen.queryByRole('button', { name: '取消 committing' })).toBeNull()
    expect(screen.queryByRole('button', { name: '取消 cancelled-task' })).toBeNull()
  })

  it('总大小未知时不按文件数量伪造百分比', () => {
    render(<DownloadsDrawer {...baseProps} tasks={[
      task('unknown-size', 'resolving', { totalBytes: 0, downloadProgress: null, progress: 33 }),
    ]} />)
    expect(screen.queryByRole('progressbar', { name: '下载文件进度' })).toBeNull()
    expect(screen.getByText('1 / 3 个文件')).toBeTruthy()
    expect(screen.getByText('已下载 512 B（总大小未知）')).toBeTruthy()
  })

  it('显示真实后端操作错误', () => {
    render(<DownloadsDrawer {...baseProps} operationError="任务当前状态不允许取消" tasks={[]} />)
    expect(screen.getByRole('alert').textContent).toContain('任务当前状态不允许取消')
  })

  it('总速率累加所有任务汇报的活动速率，不依赖原始阶段文案', () => {
    render(<DownloadsDrawer {...baseProps} tasks={[
      task('downloading-task', 'downloading', { speedBytesPerSecond: 2048 }),
      task('mixed-stage-task', 'verifying', { speedBytesPerSecond: 3072 }),
    ]} />)
    expect(screen.getByText('下载总速率: 5.0 KB/s')).toBeTruthy()
  })

  it('已下载的计划不会覆盖 Forge 处理阶段，实例取消不调用单个下载的取消', () => {
    const cancelInstall = vi.fn()
    const cancelDownload = vi.fn()
    render(<DownloadsDrawer {...baseProps} instances={[installing]} onCancelInstall={cancelInstall} onCancelTask={cancelDownload} tasks={[
      task('游戏文件', 'completed', { status: 'completed', operationId: installing.id, downloadProgress: 100 }),
      task('加载器依赖', 'completed', { status: 'completed', operationId: installing.id, downloadProgress: 100 }),
    ]} />)

    const installation = within(screen.getByRole('region', { name: '实例安装' }))
    const downloads = within(screen.getByRole('region', { name: '文件下载' }))
    expect(installation.getByText('处理加载器产物 2/4')).toBeTruthy()
    expect(installation.getByText('整体安装进度（估算） 88%')).toBeTruthy()
    expect(installation.queryByText('安装完成')).toBeNull()
    expect(downloads.getAllByText('已完成')).toHaveLength(2)
    fireEvent.click(installation.getByRole('button', { name: '取消安装 Forge 测试实例' }))
    expect(cancelInstall).toHaveBeenCalledWith(installing)
    expect(cancelDownload).not.toHaveBeenCalled()
  })

  it('未知阶段不显示估算比例；真实取消状态和错误可见', () => {
    const { rerender } = render(<DownloadsDrawer {...baseProps} instances={[{ ...installing, installationStage: undefined }]} tasks={[]} />)
    expect(screen.getByText('安装中')).toBeTruthy()
    expect(screen.queryByRole('progressbar')).toBeNull()
    rerender(<DownloadsDrawer {...baseProps} instances={[{
      ...installing, installationState: 'failed', installationError: '安装已取消，可重试安装。',
      installationStage: { phase: 'cancelled', startedAtMs: 100 },
    }]} tasks={[]} />)
    expect(screen.getByText('安装已取消')).toBeTruthy()
    expect(screen.getByText('安装已取消，可重试安装。')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /取消安装/ })).toBeNull()
  })

  it('Java 运行时提交阶段独立显示，正在完成时不可取消', () => {
    const runtime: RuntimeInstallProgress = { taskId: 'runtime-install-21', phase: 'committing', progress: 0.9, errorCode: '' }
    render(<DownloadsDrawer {...baseProps} runtimeInstallProgress={runtime} tasks={[]} />)
    const java = within(screen.getByRole('region', { name: 'Java 运行时安装' }))
    expect(java.getByText('校验并解压 Java 运行时')).toBeTruthy()
    expect(java.getByText('正在完成，无法取消')).toBeTruthy()
    expect(java.queryByRole('progressbar')).toBeNull()
    expect(java.queryByRole('button')).toBeNull()
  })

  it('Java 运行时下载中可取消，只调用运行时取消回调并传对应 taskId，不与普通下载任务混用', () => {
    const onCancelRuntimeInstall = vi.fn()
    const onCancelTask = vi.fn()
    const runtime: RuntimeInstallProgress = {
      taskId: 'runtime-install-21', phase: 'downloading', progress: 0.42, errorCode: '',
    }
    render(
      <DownloadsDrawer
        {...baseProps}
        runtimeInstallProgress={runtime}
        onCancelRuntimeInstall={onCancelRuntimeInstall}
        onCancelTask={onCancelTask}
        tasks={[task('普通文件', 'downloading')]}
      />,
    )
    const java = within(screen.getByRole('region', { name: 'Java 运行时安装' }))
    expect(java.getByRole('progressbar', { name: 'Java 归档下载进度' })).toBeTruthy()
    const cancelButton = java.getByRole('button', { name: '取消下载' })
    fireEvent.click(cancelButton)
    fireEvent.click(cancelButton)
    expect(onCancelRuntimeInstall).toHaveBeenCalledExactlyOnceWith('runtime-install-21')
    expect(onCancelTask).not.toHaveBeenCalled()

    const downloads = within(screen.getByRole('region', { name: '文件下载' }))
    fireEvent.click(downloads.getByRole('button', { name: '取消 普通文件' }))
    expect(onCancelTask).toHaveBeenCalledExactlyOnceWith('普通文件')
    expect(onCancelRuntimeInstall).toHaveBeenCalledTimes(1)
  })

  it('Java 运行时取消后显示已取消文案，不与安装失败混淆且不再提供取消按钮', () => {
    const runtime: RuntimeInstallProgress = {
      taskId: 'runtime-install-21', phase: 'cancelled', progress: 0.4, errorCode: '',
    }
    render(<DownloadsDrawer {...baseProps} runtimeInstallProgress={runtime} tasks={[]} />)
    const java = within(screen.getByRole('region', { name: 'Java 运行时安装' }))
    expect(java.getByText('已取消下载 Java 运行时')).toBeTruthy()
    expect(java.queryByText('Java 运行时安装失败')).toBeNull()
    expect(java.queryByRole('progressbar')).toBeNull()
    expect(java.queryByRole('button')).toBeNull()
  })

  it('未提供运行时取消回调时，Java 下载中不显示取消按钮', () => {
    const runtime: RuntimeInstallProgress = {
      taskId: 'runtime-install-21', phase: 'downloading', progress: 0.4, errorCode: '',
    }
    render(
      <DownloadsDrawer
        {...baseProps}
        runtimeInstallProgress={runtime}
        onCancelRuntimeInstall={undefined}
        tasks={[]}
      />,
    )
    const java = within(screen.getByRole('region', { name: 'Java 运行时安装' }))
    expect(java.getByText('下载 Java 运行时')).toBeTruthy()
    expect(java.queryByRole('button')).toBeNull()
  })

  it('按钮统一为清理已结束的任务，可收起安装完成记录而不卸载实例', () => {
    const completed: Instance = {
      ...installing, installationState: 'installed', installationProgress: 1,
      installationStage: { phase: 'completed', startedAtMs: 100 },
    }
    const { rerender } = render(<DownloadsDrawer {...baseProps} instances={[completed]} tasks={[]} />)
    expect(screen.getByRole('button', { name: '清理已结束的任务' })).toBeTruthy()
    expect(within(screen.getByRole('region', { name: '实例安装' })).getByText('安装完成')).toBeTruthy()
    rerender(<DownloadsDrawer {...baseProps} instances={[{ ...completed, installationStage: undefined }]} tasks={[]} />)
    expect(screen.queryByRole('region', { name: '实例安装' })).toBeNull()
    expect(completed.installationState).toBe('installed')
  })

  it('清理终态显示后不再展示已失败记录，但仍保留实例自身失败状态', () => {
    const failed = {
      ...installing, installationState: 'failed' as const, installationError: '网络中断，可重试',
      installationStage: { phase: 'failed', startedAtMs: 100 },
    }
    const { rerender } = render(<DownloadsDrawer {...baseProps} instances={[failed]} tasks={[]} />)
    expect(within(screen.getByRole('region', { name: '实例安装' })).getByText('安装失败')).toBeTruthy()
    const cleared = { ...failed, installationStage: undefined }
    rerender(<DownloadsDrawer {...baseProps} instances={[cleared]} tasks={[]} />)
    expect(screen.queryByRole('region', { name: '实例安装' })).toBeNull()
    expect(cleared.installationState).toBe('failed')
    expect(cleared.installationError).toBe('网络中断，可重试')
  })
})
