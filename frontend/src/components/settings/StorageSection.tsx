import React from 'react';
import { HardDrive, FolderOpen, RefreshCw, Trash2 } from 'lucide-react';
import { ConfirmDialog } from '../ConfirmDialog';
import type { CoreMaintenanceState } from './useCoreMaintenance';

interface StorageSectionProps {
  onOpenFolder: (path: string) => void;
  maintenance: CoreMaintenanceState;
}

/** 「存储与维护」子菜单：游戏数据目录、重建当前实例核心与清理未使用核心。 */
export const StorageSection: React.FC<StorageSectionProps> = ({
  onOpenFolder,
  maintenance: m,
}) => (
  <>
    <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2.5">
          <HardDrive className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">游戏数据文件夹</h2>
            <p className="text-[11px] text-slate-500 dark:text-neutral-400">实例、存档、模组和设置保存在这里</p>
          </div>
        </div>
        <button type="button" onClick={() => onOpenFolder('Ninevoxel/data')} className="shrink-0 px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 text-xs flex items-center gap-1.5 transition-colors cursor-pointer">
          <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
          <span>打开目录</span>
        </button>
      </div>
      <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
        <p>每个实例都有自己的游戏文件、存档和设置。文件夹位置暂不支持更改。</p>
        <p>删除实例后，未被其他实例使用的文件可在下方清理。</p>
      </div>
    </div>

    <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
      <div className="flex items-center justify-between gap-4">
        <div className="flex items-center gap-2.5">
          <RefreshCw className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">重建当前实例核心</h2>
            <p className="text-[11px] text-slate-500 dark:text-neutral-400">
              作用对象：{m.selectedInstanceName ? `「${m.selectedInstanceName}」` : '当前选中实例'} · 按安装清单重新生成干净的游戏文件，不影响其他实例
            </p>
          </div>
        </div>
        <button type="button" onClick={() => { void m.requestRebuildCore() }} disabled={m.rebuildBusy || m.previewingRebuild} className="shrink-0 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-60 disabled:cursor-not-allowed text-white text-xs font-semibold transition-colors cursor-pointer">
          {m.rebuildBusy ? '重建中…' : m.previewingRebuild ? '检查空间中…' : '重建核心'}
        </button>
      </div>
      <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
        <p>重建前会检查游戏文件，发现损坏会先尝试修复；无法修复时需要重新安装。</p>
        <p>重建期间新旧文件会短暂同时占用空间，请预留约一份游戏核心的磁盘空间。</p>
        <p>游戏运行时无法重建，请先退出游戏。</p>
      </div>
      {m.rebuildBusy && (
        <div className="space-y-1.5">
          <div className="flex items-center justify-between text-[11px]">
            <span className="text-slate-600 dark:text-neutral-300">{m.rebuildProgress?.phase ?? '正在重建…'}</span>
            <span className="font-mono text-slate-500 dark:text-neutral-400">{Math.round((m.rebuildProgress?.ratio ?? 0) * 100)}%</span>
          </div>
          <div className="h-1.5 w-full rounded-full bg-slate-200 dark:bg-neutral-800 overflow-hidden">
            <div className="h-full rounded-full bg-emerald-500 transition-all duration-300" style={{ width: `${Math.round((m.rebuildProgress?.ratio ?? 0) * 100)}%` }} />
          </div>
        </div>
      )}
      {m.rebuildMessage && <p className="text-[11px] text-slate-600 dark:text-neutral-300">{m.rebuildMessage}</p>}
    </div>

    <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
      <div className="flex items-center justify-between gap-4">
        <div className="flex items-center gap-2.5">
          <Trash2 className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">清理未使用核心</h2>
            <p className="text-[11px] text-slate-500 dark:text-neutral-400">删除没有任何实例使用的游戏版本和加载器文件</p>
          </div>
        </div>
        <button type="button" onClick={m.openCleanupConfirm} disabled={m.cleanupBusy} className="shrink-0 px-3 py-1.5 rounded-lg bg-slate-700 hover:bg-slate-600 disabled:opacity-60 disabled:cursor-not-allowed text-white text-xs font-semibold transition-colors cursor-pointer">
          {m.cleanupBusy ? '清理中…' : '清理核心'}
        </button>
      </div>
      <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
        <p>只删除由启动器安装、且没有任何实例（含回收站）使用的版本；手动放入的文件不会自动删除。</p>
        <p>正在运行或仍被使用的版本会自动跳过；依赖库与资源不在清理范围内。</p>
      </div>
      {m.cleanupMessage && <p className="text-[11px] text-slate-600 dark:text-neutral-300">{m.cleanupMessage}</p>}
    </div>

    {m.confirmRebuildOpen && (
      <ConfirmDialog
        title="重建游戏核心"
        message={`将按${m.selectedInstanceName ? `实例「${m.selectedInstanceName}」` : '当前选中实例'}的安装清单重建该实例自己的游戏核心，其他实例与共享下载缓存不受影响。过程中请勿退出启动器；该实例正在运行时会拒绝重建。${
          m.rebuildSpace
            ? m.rebuildSpace.unknown
              ? ' 无法读取当前磁盘可用空间，将在开始重建前再次检查。'
              : ` 预计需要 ${(m.rebuildSpace.needBytes / 1048576).toFixed(1)} MB，当前可用 ${(m.rebuildSpace.availableBytes / 1048576).toFixed(1)} MB，${m.rebuildSpace.sufficient ? '空间充足' : `缺少 ${(m.rebuildSpace.shortfallBytes / 1048576).toFixed(1)} MB`}；独立游戏核心文件会在下载缓存之外额外占用约 ${(m.rebuildSpace.extraCacheBytes / 1048576).toFixed(1)} MB 副本。`
            : ''
        }`}
        confirmLabel="开始重建"
        onConfirm={m.confirmRebuildCore}
        onCancel={m.cancelRebuild}
      />
    )}

    {m.confirmCleanupOpen && (
      <ConfirmDialog
        title="清理未使用核心"
        message="将删除没有任何实例引用的版本目录，释放磁盘空间。此操作不可撤销，但不会影响仍被引用的实例；正在运行的版本会自动跳过。"
        confirmLabel="开始清理"
        onConfirm={m.confirmCleanupUnusedCore}
        onCancel={m.cancelCleanup}
      />
    )}
  </>
);
