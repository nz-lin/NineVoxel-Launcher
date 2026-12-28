/**
 * 实例列表数据钩子。
 *
 * 后端 `ListInstances()` 已是快速路径：只读索引与核验缓存，必要时在后台
 * 核验核心。本钩子负责初始 loading、可读错误与空列表状态，并仅在安装中或
 * 后台核验进行时轮询。列表请求不在前端设置硬超时：批量写盘或磁盘繁忙时
 * 后端仍可能完成并返回，误把整个列表判成失败只会制造无意义的错误状态。
 */
import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { Instance } from '../types/launcher'
import { instanceService } from '../services/instance'

/** 安装/后台核验进行时的轮询间隔。 */
export const INSTANCE_POLL_INTERVAL_MS = 800
/** 纯后台核验没有用户等待的安装进度，只做低频刷新，避免放大服务器与本机扫描压力。 */
export const VERIFICATION_POLL_INTERVAL_MS = 5000

/**
 * 管理实例列表、选中项、加载与错误状态。
 *
 * 请求失败时保留错误与重试入口；空列表交由调用方展示「创建第一个实例」。
 */
export function useInstances() {
  const [instances, setInstances] = useState<Instance[]>([])
  const [selectedId, setSelectedId] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const mounted = useRef(false)
  const hasInstances = useRef(false)
  const reloadInFlight = useRef<Promise<void> | null>(null)
  const reloadRequested = useRef(false)
  hasInstances.current = instances.length > 0

  const reload = useCallback(async () => {
    if (reloadInFlight.current) {
      reloadRequested.current = true
      return reloadInFlight.current
    }
    // 列表为空（首次加载或上次失败后的重试）时显示 loading；已有数据时刷新不闪回 loading。
    if (!hasInstances.current) setLoading(true)
    const pending = (async () => {
      do {
        reloadRequested.current = false
        try {
          const list = await instanceService.list()
          if (!mounted.current) return
          setInstances(list.items)
          setSelectedId(list.selectedInstanceId)
          setError(null)
        } catch (cause) {
          if (mounted.current) setError(errorMessage(cause))
        } finally {
          if (mounted.current) setLoading(false)
        }
      } while (reloadRequested.current && mounted.current)
    })()
    reloadInFlight.current = pending
    try {
      await pending
    } finally {
      if (reloadInFlight.current === pending) reloadInFlight.current = null
    }
  }, [])

  /**
   * 把指定实例持久化为当前实例，并直接采用后端返回的列表快照。
   *
   * 不复用 reload：选择接口本身已返回权威的 items/selectedInstanceId，直接应用
   * 可以避免“选择成功但随后一个较早发出的列表请求把选中项写回旧值”的竞态。
   */
  const select = useCallback(async (id: string) => {
    const list = await instanceService.select(id)
    if (!mounted.current) return list
    setInstances(list.items)
    setSelectedId(list.selectedInstanceId)
    setError(null)
    return list
  }, [])

  useEffect(() => {
    mounted.current = true
    void reload()
    return () => { mounted.current = false }
  }, [reload])

  const installing = instances.some(item => item.installationState === 'installing')
  const verifying = !installing && instances.some(item => item.verificationInProgress === true)
  useEffect(() => {
    if (!installing && !verifying) return
    const timer = window.setInterval(() => {
      if (!reloadInFlight.current) void reload()
    }, installing ? INSTANCE_POLL_INTERVAL_MS : VERIFICATION_POLL_INTERVAL_MS)
    return () => window.clearInterval(timer)
  }, [installing, verifying, reload])

  return { instances, selectedId, loading, error, reload, select }
}
