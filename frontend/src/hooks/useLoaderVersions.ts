import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useRef, useState } from 'react'
import { listLoaderVersions } from '../services/loader'
import { MOD_LOADER_OPTIONS, type LoaderVersionList, type ModLoaderType } from '../types/loader'

/**
 * 加载器官方版本查询 Hook。
 *
 * `useLoaderVersions` 读取当前选中加载器的版本目录；`useLoaderAvailability` 在切换
 * Minecraft 版本时并发探测四个加载器的可用性，供新建与实例详情界面过滤不可用选项。
 */

/** 单个加载器在某个 Minecraft 版本下的可用性状态；`idle` 只在未选择游戏版本时出现。 */
export type LoaderAvailabilityStatus = 'idle' | 'loading' | 'available' | 'unsupported' | 'error'

/** 单个加载器的可用性判定结果。 */
export interface LoaderAvailability {
  /** `unsupported` 只表示官方成功返回了空版本列表，网络或服务异常归入 `error`。 */
  status: LoaderAvailabilityStatus
  /** 查询失败时的用户可读说明；其余状态为 null。 */
  error: string | null
}

/** 四个模组加载器各自的可用性判定结果。 */
export type LoaderAvailabilityMap = Record<ModLoaderType, LoaderAvailability>

interface LoaderAvailabilityState {
  /** 结果所属的 Minecraft 版本；与当前请求版本不一致时，所有加载器都视为仍在加载。 */
  version: string
  entries: Partial<Record<ModLoaderType, LoaderAvailability>>
}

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
 * 并发查询四个模组加载器在指定 Minecraft 版本下是否有官方构建。
 *
 * 每个加载器独立落定：成功且 `versions` 非空为 `available`，成功但为空为
 * `unsupported`，请求异常为 `error`。`minecraftVersion` 为空时返回 `idle`；切换版本或
 * 手动重新加载后，旧请求的结果会被丢弃，避免过期回写。调用方只能把 `unsupported`
 * 当作确认不可用，`loading`/`idle`/`error` 都不应隐藏选项。
 */
export function useLoaderAvailability(minecraftVersion: string) {
  const [state, setState] = useState<LoaderAvailabilityState>({ version: '', entries: {} })
  const [reloadToken, setReloadToken] = useState(0)
  const sequence = useRef(0)
  const mounted = useRef(false)

  const reload = useCallback(() => {
    setReloadToken((value) => value + 1)
  }, [])

  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
      sequence.current++
    }
  }, [])

  useEffect(() => {
    const request = ++sequence.current
    if (!minecraftVersion) {
      setState({ version: '', entries: {} })
      return
    }
    setState({ version: minecraftVersion, entries: {} })
    for (const option of MOD_LOADER_OPTIONS) {
      void listLoaderVersions(option.value, minecraftVersion)
        .then((result) => {
          if (!mounted.current || request !== sequence.current) return
          const entry: LoaderAvailability = result.versions.length > 0
            ? { status: 'available', error: null }
            : { status: 'unsupported', error: null }
          setState((current) => current.version === minecraftVersion
            ? { ...current, entries: { ...current.entries, [option.value]: entry } }
            : current)
        })
        .catch((cause: unknown) => {
          if (!mounted.current || request !== sequence.current) return
          const entry: LoaderAvailability = { status: 'error', error: errorMessage(cause) }
          setState((current) => current.version === minecraftVersion
            ? { ...current, entries: { ...current.entries, [option.value]: entry } }
            : current)
        })
    }
  }, [minecraftVersion, reloadToken])

  const active = minecraftVersion !== ''
  const entries = active && state.version === minecraftVersion ? state.entries : {}
  const statuses = {} as LoaderAvailabilityMap
  for (const option of MOD_LOADER_OPTIONS) {
    statuses[option.value] = entries[option.value] ?? {
      status: active ? 'loading' : 'idle',
      error: null,
    }
  }
  const loading = active && MOD_LOADER_OPTIONS.some((option) => statuses[option.value].status === 'loading')
  return { statuses, loading, reload }
}
