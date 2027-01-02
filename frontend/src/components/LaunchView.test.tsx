import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { Account, Instance } from '../types/launcher'
import type { LaunchState } from '../types/launch'
import { LaunchView } from './LaunchView'

function makeInstance(overrides: Partial<Instance> = {}): Instance {
  return {
    id: 'inst-a',
    name: '测试实例',
    mcVersion: '1.21.4',
    loader: 'vanilla',
    loaderVersion: '',
    partition: '默认分组',
    icon: '🟩',
    playTimeMinutes: 0,
    lastPlayed: '暂无记录',
    javaVersion: 'Java 21',
    memoryMode: 'global',
    memoryMb: 0,
    jvmMode: 'global',
    jvmArgs: '',
    javaMode: 'global',
    modsCount: 0,
    description: '',
    isFavorite: false,
    status: 'ready',
    folderPath: 'instances/inst-a/.minecraft',
    isolatedDirectory: true,
    installationState: 'installed',
    installationProgress: 1,
    verificationStatus: 'unknown',
    verificationInProgress: true,
    ...overrides,
  }
}

const account: Account = {
  id: 'account-a',
  username: '玩家',
  uuid: '00000000-0000-0000-0000-000000000000',
  type: 'offline',
  skinUrl: '',
  active: true,
  createdDate: '',
}

interface RenderOptions {
  locallyPreparing?: boolean
  launchState?: LaunchState
  launchInstanceId?: string
  onRetryInstall?: (instance: Instance) => void
  onLaunchGame?: () => void
  onNavigateTab?: (tab: string) => void
  launchError?: string | null
  onDismissLaunchError?: () => void
  onRepairInstance?: (instance: Instance) => void
  heroImage?: string
  heroTone?: 'dark' | 'light'
}

function renderLaunch(overrides: Partial<Instance> = {}, options: RenderOptions = {}) {
  return render(
    <LaunchView
      currentInstance={makeInstance(overrides)}
      allInstances={[]}
      currentAccount={account}
      onSelectInstance={vi.fn()}
      onLaunchGame={options.onLaunchGame ?? vi.fn()}
      onRetryInstall={options.onRetryInstall}
      onStopGame={vi.fn()}
      onForceStopGame={vi.fn()}
      launchState={options.launchState ?? ''}
      launchInstanceId={options.launchInstanceId ?? ''}
      launchError={options.launchError ?? null}
      onDismissLaunchError={options.onDismissLaunchError}
      onRepairInstance={options.onRepairInstance}
      onNavigateTab={options.onNavigateTab ?? vi.fn()}
      onOpenFolder={vi.fn()}
      locallyPreparing={options.locallyPreparing ?? false}
      heroImage={options.heroImage}
      heroTone={options.heroTone}
    />,
  )
}

describe('LaunchView 主视觉壁纸', () => {
  it('亮色壁纸使用传入图片并切换为深色文字', () => {
    renderLaunch({}, { heroImage: 'data:image/jpeg;base64,AAAA', heroTone: 'light' })
    const image = screen.getByRole('img', { name: '测试实例' })
    expect(image.getAttribute('src')).toBe('data:image/jpeg;base64,AAAA')
    expect(screen.getByRole('heading', { level: 1, name: '测试实例' }).className).toContain('text-slate-900')
  })

  it('实例自带 bannerUrl 时优先使用实例横幅', () => {
    renderLaunch({ bannerUrl: 'https://example.com/banner.jpg' }, { heroImage: 'data:image/jpeg;base64,AAAA', heroTone: 'light' })
    const image = screen.getByRole('img', { name: '测试实例' })
    expect(image.getAttribute('src')).toBe('https://example.com/banner.jpg')
    expect(screen.getByRole('heading', { level: 1, name: '测试实例' }).className).toContain('text-white')
  })
})

describe('LaunchView 启动按钮状态', () => {
  it('后台核验进行中仍允许点击已安装实例启动', () => {
    const onLaunchGame = vi.fn()
    renderLaunch({}, { onLaunchGame })
    const button = screen.getByRole('button', { name: '启动游戏' }) as HTMLButtonElement
    expect(button.disabled).toBe(false)
    fireEvent.click(button)
    expect(onLaunchGame).toHaveBeenCalledOnce()
    expect(screen.queryByText(/后台校验核心完整性/)).toBeNull()
  })

  it('本地 Java 预检期间立即显示检查条件并防止重复点击', () => {
    renderLaunch({}, { locallyPreparing: true })
    const button = screen.getByRole('button', { name: '正在检查启动条件…' })
    expect((button as HTMLButtonElement).disabled).toBe(true)
  })

  it.each([
    ['resolving_runtime', '正在检查并补全实例文件…'],
    ['building_arguments', '正在准备 Java 与启动参数…'],
    ['starting_process', '正在启动游戏进程…'],
    ['preparing', '正在准备启动…'],
  ] as const)('当前实例处于 %s 时显示真实阶段「%s」', (launchState, label) => {
    renderLaunch({}, { launchState, launchInstanceId: 'inst-a' })
    const button = screen.getByRole('button', { name: label }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
  })

  it('已安装且启动已结束时仍显示「启动游戏」，不出现「再次启动」', () => {
    renderLaunch({}, { launchState: 'exited', launchInstanceId: 'inst-a' })
    expect((screen.getByRole('button', { name: '启动游戏' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByText('再次启动')).toBeNull()
  })

  it('其他实例的历史终态不影响当前实例按钮', () => {
    renderLaunch({}, { launchState: 'failed', launchInstanceId: 'inst-other' })
    expect((screen.getByRole('button', { name: '启动游戏' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByText('再次启动')).toBeNull()
  })

  it('安装失败时显示重试安装并可触发重试，而不是启动或再次启动', () => {
    const onRetryInstall = vi.fn()
    const onLaunchGame = vi.fn()
    renderLaunch(
      { installationState: 'failed', installationError: 'LOADER_PROFILE_001: 无法获取安装配置' },
      { launchState: 'exited', launchInstanceId: 'inst-other', onRetryInstall, onLaunchGame },
    )
    const button = screen.getByRole('button', { name: '安装失败 · 重试安装' }) as HTMLButtonElement
    expect(button.disabled).toBe(false)
    expect(screen.getByRole('alert').textContent).toContain('LOADER_PROFILE_001')
    expect(screen.queryByText('再次启动')).toBeNull()
    fireEvent.click(button)
    expect(onRetryInstall).toHaveBeenCalledOnce()
    expect(onRetryInstall.mock.calls[0][0].id).toBe('inst-a')
    expect(onLaunchGame).not.toHaveBeenCalled()
  })

  it('安装中显示实际进度百分比并禁用按钮', () => {
    renderLaunch(
      { installationState: 'installing', installationProgress: 0.42 },
      { launchState: 'exited', launchInstanceId: 'inst-a' },
    )
    const button = screen.getByRole('button', { name: '正在安装 42%' }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(screen.queryByText('再次启动')).toBeNull()
  })

  it('未安装时显示去安装并可触发安装', () => {
    const onRetryInstall = vi.fn()
    renderLaunch({ installationState: 'not_installed', installationProgress: 0 }, { onRetryInstall })
    const button = screen.getByRole('button', { name: '尚未安装 · 去安装' }) as HTMLButtonElement
    expect(button.disabled).toBe(false)
    fireEvent.click(button)
    expect(onRetryInstall).toHaveBeenCalledOnce()
  })

  it('核心异常时点击去修复优先打开实例修复入口（带 onRepairInstance）', () => {
    const onNavigateTab = vi.fn()
    const onRepairInstance = vi.fn()
    renderLaunch({ installationState: 'damaged' }, { onNavigateTab, onRepairInstance })
    const button = screen.getByRole('button', { name: '核心异常 · 去修复' }) as HTMLButtonElement
    expect(button.disabled).toBe(false)
    fireEvent.click(button)
    expect(onRepairInstance).toHaveBeenCalledOnce()
    expect(onNavigateTab).not.toHaveBeenCalledWith('instances')
  })

  it('核心异常时未提供 onRepairInstance 则回退跳到实例页', () => {
    const onNavigateTab = vi.fn()
    renderLaunch({ installationState: 'damaged' }, { onNavigateTab })
    fireEvent.click(screen.getByRole('button', { name: '核心异常 · 去修复' }))
    expect(onNavigateTab).toHaveBeenCalledWith('instances')
  })

  it('其他实例正在运行时禁用启动并给出原因', () => {
    renderLaunch({}, { launchState: 'running', launchInstanceId: 'inst-other' })
    const button = screen.getByRole('button', { name: '其他实例运行中' }) as HTMLButtonElement
    expect(button.disabled).toBe(true)
    expect(screen.queryByRole('button', { name: '游戏控制台' })).toBeNull()
    expect(screen.getByText('另一个实例正在运行或启动中，请先退出后再启动此实例。')).toBeTruthy()
  })

  it('当前实例运行中显示控制台/停止入口和加载提示', () => {
    renderLaunch({}, { launchState: 'running', launchInstanceId: 'inst-a' })
    expect(screen.getByRole('button', { name: '游戏控制台' })).toBeTruthy()
    expect(screen.getByRole('button', { name: '请求停止' })).toBeTruthy()
    expect(screen.getByText('游戏进程已启动；若游戏窗口尚未出现，请稍候。')).toBeTruthy()
  })

  it('启动错误以常驻 alert 呈现，可查看日志、打开校验修复或关闭', () => {
    const onNavigateTab = vi.fn()
    const onDismissLaunchError = vi.fn()
    const onRepairInstance = vi.fn()
    renderLaunch({}, {
      launchError: '实例文件无法自动修复：缺少 fmlcore。',
      onNavigateTab,
      onDismissLaunchError,
      onRepairInstance,
    })
    const alert = screen.getByRole('alert')
    expect(alert.textContent).toContain('缺少 fmlcore')
    fireEvent.click(screen.getByRole('button', { name: '查看日志' }))
    expect(onNavigateTab).toHaveBeenCalledWith('console')
    fireEvent.click(screen.getByRole('button', { name: '校验并修复' }))
    expect(onRepairInstance).toHaveBeenCalledOnce()
    fireEvent.click(screen.getByRole('button', { name: '关闭' }))
    expect(onDismissLaunchError).toHaveBeenCalledOnce()
  })
})
