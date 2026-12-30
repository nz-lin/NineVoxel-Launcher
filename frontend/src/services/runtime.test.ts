import { describe, expect, it, vi } from 'vitest'
import {
  createRuntimeService,
  normalizeRuntimeInstallProgress,
  normalizeRuntimeList,
  toRuntimeInstallPhase,
  type RuntimeBindingsApi,
} from './runtime'

/** 构造一套默认成功的运行时绑定，按需覆盖单个方法。 */
function createBindings(overrides: Partial<RuntimeBindingsApi> = {}): RuntimeBindingsApi {
  const noop = async (): Promise<unknown> => undefined
  return {
    DetectRuntimes: noop,
    ListRuntimes: noop,
    ResolveRuntimeRequirement: noop,
    InstallRuntime: noop,
    SelectRuntime: noop,
    ListRuntimeVersions: noop,
    InstallRuntimeSource: noop,
    UninstallRuntime: noop,
    RegisterLocalRuntime: noop,
    UnregisterLocalRuntime: noop,
    OpenRuntimeFolder: noop,
    OpenDataFolder: noop,
    CancelRuntimeInstall: noop,
    ...overrides,
  }
}

describe('Runtime 安装进度归一化与取消', () => {
  it('把 cancelled 状态映射为 cancelled 阶段，而不是默认 failed', () => {
    expect(toRuntimeInstallPhase('downloading')).toBe('downloading')
    expect(toRuntimeInstallPhase('committing')).toBe('committing')
    expect(toRuntimeInstallPhase('completed')).toBe('completed')
    expect(toRuntimeInstallPhase('failed')).toBe('failed')
    expect(toRuntimeInstallPhase('cancelled')).toBe('cancelled')
    expect(toRuntimeInstallPhase('unexpected-state')).toBe('failed')
  })

  it('normalizeRuntimeInstallProgress 保留 cancelled 终态并裁剪 progress 到 0..1', () => {
    expect(
      normalizeRuntimeInstallProgress({
        taskId: 'runtime-install-16',
        state: 'cancelled',
        progress: 1.6,
      }),
    ).toEqual({
      taskId: 'runtime-install-16',
      phase: 'cancelled',
      progress: 1,
      errorCode: '',
    })
    expect(
      normalizeRuntimeInstallProgress({
        taskId: 'runtime-install-21',
        state: 'cancelled',
        progress: -0.2,
        errorCode: 'RUNTIME_INSTALL_CANCELLED_001',
      }),
    ).toEqual({
      taskId: 'runtime-install-21',
      phase: 'cancelled',
      progress: 0,
      errorCode: 'RUNTIME_INSTALL_CANCELLED_001',
    })
  })

  it('cancelInstall 通过 CancelRuntimeInstall 精确传入 taskId', async () => {
    const cancel = vi.fn(async (_request: { taskId: string }) => undefined)
    const service = createRuntimeService(createBindings({ CancelRuntimeInstall: cancel }))

    await expect(service.cancelInstall('runtime-install-16')).resolves.toBeUndefined()
    expect(cancel).toHaveBeenCalledExactlyOnceWith({ taskId: 'runtime-install-16' })
  })

  it('cancelInstall 拒绝空白 taskId 且不调用后端', async () => {
    const cancel = vi.fn(async () => undefined)
    const service = createRuntimeService(createBindings({ CancelRuntimeInstall: cancel }))

    await expect(service.cancelInstall('   ')).rejects.toMatchObject({
      code: 'RUNTIME_INSTALL_001',
    })
    expect(cancel).not.toHaveBeenCalled()
  })

  it('cancelInstall 把后端失败转成可展示的 AppError 并保留中文说明', async () => {
    const cancel = vi.fn(async () => {
      throw {
        code: 'RUNTIME_INSTALL_001',
        message: '取消下载失败，请稍后重试。',
        retryable: true,
      }
    })
    const service = createRuntimeService(createBindings({ CancelRuntimeInstall: cancel }))

    await expect(service.cancelInstall('runtime-install-21')).rejects.toMatchObject({
      code: 'RUNTIME_INSTALL_001',
      message: '取消下载失败，请稍后重试。',
      retryable: true,
    })
  })

  it('registerLocal 追加本机 Java 并归一化返回列表', async () => {
    const register = vi.fn(async () => ({
      items: [{ runtimeId: 'local-17', majorVersion: 17, source: 'local', selected: false }],
      selectedRuntimeId: '',
    }))
    const service = createRuntimeService(createBindings({ RegisterLocalRuntime: register }))

    const list = await service.registerLocal('C:\\Java\\17\\bin\\java.exe')

    expect(register).toHaveBeenCalledExactlyOnceWith({ javaPath: 'C:\\Java\\17\\bin\\java.exe' })
    expect(list.items).toHaveLength(1)
    expect(list.items[0].runtimeId).toBe('local-17')
  })

  it('unregisterLocal 只传 runtimeId，不调用卸载磁盘运行时的接口', async () => {
    const unregister = vi.fn(async () => ({ items: [], selectedRuntimeId: '' }))
    const uninstall = vi.fn(async () => undefined)
    const service = createRuntimeService(createBindings({
      UnregisterLocalRuntime: unregister,
      UninstallRuntime: uninstall,
    }))

    await expect(service.unregisterLocal('local-17')).resolves.toEqual({
      items: [],
      selectedRuntimeId: '',
      warnings: [],
    })
    expect(unregister).toHaveBeenCalledExactlyOnceWith({ runtimeId: 'local-17' })
    expect(uninstall).not.toHaveBeenCalled()
  })

  it('normalizeRuntimeList 保留与 items 同口径的 warnings，缺失时归一化为空数组', () => {
    expect(normalizeRuntimeList({
      items: [],
      selectedRuntimeId: '',
      warnings: [{ code: 'RUNTIME_NOT_FOUND_001', message: '尚无可用 Java' }],
    }).warnings).toEqual([{ code: 'RUNTIME_NOT_FOUND_001', message: '尚无可用 Java' }])
    expect(normalizeRuntimeList({ items: [], selectedRuntimeId: '' }).warnings).toEqual([])
  })

  it('listVersions 归一化后端固定版本列表并去重', async () => {
    const listVersions = vi.fn(async () => [25, 21, 17, 16, 8, 21, 0, -1, 'x'])
    const service = createRuntimeService(createBindings({ ListRuntimeVersions: listVersions }))

    await expect(service.listVersions()).resolves.toEqual([25, 21, 17, 16, 8])
    expect(listVersions).toHaveBeenCalledTimes(1)
  })

  it('installSource 只提交大版本与许可，不再携带发行版字段', async () => {
    const install = vi.fn(async () => undefined)
    const service = createRuntimeService(createBindings({ InstallRuntimeSource: install }))

    await service.installSource({ majorVersion: 21, acceptLicense: true })
    expect(install).toHaveBeenCalledExactlyOnceWith({ majorVersion: 21, acceptLicense: true })
  })
})
