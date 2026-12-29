import { useCallback, useEffect, useRef, useState } from 'react'
import type { LaunchAcceptedResult, LaunchPhase, LaunchState, LaunchStatus } from '../types/launch'
import {
  fetchLaunchStatus,
  fetchGameLog,
  startLaunchProcess,
  stopLaunchProcess,
  subscribeLaunchStateChanged,
} from '../services/launch'
import { toAppError } from '../services/errors'

const ACTIVE_STATES: ReadonlySet<LaunchState> = new Set([
  'preparing',
  'resolving_runtime',
  'building_arguments',
  'starting_process',
  'running',
  'stopping',
])

/** 是否为进行中的启动/运行状态；空状态（从未启动的零值快照）不算活动。 */
export function isLaunchActiveState(state: LaunchState | undefined): boolean {
  return state !== undefined && ACTIVE_STATES.has(state)
}

/** Map the backend state machine to the small set of launch-page phases. */
export function toLaunchPhase(state: LaunchState | undefined): LaunchPhase {
  switch (state) {
    case 'preparing':
    case 'resolving_runtime':
    case 'building_arguments':
    case 'starting_process':
      return 'preparing'
    case 'running':
      return 'running'
    case 'stopping':
      return 'stopping'
    case 'exited':
    case 'failed':
    case 'cancelled':
      return 'exited'
    default:
      return 'idle'
  }
}

export interface LaunchProcessState {
  status: LaunchStatus | null
  phase: LaunchPhase
  loading: boolean
  error: string | null
  /** error 所属实例；空串表示与实例无关（状态快照读取失败等全局错误）。 */
  errorInstanceId: string
  start: (instanceId: string, accountId?: string) => Promise<LaunchStatus>
  stop: (force?: boolean) => Promise<LaunchStatus>
  refresh: () => Promise<void>
  /** 关闭常驻启动错误；后端同一失败快照不会再次把它弹回来。 */
  dismissError: () => void
}

/** 启动失败或异常退出的提示。 */
function isLaunchFailureStatus(status: LaunchStatus): boolean {
  return status.state === 'failed' || (status.state === 'exited' && status.outcome === 'crashed')
}

/** 同一次启动、同一个终态只提示一次：用户关闭后刷新状态不会重新显示。 */
function failureNoticeKey(status: LaunchStatus): string {
  return `${status.launchId}:${status.state}:${status.stateChangedAtMs}:${status.outcome}`
}

function failureNoticeMessage(status: LaunchStatus): string {
  const message = status.errorMessage.trim()
  if (message) return message
  if (status.state === 'failed') return '启动失败，请查看日志或执行校验并修复。'
  if (status.outcome === 'crashed') {
    const code = status.hasExitCode ? `（退出码 ${status.exitCode}）` : ''
    return `游戏异常退出${code}，请查看日志或执行校验并修复。`
  }
  return ''
}

/** 从游戏日志尾部提取可操作的崩溃原因建议；无法识别时返回空串。 */
function diagnoseLaunchLog(lines: string[]): string {
  const text = lines.join('\n')
  if (text.includes('OpenAL') && (text.includes('EXCEPTION_ACCESS_VIOLATION') || text.includes('OpenAL64.dll'))) {
    return '检测到 OpenAL 音频原生库崩溃。可尝试更新音频驱动、切换音频设备或关闭游戏声音后再试。'
  }
  if (text.includes('duplicate ASM classes')) {
    return '检测到类路径中重复的 ASM 版本；请执行校验并修复，或重新安装该加载器版本。'
  }
  if (text.includes('Missing forge!') || (text.includes('Invalid paths argument') && text.includes('fmlcore'))) {
    return '检测到 Forge 运行文件不完整；请执行校验并修复，必要时重新安装对应版本的 Forge。'
  }
  if (text.includes('InaccessibleObjectException') && text.includes('BootstrapLauncher')) {
    return '检测到 Forge 引导器模块访问失败；请执行校验并修复，或更新启动器后重试。'
  }
  if (text.includes("Couldn't find") && text.includes('DetectedVersion.class')) {
    return '检测到 NeoForge 补丁客户端未进入启动类路径；请执行校验并修复或重新安装 NeoForge。'
  }
  return ''
}

/**
 * Own the real launch lifecycle. Events only trigger a snapshot refresh; the
 * snapshot remains the source of truth so dropped events cannot leave the UI
 * stuck in a stale state.
 */
export function useLaunchProcess(): LaunchProcessState {
  const [status, setStatus] = useState<LaunchStatus | null>(null)
  const [loading, setLoading] = useState(true)
  const [launchError, setLaunchError] = useState<string | null>(null)
  const [launchErrorInstanceId, setLaunchErrorInstanceId] = useState('')
  const [statusError, setStatusError] = useState<string | null>(null)
  const statusRef = useRef<LaunchStatus | null>(null)
  const mountedRef = useRef(false)
  const refreshTimerRef = useRef<number | null>(null)
  const dismissedNoticeKeyRef = useRef('')

  const applyStatus = useCallback((next: LaunchStatus) => {
    statusRef.current = next
    setStatus(next)
    if (isLaunchFailureStatus(next)) {
      const key = failureNoticeKey(next)
      if (dismissedNoticeKeyRef.current !== key) {
        const baseMessage = failureNoticeMessage(next)
        setLaunchErrorInstanceId(next.instanceId)
        setLaunchError(baseMessage)
        if (next.outcome === 'crashed' && !next.errorMessage.trim()) {
          // 异常退出的原因通常只在日志尾部：异步读取一小段日志做轻量识别，
          // 结果只补充提示文案，不改变启动状态。
          void fetchGameLog({ launchId: next.launchId, beforeMs: 0, limit: 200 })
            .then((log) => {
              if (!mountedRef.current || dismissedNoticeKeyRef.current === key) return
              const hint = diagnoseLaunchLog(log.lines.map((line) => line.text))
              if (hint) setLaunchError((previous) => (previous ? `${previous}\n${hint}` : hint))
            })
            .catch(() => {})
        }
      }
    } else if (ACTIVE_STATES.has(next.state)) {
      // 新一轮启动已经进入活动状态，旧的启动错误不再是当前状态。
      setLaunchError(null)
      setLaunchErrorInstanceId('')
    }
  }, [])

  const refresh = useCallback(async () => {
    try {
      const next = await fetchLaunchStatus('')
      if (!mountedRef.current) return
      applyStatus(next)
      setStatusError(null)
    } catch (cause) {
      if (!mountedRef.current) return
      setStatusError(toAppError(cause).message)
    } finally {
      if (mountedRef.current) setLoading(false)
    }
  }, [applyStatus])

  const scheduleRefresh = useCallback(() => {
    if (refreshTimerRef.current !== null) return
    refreshTimerRef.current = window.setTimeout(() => {
      refreshTimerRef.current = null
      void refresh()
    }, 60)
  }, [refresh])

  useEffect(() => {
    mountedRef.current = true
    void refresh()
    const unsubscribe = subscribeLaunchStateChanged(() => scheduleRefresh())
    return () => {
      mountedRef.current = false
      unsubscribe()
      if (refreshTimerRef.current !== null) {
        window.clearTimeout(refreshTimerRef.current)
        refreshTimerRef.current = null
      }
    }
  }, [refresh, scheduleRefresh])

  useEffect(() => {
    if (!status || !ACTIVE_STATES.has(status.state)) return
    const timer = window.setInterval(() => { void refresh() }, 1000)
    return () => window.clearInterval(timer)
  }, [status?.state, refresh])

  const start = useCallback(async (instanceId: string, accountId = ''): Promise<LaunchStatus> => {
    setLaunchError(null)
    setLaunchErrorInstanceId('')
    setStatusError(null)
    dismissedNoticeKeyRef.current = ''
    setLoading(true)
    let accepted: LaunchAcceptedResult
    try {
      accepted = await startLaunchProcess({
        instanceId,
        accountId,
        additionalJvmArgs: null,
        additionalGameArgs: null,
      })
    } catch (cause) {
      const appError = toAppError(cause)
      if (mountedRef.current) {
        setLaunchErrorInstanceId(instanceId)
        setLaunchError(appError.message)
      }
      throw appError
    } finally {
      if (mountedRef.current) setLoading(false)
    }

    // The process has been accepted at this point. A snapshot failure must not
    // be reported as a launch failure; fall back to the accepted state and let
    // the next event/poll recover the full snapshot.
    try {
      const next = await fetchLaunchStatus(accepted.launchId)
      if (mountedRef.current) applyStatus(next)
      return next
    } catch {
      const fallback: LaunchStatus = {
        launchId: accepted.launchId,
        instanceId: instanceId,
        state: accepted.state,
        versionId: '',
        startedAtMs: 0,
        endedAtMs: 0,
        exitCode: 0,
        hasExitCode: false,
        stopReason: '',
        stopResult: '',
        outcome: '',
        stateChangedAtMs: accepted.acceptedAtMs,
        errorCode: '',
        errorMessage: '',
      }
      if (mountedRef.current) applyStatus(fallback)
      return fallback
    }
  }, [applyStatus])

  const stop = useCallback(async (force = false): Promise<LaunchStatus> => {
    setStatusError(null)
    try {
      const next = await stopLaunchProcess({
        launchId: statusRef.current?.launchId ?? '',
        force,
      })
      if (mountedRef.current) applyStatus(next)
      return next
    } catch (cause) {
      const appError = toAppError(cause)
      if (mountedRef.current) {
        setLaunchErrorInstanceId(statusRef.current?.instanceId ?? '')
        setLaunchError(appError.message)
      }
      throw appError
    }
  }, [applyStatus])

  const dismissError = useCallback(() => {
    const current = statusRef.current
    if (current && isLaunchFailureStatus(current)) {
      dismissedNoticeKeyRef.current = failureNoticeKey(current)
    }
    setLaunchError(null)
    setLaunchErrorInstanceId('')
    setStatusError(null)
  }, [])

  return {
    status,
    phase: toLaunchPhase(status?.state),
    loading,
    error: launchError ?? statusError,
    errorInstanceId: launchError ? launchErrorInstanceId : '',
    start,
    stop,
    refresh,
    dismissError,
  }
}
