/** 任务中心分别呈现实例安装与后端文件下载记录，不把后者当作整体进度。 */
import React, { useEffect, useRef, useState } from 'react';
import { X, Download, Play, Pause, CircleX } from 'lucide-react';
import type { DownloadTask, Instance } from '../types/launcher';
import type { RuntimeInstallProgress } from '../types/runtime';
import { InstanceInstallationTasks } from './InstanceInstallationTasks';

/** 把字节速率格式化成人类可读文本。 */
function formatBytes(bytes: number): string {
  const units = ['B', 'KB', 'MB', 'GB'];
  let value = bytes;
  let index = 0;
  while (value >= 1024 && index < units.length - 1) {
    value /= 1024;
    index += 1;
  }
  return `${value.toFixed(index === 0 ? 0 : 1)} ${units[index]}`;
}

/** 下载队列状态按后端状态机原样说明。 */
export function downloadStageLabel(state?: string): string {
  const labels: Record<string, string> = {
    queued: '排队中', resolving: '解析任务', downloading: '下载中', paused: '已暂停',
    verifying: '校验文件', committing: '写入目标目录', completed: '已完成',
    failed: '失败', cancelled: '已取消',
  };
  return state && Object.hasOwn(labels, state) ? labels[state] : '下载阶段未知';
}

/** 把后端实际来源标识映射为界面文案；未知来源不伪造。 */
export function downloadSourceLabel(sourceProvider?: string, sourceFallback?: boolean): string | null {
  switch (sourceProvider) {
    case 'bmclapi':
      return '来源：BMCLAPI';
    case 'official':
      return sourceFallback ? '来源：官方源（BMCLAPI 回退）' : '来源：官方源';
    case 'mixed':
      return sourceFallback ? '来源：BMCLAPI / 官方源（含回退）' : '来源：BMCLAPI / 官方源';
    default:
      return null;
  }
}

const cancellableDownloadStates = new Set(['queued', 'resolving', 'downloading', 'paused', 'verifying']);
const terminalDownloadStates = new Set(['completed', 'failed', 'cancelled']);

interface DownloadsDrawerProps {
  isOpen: boolean;
  onClose: () => void;
  tasks: DownloadTask[];
  instances: readonly Instance[];
  runtimeInstallProgress: RuntimeInstallProgress | null;
  onClearCompleted: () => void;
  onPauseTask: (id: string) => void;
  onResumeTask: (id: string) => void;
  onCancelTask: (id: string) => void;
  onCancelInstall: (instance: Instance) => void;
  /** 取消进行中的 Java 运行时安装；与普通下载任务的 onCancelTask 分开。 */
  onCancelRuntimeInstall?: (taskId: string) => void;
  operationError?: string | null;
}

export const DownloadsDrawer: React.FC<DownloadsDrawerProps> = ({
  isOpen,
  onClose,
  tasks,
  instances,
  runtimeInstallProgress,
  onClearCompleted,
  onPauseTask,
  onResumeTask,
  onCancelTask,
  onCancelInstall,
  onCancelRuntimeInstall,
  operationError
}) => {
  // 取消请求防重复：阶段或任务变化后解除；组件卸载时清掉解锁定时器。
  const cancellingRuntimeTaskIdRef = useRef<string | null>(null);
  const runtimeCancelResetTimerRef = useRef<number | null>(null);
  const [cancellingRuntimeTaskId, setCancellingRuntimeTaskId] = useState<string | null>(null);

  useEffect(() => {
    cancellingRuntimeTaskIdRef.current = null;
    setCancellingRuntimeTaskId(null);
    if (runtimeCancelResetTimerRef.current !== null) {
      window.clearTimeout(runtimeCancelResetTimerRef.current);
      runtimeCancelResetTimerRef.current = null;
    }
  }, [runtimeInstallProgress?.taskId, runtimeInstallProgress?.phase]);

  useEffect(() => () => {
    if (runtimeCancelResetTimerRef.current !== null) {
      window.clearTimeout(runtimeCancelResetTimerRef.current);
      runtimeCancelResetTimerRef.current = null;
    }
  }, []);

  /** 转发 Java 安装取消请求；空 taskId 与重复点击均忽略。 */
  const handleCancelRuntimeInstall = (taskId: string) => {
    if (!onCancelRuntimeInstall || taskId.trim() === '') return;
    if (cancellingRuntimeTaskIdRef.current === taskId) return;
    cancellingRuntimeTaskIdRef.current = taskId;
    setCancellingRuntimeTaskId(taskId);
    if (runtimeCancelResetTimerRef.current !== null) {
      window.clearTimeout(runtimeCancelResetTimerRef.current);
    }
    runtimeCancelResetTimerRef.current = window.setTimeout(() => {
      runtimeCancelResetTimerRef.current = null;
      cancellingRuntimeTaskIdRef.current = null;
      setCancellingRuntimeTaskId(null);
    }, 2000);
    onCancelRuntimeInstall(taskId);
  };

  // 只累加后端明确给出的活动速率；不对原始阶段再筛选，避免聚合阶段与
  // 传输阶段交错时漏掉仍在传输的任务。
  const totalSpeed = tasks.reduce(
    (sum, task) => sum + Math.max(0, task.speedBytesPerSecond ?? 0),
    0,
  );

  // 下载抽屉支持 Esc 关闭。
  useEffect(() => {
    if (!isOpen) return undefined;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') {
        event.preventDefault();
        onClose();
      }
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, onClose]);

  if (!isOpen) return null;

  return (
    <div
      className="fixed inset-0 z-50 flex justify-end bg-black/40 dark:bg-black/60 backdrop-blur-xs animate-in fade-in duration-150"
      onClick={onClose}
    >
      <div
        className="w-full max-w-md bg-white dark:bg-neutral-900 border-l border-slate-200 dark:border-neutral-800 shadow-2xl flex flex-col h-full animate-in slide-in-from-right duration-200"
        onClick={(event) => event.stopPropagation()}
      >
        <div className="p-4 border-b border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
          <div className="flex items-center gap-2">
            <Download className="w-4 h-4 text-emerald-600 dark:text-emerald-400" />
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">任务中心</h2>
          </div>

          <div className="flex items-center gap-2">
            <button
              onClick={onClearCompleted}
              className="text-[11px] text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white transition-colors cursor-pointer"
            >
              清理已结束的任务
            </button>
            <button
              onClick={onClose} aria-label="关闭任务中心"
              className="p-1 rounded text-slate-400 dark:text-neutral-400 hover:text-slate-800 dark:hover:text-white cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        <div className="p-4 flex-1 overflow-y-auto space-y-3">
          {operationError && <div role="alert" className="rounded-lg border border-rose-200 dark:border-rose-900 bg-rose-50 dark:bg-rose-950/40 px-3 py-2 text-xs text-rose-700 dark:text-rose-300">任务操作失败：{operationError}</div>}
          <InstanceInstallationTasks instances={instances} onCancel={onCancelInstall} />
          {runtimeInstallProgress && runtimeInstallProgress.phase !== 'idle' && (
            <section aria-label="Java 运行时安装" className="space-y-2">
              <h3 className="text-[11px] font-semibold text-slate-600 dark:text-neutral-400">Java 运行时</h3>
              <article className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-neutral-800 dark:bg-neutral-950/60 space-y-2">
                <h4 className="text-xs font-semibold text-slate-900 dark:text-neutral-100">Java 运行时安装</h4>
                <p className="text-xs text-slate-700 dark:text-neutral-300">
                  {runtimeInstallProgress.phase === 'downloading' ? '下载 Java 运行时'
                    : runtimeInstallProgress.phase === 'committing' ? '校验并解压 Java 运行时'
                      : runtimeInstallProgress.phase === 'completed' ? 'Java 运行时安装完成'
                        : runtimeInstallProgress.phase === 'cancelled' ? '已取消下载 Java 运行时'
                          : 'Java 运行时安装失败'}
                </p>
                {runtimeInstallProgress.phase === 'downloading' && (
                  <progress aria-label="Java 归档下载进度" className="block w-full h-1.5 accent-emerald-500" max={100} value={Math.max(0, Math.min(100, Math.floor(runtimeInstallProgress.progress * 100)))} />
                )}
                {runtimeInstallProgress.phase === 'committing' && (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400">正在完成，无法取消</p>
                )}
                {runtimeInstallProgress.phase === 'downloading' && onCancelRuntimeInstall && (
                  <div className="flex items-center justify-end">
                    <button
                      type="button"
                      disabled={cancellingRuntimeTaskId === runtimeInstallProgress.taskId || runtimeInstallProgress.taskId.trim() === ''}
                      onClick={() => handleCancelRuntimeInstall(runtimeInstallProgress.taskId)}
                      className="px-2.5 py-1 rounded-md bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 text-rose-700 dark:text-rose-300 font-semibold text-[11px] transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                    >
                      {cancellingRuntimeTaskId === runtimeInstallProgress.taskId ? '正在取消…' : '取消下载'}
                    </button>
                  </div>
                )}
                {runtimeInstallProgress.phase === 'failed' && runtimeInstallProgress.errorCode && (
                  <p className="text-[11px] break-words text-rose-700 dark:text-rose-300">错误码：{runtimeInstallProgress.errorCode}</p>
                )}
              </article>
            </section>
          )}
          <section aria-label="文件下载" className="space-y-2">
            <h3 className="text-[11px] font-semibold text-slate-600 dark:text-neutral-400">文件下载</h3>
            {tasks.map((task) => (
              <article key={task.id} aria-label={`${task.name} · 文件下载`} className="p-3.5 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2.5 shadow-xs">
                <div className="flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <h4 className="text-xs font-semibold text-slate-900 dark:text-neutral-200 truncate">{task.name}</h4>
                    <p className="text-[11px] text-slate-600 dark:text-neutral-400 mt-0.5">{downloadStageLabel(task.rawState)}</p>
                    {downloadSourceLabel(task.sourceProvider, task.sourceFallback) && (
                      <p className="text-[10px] text-slate-500 dark:text-neutral-500 mt-0.5">{downloadSourceLabel(task.sourceProvider, task.sourceFallback)}</p>
                    )}
                  </div>
                  <div className="flex items-center gap-1.5 shrink-0">
                    {task.rawState === 'downloading' && <button aria-label={`暂停 ${task.name}`} title="暂停下载" onClick={() => onPauseTask(task.id)} className="p-1 rounded bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 cursor-pointer"><Pause className="w-3 h-3" /></button>}
                    {task.rawState === 'paused' && <button aria-label={`继续 ${task.name}`} title="继续下载" onClick={() => onResumeTask(task.id)} className="p-1 rounded bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 cursor-pointer"><Play className="w-3 h-3 fill-current" /></button>}
                    {cancellableDownloadStates.has(task.rawState ?? '') && <button aria-label={`取消 ${task.name}`} title="取消下载" onClick={() => onCancelTask(task.id)} className="p-1 rounded bg-slate-200 dark:bg-neutral-800 hover:bg-rose-100 dark:hover:bg-rose-950 text-rose-600 cursor-pointer"><CircleX className="w-3 h-3" /></button>}
                  </div>
                </div>
                {task.downloadProgress != null && (
                  <progress aria-label="下载文件进度" className="block w-full h-1.5 accent-emerald-500" max={100} value={task.downloadProgress} />
                )}
                <div className="flex items-center justify-between gap-2 text-[11px] font-mono text-slate-600 dark:text-neutral-400">
                  <div className="flex flex-wrap gap-x-2">
                    {task.totalBytes > 0 && <span>下载文件 {formatBytes(task.downloadedBytes)} / {formatBytes(task.totalBytes)}</span>}
                    {task.totalBytes <= 0 && task.downloadedBytes > 0 && <span>已下载 {formatBytes(task.downloadedBytes)}（总大小未知）</span>}
                    {!!task.artifactCount && <span>{task.completedCount ?? 0} / {task.artifactCount} 个文件</span>}
                  </div>
                  {task.rawState === 'downloading' && <span>{task.speed || '—'}</span>}
                </div>
                {task.errorMessage && <p className="text-[11px] break-words text-rose-700 dark:text-rose-300">{task.errorMessage}</p>}
              </article>
            ))}
            {tasks.length === 0 && <p className="text-xs py-3 text-slate-600 dark:text-neutral-400">暂无文件下载记录</p>}
          </section>
        </div>

        <div className="p-3 border-t border-slate-200 dark:border-neutral-800 bg-slate-50 dark:bg-neutral-950/70 text-[11px] text-slate-600 dark:text-neutral-400 flex items-center justify-between">
          <span>
            下载未结束 {tasks.filter((task) => !terminalDownloadStates.has(task.rawState ?? '')).length} 项 · 共 {tasks.length} 项
          </span>
          <span className="font-mono text-emerald-600 dark:text-emerald-400 font-bold">
            下载总速率: {totalSpeed > 0 ? `${formatBytes(totalSpeed)}/s` : '—'}
          </span>
        </div>
      </div>
    </div>
  );
};
