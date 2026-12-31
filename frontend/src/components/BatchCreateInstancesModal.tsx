/**
 * 批量新建实例：先选择 Minecraft 版本与加载器范围，再解析官方最新兼容版本。
 *
 * 只有用户明确点击“开始批量新建”才会创建；这里不自动提交任何任务。
 * 默认组合是全部正式版原版 + 每个模组加载器最新兼容版各一份，也支持每个
 * 所选 Minecraft 版本都为某个加载器创建最新兼容版。
 */
import React, { useEffect, useMemo, useState } from 'react'
import { AlertCircle, CheckSquare, Loader2, RefreshCw, X } from 'lucide-react'
import type { Instance, InstanceGroup } from '../types/launcher'
import type { InstanceConfig } from '../services/instance'
import type { VersionSummary, VersionType } from '../types/version'
import { listAllVersions } from '../services/version'
import { useModalEscape } from '../hooks/useModalEscape'
import { errorMessage } from '../services/errors'
import { loaderDisplayName, MOD_LOADER_OPTIONS, type ModLoaderType } from '../types/loader'
import { AppSelect } from './AppSelect'
import {
  batchTargetKey,
  countExistingBatchTargets,
  defaultBatchLoaderScopes,
  resolveBatchCreateTargets,
  type BatchLoaderScope,
  type BatchLoaderScopes,
  type BatchTargetResolution,
} from '../services/batchCreate'

interface BatchCreateInstancesModalProps {
  onClose: () => void
  onBatchCreate: (inputs: InstanceConfig[]) => Promise<unknown>
  existingInstances: readonly Instance[]
  groups: InstanceGroup[]
  defaultGroup: string
  globalMemoryMb: number
}

const TYPE_LABELS: Record<VersionType, string> = {
  release: '正式版', snapshot: '快照', old_beta: '古老 Beta', old_alpha: '古老 Alpha',
}
const ICONS = ['🟩', '💎', '⚡', '⚙️', '🔮', '🌲', '🚀', '⭐']
const field = 'w-full px-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-700 text-xs'

export const BatchCreateInstancesModal: React.FC<BatchCreateInstancesModalProps> = ({
  onClose, onBatchCreate, existingInstances, groups, defaultGroup, globalMemoryMb,
}) => {
  const [catalog, setCatalog] = useState<VersionSummary[]>([])
  const [catalogLoading, setCatalogLoading] = useState(true)
  const [catalogError, setCatalogError] = useState<string | null>(null)
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [search, setSearch] = useState('')
  const [includeVanilla, setIncludeVanilla] = useState(true)
  const [loaderScopes, setLoaderScopes] = useState<BatchLoaderScopes>(() => defaultBatchLoaderScopes())
  const [partition, setPartition] = useState(defaultGroup || groups[0]?.name || '默认分组')
  const [icon, setIcon] = useState('🟩')
  const [plan, setPlan] = useState<BatchTargetResolution | null>(null)
  const [resolving, setResolving] = useState(false)
  const [creating, setCreating] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const busy = resolving || creating

  // 批量新建弹窗支持 Esc 关闭；解析或创建进行中忽略，避免中断提交。
  useModalEscape(!busy, onClose)

  const loadCatalog = async () => {
    setCatalogLoading(true)
    setCatalogError(null)
    try {
      const items = await listAllVersions()
      setCatalog(items)
      // 初始只勾全部正式版：这是“所有版本的原版实例”最常用且不会误选预览版的起点。
      setSelected(new Set(items.filter((item) => item.type === 'release').map((item) => item.id)))
    } catch (cause) {
      setCatalogError(errorMessage(cause))
      setCatalog([])
    } finally {
      setCatalogLoading(false)
    }
  }

  useEffect(() => {
    void loadCatalog()
    // 只在打开弹窗时取一次完整清单；重试与切换选择都由用户显式操作。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // 任何范围或目标设置变化后，旧预览立即作废，不能把旧清单提交给后端。
  useEffect(() => {
    setPlan(null)
    setError(null)
  }, [selected, includeVanilla, loaderScopes, partition, icon])

  const selectedVersions = useMemo(() => catalog.filter((item) => selected.has(item.id)), [catalog, selected])
  const filteredVersions = useMemo(() => {
    const keyword = search.trim().toLowerCase()
    if (!keyword) return catalog
    return catalog.filter((item) => item.id.toLowerCase().includes(keyword))
  }, [catalog, search])
  const existingKeys = useMemo(() => new Set(existingInstances.map(batchTargetKey)), [existingInstances])
  const existingCount = plan ? countExistingBatchTargets(plan.targets, existingInstances) : 0
  const pendingCount = plan ? plan.targets.length - existingCount : 0
  const hasResolverWork = includeVanilla || MOD_LOADER_OPTIONS.some((option) => loaderScopes[option.value] !== 'none')

  const toggleVersion = (id: string) => {
    setSelected((previous) => {
      const next = new Set(previous)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const selectType = (type: VersionType | 'all') => {
    setSelected(new Set(catalog.filter((item) => type === 'all' || item.type === type).map((item) => item.id)))
  }

  const setLoaderScope = (loader: ModLoaderType, scope: BatchLoaderScope) => {
    setLoaderScopes((previous) => ({ ...previous, [loader]: scope }))
  }

  const generatePreview = async () => {
    if (busy || selectedVersions.length === 0 || !hasResolverWork) return
    setResolving(true)
    setError(null)
    setPlan(null)
    try {
      const resolved = await resolveBatchCreateTargets(selectedVersions, {
        includeVanilla, loaders: loaderScopes, partition, icon, globalMemoryMb,
      })
      setPlan(resolved)
    } catch (cause) {
      setError(errorMessage(cause))
    } finally {
      setResolving(false)
    }
  }

  const submit = async () => {
    if (busy || !plan || pendingCount <= 0) return
    setCreating(true)
    setError(null)
    try {
      await onBatchCreate(plan.targets)
    } catch (cause) {
      setError(errorMessage(cause))
      setCreating(false)
    }
  }

  const footerHint = creating
    ? '正在逐个创建实例，请保持启动器打开…'
    : plan
      ? plan.targets.length === 0
        ? '没有可创建的明确目标，请调整版本或加载器范围。'
        : pendingCount === 0
          ? '这些目标已经全部存在，无需重复新建。'
          : `将新建 ${pendingCount} 个实例；已存在的 ${existingCount} 个会自动跳过。`
      : '先生成预览确认实际会创建哪些版本；不会自动开始创建。'

  return (
    <div className="fixed inset-0 z-[55] flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm">
      <div role="dialog" aria-modal="true" aria-label="批量新建实例" className="w-full max-w-3xl max-h-[92vh] flex flex-col bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl overflow-hidden">
        <div className="flex justify-between items-center px-5 py-4 border-b border-slate-200 dark:border-neutral-700">
          <div>
            <h2 className="font-bold text-sm">批量新建实例</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1">一次选择多个 Minecraft 版本；可同时为每个所选版本或各加载器最新兼容版创建实例。</p>
          </div>
          <button type="button" disabled={busy} onClick={onClose} aria-label="关闭批量新建" className="p-2 disabled:opacity-40 cursor-pointer"><X className="w-4 h-4" /></button>
        </div>

        <div className="flex-1 overflow-y-auto p-5 space-y-5">
          <section className="space-y-2" aria-label="Minecraft 版本范围">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h3 className="text-xs font-bold">1. Minecraft 版本</h3>
                <p className="text-xs text-slate-500 dark:text-neutral-400">已选 {selectedVersions.length} 个；当前共有 {catalog.length} 个版本。</p>
              </div>
              <div className="flex flex-wrap gap-1.5 text-xs">
                <button type="button" disabled={busy || catalog.length === 0} onClick={() => selectType('release')} className="px-2.5 py-1 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-40">全选正式版</button>
                <button type="button" disabled={busy || catalog.length === 0} onClick={() => selectType('snapshot')} className="px-2.5 py-1 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-40">全选快照</button>
                <button type="button" disabled={busy || catalog.length === 0} onClick={() => selectType('all')} className="px-2.5 py-1 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-40">全选所有</button>
                <button type="button" disabled={busy || selected.size === 0} onClick={() => setSelected(new Set())} className="px-2.5 py-1 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-40">清空</button>
              </div>
            </div>
            <input aria-label="搜索批量版本" value={search} onChange={(event) => setSearch(event.target.value)} placeholder="搜索版本，例如 1.12.2、1.5.2 或 26.4" className={field} />
            {catalogLoading ? (
              <div role="status" className="h-32 flex items-center justify-center gap-2 text-xs text-slate-500 dark:text-neutral-400"><Loader2 className="w-4 h-4 animate-spin" />正在加载全部 Minecraft 版本…</div>
            ) : catalogError ? (
              <div role="alert" className="rounded-lg border border-rose-500/30 bg-rose-500/5 p-3 text-xs text-rose-600 dark:text-rose-400 flex items-center gap-2">
                <AlertCircle className="w-4 h-4 shrink-0" /><span className="flex-1">{catalogError}</span>
                <button type="button" onClick={() => void loadCatalog()} className="underline font-semibold">重试</button>
              </div>
            ) : (
              <div className="max-h-56 overflow-y-auto rounded-lg border border-slate-200 dark:border-neutral-700 divide-y divide-slate-100 dark:divide-neutral-800">
                {filteredVersions.length === 0 ? <p className="p-4 text-center text-xs text-slate-500 dark:text-neutral-400">没有匹配的 Minecraft 版本。</p> : filteredVersions.map((item) => (
                  <label key={item.id} className="flex items-center gap-2.5 px-3 py-2 text-xs hover:bg-slate-50 dark:hover:bg-neutral-800/40 cursor-pointer">
                    <input type="checkbox" aria-label={`选择 Minecraft ${item.id}`} disabled={busy} checked={selected.has(item.id)} onChange={() => toggleVersion(item.id)} className="accent-emerald-500" />
                    <span className="font-mono font-semibold min-w-[96px]">{item.id}</span>
                    <span className="text-slate-500 dark:text-neutral-400">{TYPE_LABELS[item.type] ?? item.type}</span>
                    <span className="ml-auto text-xs text-slate-500 dark:text-neutral-400">{item.releaseTime ? item.releaseTime.slice(0, 10) : '日期未知'}</span>
                  </label>
                ))}
              </div>
            )}
          </section>

          <section className="space-y-2" aria-label="批量创建内容">
            <h3 className="text-xs font-bold">2. 每个版本要创建什么</h3>
            <div className="rounded-xl border border-slate-200 dark:border-neutral-700 overflow-hidden">
              <label className="flex items-center gap-2.5 px-3 py-2.5 text-xs border-b border-slate-200 dark:border-neutral-700">
                <input type="checkbox" aria-label="创建原版实例" disabled={busy} checked={includeVanilla} onChange={(event) => setIncludeVanilla(event.target.checked)} className="accent-emerald-500" />
                <span className="font-semibold">原版 Vanilla</span>
                <span className="text-slate-500 dark:text-neutral-400 ml-auto">每个所选 Minecraft 版本创建 1 个</span>
              </label>
              {MOD_LOADER_OPTIONS.map((option) => {
                const scope = loaderScopes[option.value]
                return (
                  <div key={option.value} className="flex flex-wrap items-center gap-2.5 px-3 py-2.5 text-xs border-b last:border-b-0 border-slate-100 dark:border-neutral-800">
                    <input type="checkbox" aria-label={`创建 ${option.label} 实例`} disabled={busy} checked={scope !== 'none'} onChange={(event) => setLoaderScope(option.value, event.target.checked ? 'latest' : 'none')} className="accent-emerald-500" />
                    <span className="font-semibold min-w-[72px]">{loaderDisplayName(option.value)}</span>
                    <AppSelect
                      ariaLabel={`${option.label} 批量范围`}
                      size="sm"
                      disabled={busy || scope === 'none'}
                      value={scope === 'none' ? 'latest' : scope}
                      onChange={(value) => setLoaderScope(option.value, value as BatchLoaderScope)}
                      options={[
                        { value: 'latest', label: '仅最新兼容的游戏版本一份' },
                        { value: 'each', label: '每个所选版本各取最新兼容版' },
                      ]}
                      className="ml-auto w-60"
                    />
                  </div>
                )
              })}
            </div>
            <p className="text-xs text-slate-500 dark:text-neutral-400">“最新兼容版”取官方加载器目录中该 Minecraft 版本可用的最新构建（优先最新稳定版，无稳定版时取最新预览版）。不支持的版本会跳过；目录查询失败会提示，不会改用猜测的版本。</p>
          </section>

          <section className="grid sm:grid-cols-2 gap-3" aria-label="批量实例通用设置">
            <div className="block text-xs space-y-1.5"><span className="block">分组</span>
              <AppSelect ariaLabel="批量实例分组" disabled={busy} value={partition} onChange={setPartition} options={(groups.length > 0 ? groups : [{ name: defaultGroup || '默认分组' }]).map((group) => ({ value: group.name, label: group.name }))} placeholder={defaultGroup || '选择分组'} />
            </div>
            <div className="block text-xs space-y-1.5 sm:col-span-2"><span className="block">图标</span>
              <div className="flex flex-wrap gap-1.5" role="group" aria-label="批量实例图标">
                {ICONS.map((value) => (
                  <button
                    key={value}
                    type="button"
                    disabled={busy}
                    aria-label={`选择批量实例图标 ${value}`}
                    aria-pressed={icon === value}
                    onClick={() => setIcon(value)}
                    className={`w-9 h-9 rounded-lg border text-lg flex items-center justify-center transition-colors cursor-pointer disabled:opacity-50 ${icon === value ? 'border-emerald-500 bg-emerald-500/15 ring-1 ring-emerald-500/40' : 'border-slate-300 dark:border-neutral-700 bg-slate-50 dark:bg-neutral-950 hover:border-emerald-500/50'}`}
                  >
                    {value}
                  </button>
                ))}
              </div>
            </div>
            <p className="sm:col-span-2 text-xs text-slate-500 dark:text-neutral-400">最大内存跟随全局（{globalMemoryMb} MB）；JVM 使用默认 G1GC 预设，Java 跟随全局设置。创建后仍可单独修改每个实例。</p>
          </section>

          {error && <div role="alert" className="rounded-lg border border-rose-500/30 bg-rose-500/5 p-3 text-xs text-rose-600 dark:text-rose-400 flex gap-2"><AlertCircle className="w-4 h-4 shrink-0" />{error}</div>}

          {plan && (
            <section aria-label="批量新建预览" className="rounded-xl border border-emerald-500/30 bg-emerald-500/5 p-3 text-xs space-y-2">
              <div className="flex items-center gap-2 font-semibold text-emerald-800 dark:text-emerald-300"><CheckSquare className="w-4 h-4" />解析完成：共 {plan.targets.length} 个目标</div>
              <p className="text-slate-700 dark:text-neutral-300">已存在 {existingCount} 个将跳过，预计本次新建 <strong>{pendingCount}</strong> 个{plan.unsupportedCount > 0 ? `；另有 ${plan.unsupportedCount} 个（版本、加载器）组合不受支持` : ''}。</p>
              {plan.targets.length > 0 && (
                <div className="max-h-32 overflow-y-auto rounded-lg bg-white/70 dark:bg-neutral-950/40 px-2.5 py-2 font-mono text-xs text-slate-600 dark:text-neutral-300 space-y-0.5">
                  {plan.targets.slice(0, 12).map((target) => {
                    const exists = existingKeys.has(batchTargetKey(target))
                    return <p key={batchTargetKey(target)} className={exists ? 'line-through opacity-55' : ''}>{target.name}{exists ? '（已存在）' : ''}</p>
                  })}
                  {plan.targets.length > 12 && <p className="text-slate-400">…以及其余 {plan.targets.length - 12} 个目标</p>}
                </div>
              )}
              {plan.issues.length > 0 && (
                <div role="status" className="rounded-lg border border-amber-500/30 bg-amber-500/5 p-2.5 text-xs text-amber-700 dark:text-amber-300 space-y-1">
                  <p className="font-semibold">部分目录未能解析（不会为它们伪造版本）：</p>
                  {plan.issues.slice(0, 5).map((issue) => <p key={issue}>{issue}</p>)}
                  {plan.issues.length > 5 && <p>…另有 {plan.issues.length - 5} 条提示</p>}
                </div>
              )}
            </section>
          )}
        </div>

        <div className="px-5 py-3.5 border-t border-slate-200 dark:border-neutral-700 flex flex-wrap items-center justify-between gap-3">
          <span className="text-xs text-slate-500 dark:text-neutral-400 flex-1 min-w-[220px]">{footerHint}</span>
          <div className="flex items-center gap-2">
            <button type="button" disabled={busy} onClick={onClose} className="text-xs px-3 py-2 disabled:opacity-40 cursor-pointer">取消</button>
            {!plan ? (
              <button
                type="button"
                disabled={busy || catalogLoading || selectedVersions.length === 0 || !hasResolverWork}
                onClick={() => void generatePreview()}
                className="px-4 py-2 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex gap-2 items-center disabled:opacity-40 cursor-pointer"
              >
                {resolving ? <Loader2 className="w-4 h-4 animate-spin" /> : <RefreshCw className="w-4 h-4" />}
                {resolving ? '正在解析加载器版本…' : '生成预览'}
              </button>
            ) : (
              <>
                <button type="button" disabled={busy} onClick={() => void generatePreview()} className="px-3 py-2 rounded-lg border border-slate-200 dark:border-neutral-700 text-xs font-semibold disabled:opacity-40 cursor-pointer">{resolving ? '解析中…' : '重新解析'}</button>
                <button
                  type="button"
                  disabled={busy || pendingCount <= 0}
                  onClick={() => void submit()}
                  className="px-4 py-2 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex gap-2 items-center disabled:opacity-40 disabled:cursor-not-allowed cursor-pointer"
                >
                  {creating && <Loader2 className="w-4 h-4 animate-spin" />}
                  {creating ? '正在批量创建…' : `开始批量新建 ${pendingCount} 个实例`}
                </button>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  )
}
