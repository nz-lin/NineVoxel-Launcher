import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { Account, Instance } from '../types/launcher'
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

function renderLaunch(overrides: Partial<Instance> = {}, locallyPreparing = false) {
  return render(
    <LaunchView
      currentInstance={makeInstance(overrides)}
      allInstances={[]}
      currentAccount={account}
      onSelectInstance={vi.fn()}
      onLaunchGame={vi.fn()}
      onStopGame={vi.fn()}
      onForceStopGame={vi.fn()}
      launchPhase="idle"
      launchError={null}
      onNavigateTab={vi.fn()}
      onOpenFolder={vi.fn()}
      locallyPreparing={locallyPreparing}
    />,
  )
}

describe('LaunchView 启动状态', () => {
  it('后台核验进行中仍允许点击已安装实例启动', () => {
    renderLaunch()
    expect((screen.getByRole('button', { name: '启动游戏' }) as HTMLButtonElement).disabled).toBe(false)
    expect(screen.queryByText(/后台校验核心完整性/)).toBeNull()
  })

  it('本地 Java 预检期间立即显示 preparing 并防止重复点击', () => {
    renderLaunch({}, true)
    const button = screen.getByRole('button', { name: '正在准备启动...' })
    expect((button as HTMLButtonElement).disabled).toBe(true)
  })
})
