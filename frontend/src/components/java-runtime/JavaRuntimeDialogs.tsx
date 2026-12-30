import React from 'react';
import { createPortal } from 'react-dom';
import { X, FolderOpen, Download, RefreshCw, AlertCircle, CircleX } from 'lucide-react';
import type { RuntimeInstallProgress } from '../../types/runtime';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../../hooks/useModalEscape';

/** 安装进度视图：内嵌面板、弹窗主面板与下载子弹窗共用，避免两处文案/进度条不一致。 */
export const RuntimeInstallProgressView: React.FC<{
  progress: RuntimeInstallProgress;
  onCancel?: (taskId: string) => void;
  cancelling?: boolean;
  /** 下载子面板与主区域同时显示时用于区分两处取消按钮的无障碍名称。 */
  cancelAriaLabel?: string;
}> = ({ progress, onCancel, cancelling = false, cancelAriaLabel }) => {
  if (progress.phase === 'failed') {
    return (
      <div className="text-[11px] text-red-600 dark:text-red-400 flex items-center gap-1.5">
        <AlertCircle className="w-3.5 h-3.5 shrink-0" />
        <span>安装失败{progress.errorCode ? `（${progress.errorCode}）` : ''}</span>
      </div>
    );
  }
  if (progress.phase === 'cancelled') {
    return (
      <div className="text-[11px] text-amber-700 dark:text-amber-300 flex items-center gap-1.5">
        <CircleX className="w-3.5 h-3.5 shrink-0" />
        <span>已取消下载 Java 运行时</span>
      </div>
    );
  }
  return (
    <>
      <div className="flex items-center justify-between text-[11px] mb-1.5">
        <span className="text-slate-700 dark:text-neutral-300 font-semibold">
          {progress.phase === 'completed'
            ? '安装完成'
            : progress.phase === 'committing'
              ? '校验并解压…'
              : '正在下载 Java 运行时…'}
        </span>
        <span className="font-mono text-emerald-600 dark:text-emerald-400 font-bold">
          {Math.round(progress.progress * 100)}%
        </span>
      </div>
      <div className="h-1.5 rounded-full bg-slate-200 dark:bg-neutral-800 overflow-hidden">
        <div
          className="h-full rounded-full bg-emerald-500 transition-all duration-300"
          style={{ width: `${Math.min(100, Math.max(2, Math.round(progress.progress * 100)))}%` }}
        />
      </div>
      {progress.phase === 'committing' ? (
        <div className="mt-1.5 text-[11px] text-slate-500 dark:text-neutral-400">正在完成，无法取消</div>
      ) : progress.phase === 'downloading' && onCancel ? (
        <div className="mt-1.5 flex items-center justify-end">
          <button
            type="button"
            disabled={cancelling || progress.taskId.trim() === ''}
            onClick={() => onCancel(progress.taskId)}
            aria-label={cancelAriaLabel}
            className="px-2.5 py-1 rounded-md bg-rose-500/10 hover:bg-rose-500/20 border border-rose-500/30 text-rose-700 dark:text-rose-300 font-semibold text-[11px] transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
          >
            {cancelling ? '正在取消…' : '取消下载'}
          </button>
        </div>
      ) : null}
    </>
  );
};

interface BindJavaModalProps {
  isOpen: boolean;
  localCount: number;
  message: { ok: boolean; text: string } | null;
  choosing: boolean;
  canChoose: boolean;
  onChoose: () => void;
  onClose: () => void;
}

/** 绑定本机 Java 子弹窗：经 createPortal 挂到 body，内嵌与弹窗形态都不受祖先层叠上下文限制。 */
export const BindJavaModal: React.FC<BindJavaModalProps> = ({
  isOpen,
  localCount,
  message,
  choosing,
  canChoose,
  onChoose,
  onClose,
}) => {
  useModalEscape(isOpen, onClose, ESCAPE_LAYER_PRIORITY.subModal);
  if (!isOpen) return null;

  return createPortal(
    <div className="fixed inset-0 z-[60] flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
      <div role="dialog" aria-modal="true" aria-label="绑定本地 Java" className="w-full max-w-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl p-6 space-y-4">
        <div className="flex items-center justify-between pb-3 border-b border-slate-200 dark:border-neutral-800">
          <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
            <FolderOpen className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
            <span>绑定本地 Java</span>
          </h3>
          <button type="button" onClick={onClose} aria-label="关闭绑定本地 Java" className="text-slate-400 hover:text-slate-700 dark:text-neutral-400 dark:hover:text-white cursor-pointer">
            <X className="w-4 h-4" />
          </button>
        </div>
        <p className="text-[11px] text-slate-500 dark:text-neutral-400 leading-relaxed">
          外部 Java 不会被自动发现（不读 JAVA_HOME、不扫 PATH）。每次选择都会新增一条独立绑定，不会替换之前添加的版本；只记录位置、不复制文件。
        </p>
        <p className="text-[11px] text-slate-600 dark:text-neutral-400">
          当前已手动绑定 {localCount} 个本机 Java；可继续添加其他版本。
        </p>
        {message ? (
          <div className={`font-mono text-[11px] leading-relaxed whitespace-pre-wrap ${message.ok ? 'text-emerald-700 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'}`}>
            {message.text}
          </div>
        ) : null}
        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={onChoose}
            disabled={choosing || !canChoose}
            className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
            title="选择一个 java 可执行文件；选定后会校验可执行性并写入设置"
          >
            <FolderOpen className="w-3.5 h-3.5" />
            <span>{choosing ? '选择中…' : '选择 Java…'}</span>
          </button>
          <button type="button" onClick={onClose} className="px-4 py-1.5 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-xs font-semibold text-slate-800 dark:text-neutral-200 transition-colors cursor-pointer">
            完成
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
};

interface DownloadJavaModalProps {
  isOpen: boolean;
  installProgress?: RuntimeInstallProgress | null;
  installing: boolean;
  selectedMajor: number;
  onSelectMajor: (major: number) => void;
  javaVersions: number[];
  versionsLoading: boolean;
  versionsError: string | null;
  onRetryVersions: () => void;
  runtimesMajorVersions: number[];
  licenseAccepted: boolean;
  onLicenseChange: (accepted: boolean) => void;
  onStartDownload: () => void;
  onCancelInstall?: (taskId: string) => void;
  cancellingTaskId: string | null;
  onClose: () => void;
}

/** 下载 Java 运行时子弹窗：保留 Azul Zulu 许可显式勾选与独立取消按钮无障碍名。 */
export const DownloadJavaModal: React.FC<DownloadJavaModalProps> = ({
  isOpen,
  installProgress,
  installing,
  selectedMajor,
  onSelectMajor,
  javaVersions,
  versionsLoading,
  versionsError,
  onRetryVersions,
  runtimesMajorVersions,
  licenseAccepted,
  onLicenseChange,
  onStartDownload,
  onCancelInstall,
  cancellingTaskId,
  onClose,
}) => {
  useModalEscape(isOpen, onClose, ESCAPE_LAYER_PRIORITY.subModal);
  if (!isOpen) return null;

  return createPortal(
    <div className="fixed inset-0 z-[60] flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
      <div role="dialog" aria-modal="true" aria-label="一键下载本地 Java 运行时" className="w-full max-w-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl p-6 space-y-4">
        <div className="flex items-center justify-between pb-3 border-b border-slate-200 dark:border-neutral-800">
          <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
            <Download className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
            <span>一键下载本地 Java 运行时</span>
          </h3>
          <button type="button" onClick={onClose} aria-label="关闭下载面板" className="text-slate-400 hover:text-slate-700 dark:text-neutral-400 dark:hover:text-white cursor-pointer">
            <X className="w-4 h-4" />
          </button>
        </div>

        {installProgress ? (
          <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800">
            <RuntimeInstallProgressView
              progress={installProgress}
              onCancel={onCancelInstall}
              cancelling={cancellingTaskId === installProgress.taskId}
              cancelAriaLabel="取消下载（下载面板）"
            />
          </div>
        ) : null}

        <div className="space-y-3">
          <p className="text-[10px] text-slate-500 dark:text-neutral-500">
            Java 由 Azul Zulu 提供；下拉列表为当前可下载的版本。
          </p>
          <div>
            <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300 block mb-1.5">
              Java 版本
            </label>
            {versionsLoading ? (
              <div className="flex items-center gap-2 px-3 py-2.5 rounded-lg bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 text-[11px] text-slate-500 dark:text-neutral-400">
                <RefreshCw className="w-3.5 h-3.5 animate-spin text-emerald-500 dark:text-emerald-400" />
                <span>正在获取 Java 版本列表…</span>
              </div>
            ) : versionsError ? (
              <div className="p-3 rounded-lg bg-red-500/10 border border-red-500/30 text-[11px] text-red-600 dark:text-red-400 space-y-2">
                <div>获取 Java 版本失败：{versionsError}</div>
                <button type="button" onClick={onRetryVersions} className="px-2.5 py-1 rounded bg-red-500/15 hover:bg-red-500/25 font-semibold transition-colors cursor-pointer">
                  重试
                </button>
              </div>
            ) : (
              <>
                <select
                  value={selectedMajor}
                  onChange={(e) => onSelectMajor(Number(e.target.value))}
                  disabled={javaVersions.length === 0}
                  className="w-full px-3 py-2 bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 rounded-lg text-xs text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500 disabled:opacity-50 disabled:cursor-not-allowed"
                >
                  {selectedMajor > 0 && !javaVersions.includes(selectedMajor) && (
                    <option value={selectedMajor}>Java {selectedMajor}（指定版本，不在可选列表）</option>
                  )}
                  {javaVersions.map((version) => (
                    <option key={version} value={version}>
                      Java {version}
                      {version === javaVersions[0] ? '（最新）' : ''}
                      {runtimesMajorVersions.includes(version) ? '（已安装）' : ''}
                    </option>
                  ))}
                </select>
                {javaVersions.length === 0 && (
                  <p className="mt-1 text-[10px] text-slate-500 dark:text-neutral-400">未获取到可用的 Java 版本。</p>
                )}
                {javaVersions.length > 0 && (
                  <p className="mt-1 text-[10px] text-slate-500 dark:text-neutral-500">
                    {runtimesMajorVersions.includes(selectedMajor)
                      ? '该版本已安装，下载会按来源侧最新构建更新。'
                      : '该版本尚未安装。'}
                  </p>
                )}
              </>
            )}
          </div>

          <label className="flex items-start gap-2 text-[11px] text-slate-600 dark:text-neutral-400 cursor-pointer">
            <input
              type="checkbox"
              checked={licenseAccepted}
              onChange={(e) => onLicenseChange(e.target.checked)}
              className="mt-0.5 w-3.5 h-3.5 accent-emerald-500 cursor-pointer"
            />
            <span>
              我已阅读并同意该发行版的许可条款（Azul Zulu，GPLv2 + Classpath Exception）。
              未勾选时后端会拒绝安装。
            </span>
          </label>

          <button
            type="button"
            onClick={onStartDownload}
            disabled={installing || !licenseAccepted || versionsLoading || Boolean(versionsError) || javaVersions.length === 0}
            className="w-full py-2.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs shadow-md transition-all cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed disabled:hover:bg-emerald-500"
          >
            {installing ? '正在安装…' : `立即开始下载 Azul Zulu Java ${selectedMajor}`}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
};
