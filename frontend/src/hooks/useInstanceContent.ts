import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useRef, useState } from 'react'
import { getInstanceContent } from '../services/content'
import type { InstanceContent } from '../types/content'

/**
 * 读取并缓存一个实例的三类本地内容。
 *
 * 组件在启停/删除/安装成功后用 replace 写入后端返回的最新快照，或在外部
 * 文件变动后 reload；按实例 id 递增请求序号，切换实例时丢弃过期响应。
 */
export function useInstanceContent(instanceId: string) {
  const [data, setData] = useState<InstanceContent | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const sequence = useRef(0)
  const mounted = useRef(false)
  const currentId = useRef('')

  const reload = useCallback(async () => {
    if (!instanceId) {
      setData(null)
      setError(null)
      setLoading(false)
      return
    }
    if (currentId.current !== instanceId) {
      currentId.current = instanceId
      setData(null)
      setError(null)
    }
    const request = ++sequence.current
    setLoading(true)
    setError(null)
    try {
      const result = await getInstanceContent(instanceId)
      if (!mounted.current || request !== sequence.current) return
      setData(result)
    } catch (cause) {
      if (!mounted.current || request !== sequence.current) return
      setError(errorMessage(cause))
    } finally {
      if (mounted.current && request === sequence.current) setLoading(false)
    }
  }, [instanceId])

  useEffect(() => {
    mounted.current = true
    void reload()
    return () => {
      mounted.current = false
      sequence.current++
    }
  }, [reload])

  const replace = useCallback((next: InstanceContent) => {
    setData(next)
    setError(null)
  }, [])

  return { data, loading, error, reload, replace }
}

