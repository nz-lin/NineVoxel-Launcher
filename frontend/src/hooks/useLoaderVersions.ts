import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { listLoaderVersions } from '../services/loader'
import { loaderCapabilityForVersion } from '../services/loaderCapabilities'
import { MOD_LOADER_OPTIONS, type LoaderVersionList, type ModLoaderType } from '../types/loader'

/**
 * 加载器官方版本查询 Hook。
 *
 * `useLoaderVersions` 读取当前选中加载器的版本目录；`useLoaderAvailability` 直接读取
 * 构建期能力快照，供新建与实例详情界面同步过滤不可用选项，不再并发探测四个加载器。
 */

/** 单个加载器在某个 Minecraft 版本下的可用性状态；`unknown` 只用于快照未收录的新版本。 */
export type LoaderAvailabilityStatus = 'idle' | 'available' | 'unsupported' | 'unknown'

/** 单个加载器的可用性判定结果。 */
export interface LoaderAvailability {
  /** `unsupported` 表示构建期快照确认该版本没有此加载器，不是网络失败。 */
  status: LoaderAvailabilityStatus
  /** 保留旧调用方的只读字段；可用性完全来自本地快照，不再产生探测错误。 */
  error: string | null
}

/** 四个模组加载器各自的可用性判定结果。 */
export type LoaderAvailabilityMap = Record<ModLoaderType, LoaderAvailability>

/** 按 Minecraft 版本加载官方加载器目录，并处理切换与卸载后的过期请求。 */
export function useLoaderVersions(loader: ModLoaderType | '', minecraftVersion: string) {
  const [data, setData] = useState<LoaderVersionList | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const sequence = useRef(0)
  const mounted = useRef(false)
  const currentKey = useRef('')

  const reload = useCallback(async () => {
    if (!loader || !minecraftVersion) {
      setData(null)
      setError(null)
      setLoading(false)
      return
    }
    const key = `${loader}:${minecraftVersion}`
    if (currentKey.current !== key) {
      currentKey.current = key
      setData(null)
      setError(null)
    }
    const request = ++sequence.current
    setLoading(true)
    setError(null)
    try {
      const result = await listLoaderVersions(loader, minecraftVersion)
      if (!mounted.current || request !== sequence.current) return
      setData(result)
    } catch (cause) {
      if (!mounted.current || request !== sequence.current) return
      setData(null)
      setError(errorMessage(cause))
    } finally {
      if (mounted.current && request === sequence.current) setLoading(false)
    }
  }, [loader, minecraftVersion])

  useEffect(() => {
    mounted.current = true
    void reload()
    return () => {
      mounted.current = false
      sequence.current++
    }
  }, [reload])

  return { data, loading, error, reload }
}

/**
 * 读取构建期固定的加载器可用性，不再发起四个在线探测请求。
 *
 * 已知版本立即得到 available/unsupported；快照未收录的新版本标记为 unknown，
 * 调用方必须保留且启用这些加载器按钮，等用户选择后再查询具体加载器版本。
 */
export function useLoaderAvailability(minecraftVersion: string) {
  return useMemo(() => {
    const capability = loaderCapabilityForVersion(minecraftVersion)
    const statuses = {} as LoaderAvailabilityMap
    for (const option of MOD_LOADER_OPTIONS) {
      const status: LoaderAvailabilityStatus = !minecraftVersion
        ? 'idle'
        : !capability.known
          ? 'unknown'
          : capability.supported.includes(option.value)
            ? 'available'
            : 'unsupported'
      statuses[option.value] = { status, error: null }
    }
    return {
      statuses,
      known: capability.known,
      loading: false,
      reload: () => {},
    }
  }, [minecraftVersion])
}
