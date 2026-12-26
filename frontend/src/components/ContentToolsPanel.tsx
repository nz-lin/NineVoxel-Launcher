/**
 * 实例内容工具面板：本地扫描/识别入口与内容回收站。
 *
 * 与「实例回收站」无关：这里只管理当前实例 .minecraft 下被删除的模组、光影包
 * 与资源包。所有操作都必须经过后端检查（运行中的实例会被拒绝），成功后通过
 * 回调把最新内容快照写回实例详情页并刷新当前列表。
 */
import { errorMessage } from '../services/errors'
import React, { useCallback, useEffect, useState } from 'react';
import { AlertTriangle, Check, HardDrive, Loader2, RefreshCw, RotateCcw, Search, Trash2, X } from 'lucide-react'
import type { ContentTrashItem, ContentTrashList, InstanceContent } from '../types/content'
import {
  deleteTrashContent,
  emptyContentTrash,
  identifyLocalContent,
  listContentTrash,
  reconcileInstanceContent,
  restoreContent,
} from '../services/content'
import { ConfirmDialog } from './ConfirmDialog'

interface ContentToolsPanelProps {
  instanceId: string
  /** 重新扫描/识别/恢复后把后端返回的最新内容快照交回父组件。 */
  onContentUpdated: (content: InstanceContent) => void
  /** 永久删除或清空回收站后通知父组件重新读取内容（不改变内容本身）。 */
  onRefresh?: () => void
}

/** 将后端错误转换为可读文本。 */
function errorText(cause: unknown): string {
  return errorMessage(cause)
}

/** 内容类别的中文名称。 */
function kindLabel(kind: string): string {
  if (kind === 'shader') return '光影包'
  if (kind === 'resourcepack') return '资源包'
  return '模组'
}

/** 将字节数格式化为人类可读大小。 */
function formatBytes(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 B'
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}

/** 格式化删除时间；无效时间显示占位。 */
function formatTime(ms: number): string {
  if (!ms) return '时间未知'
  try {
    return new Date(ms).toLocaleString('zh-CN', { hour12: false })
  } catch {
    return '时间未知'
  }
}

export const ContentToolsPanel: React.FC<ContentToolsPanelProps> = ({
  instanceId,
  onContentUpdated,
  onRefresh,
}) => {
  const [busy, setBusy] = useState<'scan' | 'identify' | ''>('')
  const [message, setMessage] = useState<{ kind: 'ok' | 'error'; text: string } | null>(null)
  const [trashOpen, setTrashOpen] = useState(false)
  const [trash, setTrash] = useState<ContentTrashList>({ items: [], totalBytes: 0 })
  const [trashLoading, setTrashLoading] = useState(false)
  const [trashBusy, setTrashBusy] = useState('')
  /** 需要二次确认的回收站操作。 */
  const [confirm, setConfirm] = useState<{ action: 'empty' } | { action: 'delete'; item: ContentTrashItem } | null>(null)

  const loadTrash = useCallback(async () => {
    if (!instanceId) return
    setTrashLoading(true)
    try {
      setTrash(await listContentTrash(instanceId))
    } catch (cause) {
      setMessage({ kind: 'error', text: `读取内容回收站失败：${errorText(cause)}` })
    } finally {
      setTrashLoading(false)
    }
  }, [instanceId])

  useEffect(() => {
    setTrash({ items: [], totalBytes: 0 })
    setMessage(null)
    setTrashOpen(false)
    setBusy('')
  }, [instanceId])

  useEffect(() => {
    if (!trashOpen) return
    void loadTrash()
  }, [trashOpen, loadTrash])

  /** 重新扫描：与磁盘对账并清理失联索引记录。 */
  const handleScan = async () => {
    if (busy) return
    setBusy('scan')
    setMessage(null)
    try {
      const updated = await reconcileInstanceContent(instanceId)
      onContentUpdated(updated)
      const problems = updated.indexProblems?.length ?? 0
      setMessage({
        kind: 'ok',
        text: problems > 0 ? `扫描完成，已对账 ${problems} 条索引问题。` : '扫描完成，索引与磁盘一致。',
      })
      if (trashOpen) void loadTrash()
    } catch (cause) {
      setMessage({ kind: 'error', text: `重新扫描失败：${errorText(cause)}` })
    } finally {
      setBusy('')
    }
  }

  /** 识别本地导入内容：计算 SHA-512 并查询 Modrinth 项目/版本信息。 */
  const handleIdentify = async () => {
    if (busy) return
    setBusy('identify')
    setMessage(null)
    try {
      const updated = await identifyLocalContent(instanceId)
      onContentUpdated(updated)
      const imported = [...updated.mods, ...updated.shaders, ...updated.resourcePacks]
        .filter((item) => item.origin === 'imported')
      const identified = imported.filter((item) => item.projectId)
      setMessage({
        kind: 'ok',
        text: `识别完成：本地导入 ${imported.length} 项，其中 ${identified.length} 项已关联 Modrinth 项目。`,
      })
    } catch (cause) {
      setMessage({ kind: 'error', text: `识别本地内容失败：${errorText(cause)}` })
    } finally {
      setBusy('')
    }
  }

  /** 恢复回收站条目并刷新内容列表。 */
  const handleRestore = async (item: ContentTrashItem) => {
    if (trashBusy) return
    setTrashBusy(`restore:${item.trashId}`)
    setMessage(null)
    try {
      const updated = await restoreContent(instanceId, item.trashId)
      onContentUpdated(updated)
      await loadTrash()
      setMessage({ kind: 'ok', text: `已恢复 ${kindLabel(item.kind)}「${item.originalFileName}」。` })
    } catch (cause) {
      setMessage({ kind: 'error', text: `恢复失败：${errorText(cause)}` })
    } finally {
      setTrashBusy('')
    }
  }

  /** 永久删除或清空回收站（需二次确认）。 */
  const confirmTrashAction = async () => {
    const target = confirm
    setConfirm(null)
    if (!target) return
    setMessage(null)
    try {
      if (target.action === 'empty') {
        setTrashBusy('empty')
        setTrash(await emptyContentTrash(instanceId))
        setMessage({ kind: 'ok', text: '已清空内容回收站。' })
      } else {
        setTrashBusy(`delete:${target.item.trashId}`)
        setTrash(await deleteTrashContent(instanceId, target.item.trashId))
        setMessage({ kind: 'ok', text: `已永久删除「${target.item.originalFileName}」。` })
      }
      onRefresh?.()
    } catch (cause) {
      setMessage({ kind: 'error', text: `删除回收站内容失败：${errorText(cause)}` })
    } finally {
      setTrashBusy('')
    }
  }

  const itemBusy = (item: ContentTrashItem) =>
    trashBusy === `restore:${item.trashId}` || trashBusy === `delete:${item.trashId}`

  return (
    <div className="space-y-2.5">
      <div className="flex flex-wrap items-center gap-2 text-xs">
        <button
          type="button"
          onClick={() => { void handleScan() }}
          disabled={busy !== ''}
          className="px-2.5 py-1.5 rounded-lg bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 hover:border-emerald-500/60 text-slate-700 dark:text-neutral-300 flex items-center gap-1.5 disabled:opacity-50 cursor-pointer"
        >
          {busy === 'scan' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
          <span>{busy === 'scan' ? '正在重新扫描…' : '重新扫描'}</span>
        </button>
        <button
          type="button"
          onClick={() => { void handleIdentify() }}
          disabled={busy !== ''}
          title="对未关联的本地导入文件计算 SHA-512 并查询 Modrinth"
          className="px-2.5 py-1.5 rounded-lg bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 hover:border-emerald-500/60 text-slate-700 dark:text-neutral-300 flex items-center gap-1.5 disabled:opacity-50 cursor-pointer"
        >
          {busy === 'identify' ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <Search className="w-3.5 h-3.5" />}
          <span>{busy === 'identify' ? '正在识别本地内容…' : '识别本地内容'}</span>
        </button>
        <button
          type="button"
          onClick={() => setTrashOpen((open) => !open)}
          aria-expanded={trashOpen}
          className={`px-2.5 py-1.5 rounded-lg border flex items-center gap-1.5 cursor-pointer ${
            trashOpen
              ? 'bg-emerald-500/10 border-emerald-500/40 text-emerald-700 dark:text-emerald-400'
              : 'bg-white dark:bg-neutral-900 border-slate-200 dark:border-neutral-800 text-slate-700 dark:text-neutral-300 hover:border-emerald-500/60'
          }`}
        >
          <Trash2 className="w-3.5 h-3.5" />
          <span>内容回收站{trashOpen ? ` (${trash.items.length})` : ''}</span>
        </button>
        {trashOpen && (
          <span className="text-[11px] font-mono text-slate-500 dark:text-neutral-500">
            占用 {formatBytes(trash.totalBytes)}
          </span>
        )}
      </div>

      {busy === 'identify' && (
        <div role="status" className="flex items-center gap-2 text-[11px] text-slate-500 dark:text-neutral-400">
          <Loader2 className="w-3.5 h-3.5 animate-spin" />
          <span>正在计算本地文件 SHA-512 并查询 Modrinth 项目信息，请稍候…</span>
        </div>
      )}

      {message && (
        <div
          role="status"
          className={`flex items-start justify-between gap-3 p-2.5 rounded-lg border text-[11px] ${
            message.kind === 'ok'
              ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-800 dark:text-emerald-300'
              : 'bg-rose-500/10 border-rose-500/30 text-rose-700 dark:text-rose-300'
          }`}
        >
          <span className="flex items-start gap-2">
            {message.kind === 'ok' ? <Check className="w-3.5 h-3.5 shrink-0 mt-0.5" /> : <AlertTriangle className="w-3.5 h-3.5 shrink-0 mt-0.5" />}
            <span>{message.text}</span>
          </span>
          <button type="button" onClick={() => setMessage(null)} aria-label="关闭提示" className="shrink-0 cursor-pointer opacity-70 hover:opacity-100">
            <X className="w-3.5 h-3.5" />
          </button>
        </div>
      )}

      {trashOpen && (
        <div className="p-3 rounded-xl bg-white dark:bg-neutral-900/60 border border-slate-200 dark:border-neutral-800 space-y-2.5">
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2 text-xs font-semibold text-slate-700 dark:text-neutral-200">
              <HardDrive className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" />
              <span>内容回收站（仅当前实例）</span>
            </div>
            {trash.items.length > 0 && (
              <button
                type="button"
                onClick={() => setConfirm({ action: 'empty' })}
                disabled={trashBusy !== ''}
                className="px-2 py-1 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-700 dark:text-rose-300 text-[11px] font-semibold hover:bg-rose-500/20 disabled:opacity-50 cursor-pointer"
              >
                清空回收站
              </button>
            )}
          </div>
          <p className="text-[11px] text-slate-500 dark:text-neutral-500">
            删除的模组、光影包与资源包会先移到这里；恢复后回到原类别目录并保留已知的来源与版本信息。
          </p>
          {trashLoading ? (
            <div className="flex items-center gap-2 text-[11px] text-slate-500 dark:text-neutral-400 py-2">
              <Loader2 className="w-3.5 h-3.5 animate-spin" /> 正在读取回收站…
            </div>
          ) : trash.items.length === 0 ? (
            <div className="text-[11px] text-slate-400 dark:text-neutral-600 py-2">回收站为空。</div>
          ) : (
            <div className="space-y-1.5">
              {trash.items.map((item) => {
                const pending = itemBusy(item)
                return (
                  <div key={item.trashId} className="p-2.5 rounded-lg bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 flex items-center justify-between gap-3 text-[11px]">
                    <div className="min-w-0">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="font-semibold text-slate-800 dark:text-neutral-200 break-all">{item.originalFileName}</span>
                        <span className="px-1.5 py-0.5 rounded bg-slate-200 dark:bg-neutral-800 text-slate-600 dark:text-neutral-300 font-mono text-[10px]">{kindLabel(item.kind)}</span>
                        <span className="font-mono text-slate-500 dark:text-neutral-500">{formatBytes(item.sizeBytes)}</span>
                      </div>
                      <div className="text-slate-500 dark:text-neutral-500 mt-0.5">
                        删除于 {formatTime(item.deletedAtMs)}
                        {!item.restorable && item.error ? ` · ${item.error}` : ''}
                      </div>
                    </div>
                    <div className="flex items-center gap-1.5 shrink-0">
                      <button
                        type="button"
                        onClick={() => { void handleRestore(item) }}
                        disabled={pending || trashBusy !== '' || !item.restorable}
                        title={item.error || '恢复到原内容目录'}
                        className="px-2 py-1 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-emerald-700 dark:text-emerald-300 font-semibold hover:bg-emerald-500/20 disabled:opacity-40 flex items-center gap-1 cursor-pointer disabled:cursor-not-allowed"
                      >
                        {trashBusy === `restore:${item.trashId}` ? <Loader2 className="w-3 h-3 animate-spin" /> : <RotateCcw className="w-3 h-3" />}
                        恢复
                      </button>
                      <button
                        type="button"
                        onClick={() => setConfirm({ action: 'delete', item })}
                        disabled={pending || trashBusy !== ''}
                        className="px-2 py-1 rounded-lg bg-rose-500/10 border border-rose-500/30 text-rose-700 dark:text-rose-300 font-semibold hover:bg-rose-500/20 disabled:opacity-40 flex items-center gap-1 cursor-pointer disabled:cursor-not-allowed"
                      >
                        {trashBusy === `delete:${item.trashId}` ? <Loader2 className="w-3 h-3 animate-spin" /> : <Trash2 className="w-3 h-3" />}
                        永久删除
                      </button>
                    </div>
                  </div>
                )
              })}
            </div>
          )}
        </div>
      )}

      {confirm && (
        <ConfirmDialog
          title={confirm.action === 'empty' ? '清空内容回收站' : '永久删除回收站内容'}
          message={
            confirm.action === 'empty'
              ? `确定永久删除内容回收站中的 ${trash.items.length} 项文件吗？此操作无法撤销，不会影响实例存档与已安装内容。`
              : `确定永久删除「${confirm.item.originalFileName}」吗？此操作无法撤销。`
          }
          confirmLabel={confirm.action === 'empty' ? '清空' : '永久删除'}
          danger
          onCancel={() => setConfirm(null)}
          onConfirm={() => { void confirmTrashAction() }}
        />
      )}
    </div>
  )
}

