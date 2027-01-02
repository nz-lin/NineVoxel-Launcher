import { describe, expect, it } from 'vitest'
import { normalizeSnapshot } from './settings'

/** 构造一份完整的新版快照，用于逐项覆盖非法/缺失字段的归一化行为。 */
function fullSnapshot(overrides: Record<string, unknown> = {}) {
  return {
    theme: 'dark',
    settingsNavMode: 'tabs',
    language: 'zh-Hans',
    windowWidth: 1280,
    windowHeight: 800,
    windowMaximized: false,
    updateChannel: 'stable',
    downloadSourceMode: 'auto',
    launchJavaPath: '',
    launchMaxMemoryMb: 8192,
    launchMinMemoryMb: 2048,
    launchAutoDownloadJava: false,
    launchJvmPreset: 'standard',
    launchFullscreen: false,
    launchResolutionWidth: 854,
    launchResolutionHeight: 480,
    launchCloseOnLaunch: false,
    updatedAtMs: 100,
    enabled: true,
    storageKind: 'sqlite',
    pathKind: 'appRoot',
    initErrorCode: '',
    ...overrides,
  }
}

describe('normalizeSnapshot 启动设置字段', () => {
  it('解析三态下载源，并忽略已移除的 Java 镜像字段', () => {
    const snapshot = normalizeSnapshot(fullSnapshot({ downloadSourceMode: 'bmclapi', javaMirrorEnabled: true }) as never)
    expect(snapshot.downloadSourceMode).toBe('bmclapi')
    expect('javaMirrorEnabled' in snapshot).toBe(false)
  })
  it('下载源字段缺失或非法时按契约错误处理，不伪装默认值', () => {
    expect(() => normalizeSnapshot(fullSnapshot({ downloadSourceMode: undefined }) as never)).toThrow()
    expect(() => normalizeSnapshot(fullSnapshot({ downloadSourceMode: 'mirror' }) as never)).toThrow()
  })
  it('解析新持久化字段并保留合法值', () => {
    const snapshot = normalizeSnapshot(fullSnapshot({
      launchMinMemoryMb: 3072,
      launchAutoDownloadJava: true,
      launchJvmPreset: 'aikar',
      launchFullscreen: true,
      launchResolutionWidth: 1600,
      launchResolutionHeight: 900,
      launchCloseOnLaunch: true,
    }) as never)
    expect(snapshot.launchMinMemoryMb).toBe(3072)
    expect(snapshot.launchAutoDownloadJava).toBe(true)
    expect(snapshot.launchJvmPreset).toBe('aikar')
    expect(snapshot.launchFullscreen).toBe(true)
    expect(snapshot.launchResolutionWidth).toBe(1600)
    expect(snapshot.launchResolutionHeight).toBe(900)
    expect(snapshot.launchCloseOnLaunch).toBe(true)

    expect(normalizeSnapshot(fullSnapshot({ launchLwjgl2Arm64Mode: 'off' }) as never).launchLwjgl2Arm64Mode).toBe('off')
    expect(normalizeSnapshot(fullSnapshot({ launchLwjgl2Arm64Mode: 'on' }) as never).launchLwjgl2Arm64Mode).toBe('on')
    expect(normalizeSnapshot(fullSnapshot({ launchLwjgl2Arm64Mode: 'bad' }) as never).launchLwjgl2Arm64Mode).toBe('auto')
    expect(normalizeSnapshot(fullSnapshot({ settingsNavMode: 'sidebar' }) as never).settingsNavMode).toBe('sidebar')
    expect(normalizeSnapshot(fullSnapshot({ settingsNavMode: 'bad' }) as never).settingsNavMode).toBe('tabs')
    expect(normalizeSnapshot(fullSnapshot({ settingsNavMode: undefined }) as never).settingsNavMode).toBe('tabs')
  })

  it('旧后端缺少字段或值越界时落回保守默认值', () => {
    const raw = fullSnapshot({
      launchMinMemoryMb: 1,
      launchAutoDownloadJava: 'yes',
      launchJvmPreset: undefined,
      launchFullscreen: undefined,
      launchResolutionWidth: 99999,
      launchResolutionHeight: 0,
      launchCloseOnLaunch: 'true',
    })
    for (const key of ['launchMinMemoryMb', 'launchAutoDownloadJava', 'launchJvmPreset', 'launchFullscreen', 'launchResolutionWidth', 'launchResolutionHeight', 'launchCloseOnLaunch']) {
      delete raw[key as keyof typeof raw]
    }
    const snapshot = normalizeSnapshot({ ...raw, launchMinMemoryMb: 1, launchResolutionWidth: 99999, launchResolutionHeight: 0 } as never)
    expect(snapshot.launchMinMemoryMb).toBe(2048)
    expect(snapshot.launchAutoDownloadJava).toBe(false)
    expect(snapshot.launchJvmPreset).toBe('standard')
    expect(snapshot.launchFullscreen).toBe(false)
    expect(snapshot.launchResolutionWidth).toBe(854)
    expect(snapshot.launchResolutionHeight).toBe(480)
    expect(snapshot.launchCloseOnLaunch).toBe(false)

    expect(normalizeSnapshot(fullSnapshot({ launchInGameOverlay: true }) as never).launchInGameOverlay).toBe(true)
    expect(normalizeSnapshot(fullSnapshot({ launchInGameOverlay: 'true', launchInGameOverlayAcknowledged: 1 }) as never)).toMatchObject({
      launchInGameOverlay: false,
      launchInGameOverlayAcknowledged: false,
    })
    expect(normalizeSnapshot(fullSnapshot({ launchInGameOverlayAcknowledged: true }) as never).launchInGameOverlayAcknowledged).toBe(true)
  })
})
