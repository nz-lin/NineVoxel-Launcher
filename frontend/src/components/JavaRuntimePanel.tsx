import React, { useEffect, useRef, useState } from 'react';
import {
  X, Coffee, Download, FolderOpen, CheckCircle2, Trash2, RefreshCw, Play, AlertCircle, Check,
} from 'lucide-react';
import type { JavaRuntime } from '../types/launcher';
import type { RuntimeInstallProgress, RuntimeProbeWarning } from '../types/runtime';
import { errorMessage } from '../services/errors';
import { runtimeService } from '../services/runtime';
import { ConfirmDialog } from './ConfirmDialog';
import {
  RuntimeInstallProgressView,
  BindJavaModal,
  DownloadJavaModal,
} from './java-runtime/JavaRuntimeDialogs';

/** Java 运行时管理所需的领域数据与操作回调（由 App.tsx / useJavaRuntimes 统一持有）。 */
export interface JavaRuntimePanelProps {
  runtimes: JavaRuntime[];
  onDownloadRuntime: (majorVersion: number) => void;
  onDeleteRuntime: (id: string) => void;
  onOpenFolder: (path: string) => void;
  /** 当前选中的运行时标识（来自后端 java_runtimes.selected）。 */
  selectedRuntimeId?: string;
  /** 选择某个运行时；不传则渲染为只读列表。 */
  onSelectRuntime?: (runtimeId: string) => void;
  /** 重新探测已绑定与已安装的 Java；不传则「重新探测」按钮不可用。 */
  onReload?: () => Promise<boolean>;
  loading?: boolean;
  error?: string | null;
  warnings?: RuntimeProbeWarning[];
  probedAtMs?: number;
  onChooseJavaPath?: () => Promise<{ ok: boolean; canceled?: boolean; message: string }>;
  onRemoveLocalRuntime?: (runtimeId: string) => void;
  installProgress?: RuntimeInstallProgress | null;
  onCancelInstall?: (taskId: string) => void;
}

export interface JavaRuntimePanelComponentProps extends JavaRuntimePanelProps {
  /** inline：嵌入「全局设置 → Java 环境」自然滚动；modal：弹窗内部滚动。 */
  variant: 'inline' | 'modal';
  /** modal 模式下与 isOpen 同步，用于重置下载面板；inline 默认恒为 true。 */
  active?: boolean;
  /** modal 模式下关闭弹窗的回调。 */
  onClose?: () => void;
  initialDownloadMajor?: number | null;
}

/**
 * Java 运行时管理面板：同一份实现支撑「设置页内嵌」与「JavaRuntimeManagerModal 弹窗」。
 * 内部 Esc 由各自子弹窗（subModal=60）和 ConfirmDialog（confirm=100）按栈处理，外层无需手动判断。
 */
export const JavaRuntimePanel: React.FC<JavaRuntimePanelComponentProps> = ({
  variant,
  active = true,
  onClose,
  initialDownloadMajor = null,
  runtimes,
  onDownloadRuntime,
  onDeleteRuntime,
  onOpenFolder,
  selectedRuntimeId,
  onSelectRuntime,
  onReload,
  loading = false,
  error = null,
  warnings = [],
  probedAtMs = 0,
  onChooseJavaPath,
  onRemoveLocalRuntime,
  installProgress,
  onCancelInstall,
}) => {
  const isInline = variant === 'inline';
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<{ id: string; success: boolean; msg: string } | null>(null);
  const [pendingUninstall, setPendingUninstall] = useState<JavaRuntime | null>(null);
  const [downloadModalOpen, setDownloadModalOpen] = useState(false);
  const [bindModalOpen, setBindModalOpen] = useState(false);
  const [selectedMajor, setSelectedMajor] = useState<number>(21);
  const [licenseAccepted, setLicenseAccepted] = useState(false);
  const [javaVersions, setJavaVersions] = useState<number[]>([]);
  const [versionsLoading, setVersionsLoading] = useState(false);
  const [versionsError, setVersionsError] = useState<string | null>(null);
  const [versionsReloadToken, setVersionsReloadToken] = useState(0);
  const [javaPathMessage, setJavaPathMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const [choosingPath, setChoosingPath] = useState(false);
  const cancellingTaskIdRef = useRef<string | null>(null);
  const cancelResetTimerRef = useRef<number | null>(null);
  const [cancellingTaskId, setCancellingTaskId] = useState<string | null>(null);
  const pinnedMajorRef = useRef<number | null>(null);

  useEffect(() => {
    if (!active) {
      setDownloadModalOpen(false);
      setLicenseAccepted(false);
      pinnedMajorRef.current = null;
      return;
    }
    if (typeof initialDownloadMajor === 'number' && Number.isFinite(initialDownloadMajor) && initialDownloadMajor > 0) {
      pinnedMajorRef.current = initialDownloadMajor;
      setSelectedMajor(initialDownloadMajor);
      setLicenseAccepted(false);
      setDownloadModalOpen(true);
    }
  }, [active, initialDownloadMajor]);

  useEffect(() => {
    cancellingTaskIdRef.current = null;
    setCancellingTaskId(null);
    if (cancelResetTimerRef.current !== null) {
      window.clearTimeout(cancelResetTimerRef.current);
      cancelResetTimerRef.current = null;
    }
  }, [installProgress?.taskId, installProgress?.phase]);

  useEffect(() => () => {
    if (cancelResetTimerRef.current !== null) window.clearTimeout(cancelResetTimerRef.current);
  }, []);

  useEffect(() => {
    if (!downloadModalOpen) return;
    let cancelled = false;
    setVersionsLoading(true);
    setVersionsError(null);
    void runtimeService
      .listVersions()
      .then((versions) => {
        if (cancelled) return;
        setJavaVersions(versions);
        if (versions.length > 0 && pinnedMajorRef.current === null && !versions.includes(selectedMajor)) {
          setSelectedMajor(versions[0]);
        }
      })
      .catch((cause) => {
        if (!cancelled) setVersionsError(errorMessage(cause));
      })
      .finally(() => {
        if (!cancelled) setVersionsLoading(false);
      });
    return () => { cancelled = true; };
  }, [downloadModalOpen, versionsReloadToken]);

  const installedByMajor = runtimes.reduce<Record<number, JavaRuntime[]>>((groups, runtime) => {
    (groups[runtime.majorVersion] ??= []).push(runtime);
    return groups;
  }, {});
  const groupedMajors = Object.keys(installedByMajor).map(Number).sort((left, right) => right - left);
  const installing = installProgress != null
    && (installProgress.phase === 'downloading' || installProgress.phase === 'committing');

  const handleTestJava = async (runtime: JavaRuntime) => {
    setTestingId(runtime.id);
    setTestResult(null);
    try {
      // 后端没有「执行 java -version」的接口：调用真实重新探测并回显探测事实，不编造命令行输出。
      const ok = onReload ? await onReload() : false;
      setTestResult(ok
        ? { id: runtime.id, success: true, msg: `已重新探测：${runtime.vendor} ${runtime.versionString}（${runtime.architecture}）` }
        : { id: runtime.id, success: false, msg: '重新探测失败，请查看列表上方的错误提示。' });
    } catch (cause) {
      setTestResult({ id: runtime.id, success: false, msg: `重新探测失败：${errorMessage(cause)}` });
    } finally {
      setTestingId(null);
    }
  };

  const handleChooseJavaPath = async () => {
    if (!onChooseJavaPath) return;
    setChoosingPath(true);
    setJavaPathMessage(null);
    try {
      const result = await onChooseJavaPath();
      if (result.canceled) return;
      setJavaPathMessage({ ok: result.ok, text: result.message });
    } catch (cause) {
      setJavaPathMessage({ ok: false, text: `选择 Java 失败：${errorMessage(cause)}` });
    } finally {
      setChoosingPath(false);
    }
  };

  const handleTriggerDownload = () => {
    if (!licenseAccepted) return;
    onDownloadRuntime(selectedMajor);
  };

  const handleCancelInstall = (taskId: string) => {
    if (!onCancelInstall || taskId.trim() === '' || cancellingTaskIdRef.current === taskId) return;
    cancellingTaskIdRef.current = taskId;
    setCancellingTaskId(taskId);
    if (cancelResetTimerRef.current !== null) window.clearTimeout(cancelResetTimerRef.current);
    cancelResetTimerRef.current = window.setTimeout(() => {
      cancelResetTimerRef.current = null;
      cancellingTaskIdRef.current = null;
      setCancellingTaskId(null);
    }, 2000);
    onCancelInstall(taskId);
  };

  const rootClass = isInline
    ? 'bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 rounded-2xl shadow-xs overflow-hidden flex flex-col'
    : 'flex flex-col flex-1 min-h-0';

  return (
    <div className={rootClass}>
      {/* Header：弹窗标题保持「Java 管理」，内嵌卡片标题「Java 运行时管理」 */}
      <div className="px-6 py-4 border-b border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
        <div className="flex items-center gap-2.5 min-w-0 flex-1">
          <div className="w-8 h-8 shrink-0 rounded-lg bg-emerald-500/20 border border-emerald-500/30 flex items-center justify-center text-emerald-600 dark:text-emerald-400">
            <Coffee className="w-4 h-4" />
          </div>
          <div className="min-w-0">
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">{isInline ? 'Java 运行时管理' : 'Java 管理'}</h2>
            <p className="text-[11px] text-slate-500 dark:text-neutral-400 line-clamp-2">管理启动器安装的 Java，也可以添加电脑上已有的 Java。</p>
          </div>
        </div>
        <div className="flex items-center gap-2 shrink-0">
          <button type="button" onClick={() => onOpenFolder('Ninevoxel/javaruntime')} className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 text-xs flex items-center gap-1.5 transition-colors cursor-pointer">
            <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
            <span>打开运行时目录</span>
          </button>
          {!isInline && onClose && (
            <button type="button" onClick={onClose} aria-label="关闭 Java 管理" className="p-1.5 rounded-lg text-slate-400 dark:text-neutral-400 hover:text-slate-800 dark:hover:text-white hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer">
              <X className="w-4 h-4" />
            </button>
          )}
        </div>
      </div>

      {/* Action strip */}
      <div className="px-6 py-3 border-b border-slate-200 dark:border-neutral-800/80 bg-slate-100/70 dark:bg-neutral-950/40 text-xs">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <span className="text-slate-600 dark:text-neutral-400">
            启动器会自动根据游戏实例选择对应大版本的 <code className="text-slate-900 dark:text-neutral-200 font-bold">bin/java</code>
          </span>
          <div className="flex items-center gap-2 shrink-0">
            <button type="button" onClick={() => { setJavaPathMessage(null); setBindModalOpen(true); }} className="px-3.5 py-1.5 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-200 font-semibold text-xs flex items-center gap-1.5 transition-colors cursor-pointer">
              <FolderOpen className="w-3.5 h-3.5" />
              <span>绑定本地 Java</span>
            </button>
            <button type="button" onClick={() => setDownloadModalOpen(true)} className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-all shadow-sm cursor-pointer">
              <Download className="w-3.5 h-3.5 stroke-[2.5]" />
              <span>下载Java运行时</span>
            </button>
          </div>
        </div>
      </div>

      {installProgress ? (
        <div className="px-6 py-2.5 border-b border-slate-200 dark:border-neutral-800/80 bg-white dark:bg-neutral-900">
          <RuntimeInstallProgressView
            progress={installProgress}
            onCancel={onCancelInstall ? handleCancelInstall : undefined}
            cancelling={cancellingTaskId === installProgress.taskId}
          />
        </div>
      ) : null}

      {/* Installed runtimes：内嵌不加内层滚动条，避免双滚动 */}
      <div className={isInline ? 'p-6 space-y-4' : 'p-6 flex-1 overflow-y-auto space-y-4'}>
        {error && (
          <div role="alert" className="p-3 rounded-lg bg-red-500/10 border border-red-500/30 text-xs text-red-600 dark:text-red-400 flex items-start justify-between gap-3">
            <span className="break-all">{error}</span>
            {onReload && (
              <button type="button" onClick={() => void onReload()} className="shrink-0 px-2 py-1 rounded bg-red-500/15 hover:bg-red-500/25 font-semibold cursor-pointer">重试</button>
            )}
          </div>
        )}
        {warnings.length > 0 && (
          <ul className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-[11px] text-amber-800 dark:text-amber-300 space-y-1">
            {warnings.map((warning, index) => <li key={`${warning.code}-${index}`}>{warning.message}</li>)}
          </ul>
        )}
        {probedAtMs > 0 && (
          <p className="text-[10px] text-slate-500 dark:text-neutral-500">最近探测：{new Date(probedAtMs).toLocaleString()}</p>
        )}
        {loading && groupedMajors.length === 0 ? (
          <div className="p-8 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-dashed border-slate-300 dark:border-neutral-700 flex flex-col items-center justify-center gap-2 text-center">
            <RefreshCw className="w-6 h-6 text-emerald-500 animate-spin" />
            <div className="text-sm font-semibold text-slate-700 dark:text-neutral-300">正在读取 Java 运行时…</div>
          </div>
        ) : groupedMajors.length === 0 ? (
          <div className="p-8 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-dashed border-slate-300 dark:border-neutral-700 flex flex-col items-center justify-center gap-3 text-center">
            <Coffee className="w-8 h-8 text-slate-400 dark:text-neutral-500" />
            <div className="space-y-1">
              <div className="text-sm font-semibold text-slate-800 dark:text-neutral-200">{error ? 'Java 运行时读取失败' : '还没有可用的 Java 运行时'}</div>
              <div className="text-[11px] text-slate-500 dark:text-neutral-400">
                {error ? '请检查上方错误信息后重试。' : '下载一个 Java 版本（由 Azul Zulu 提供），或绑定本机已安装的 Java。'}
              </div>
            </div>
            <button type="button" onClick={() => setDownloadModalOpen(true)} className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-all shadow-sm cursor-pointer">
              <Download className="w-3.5 h-3.5" />
              <span>下载Java运行时</span>
            </button>
          </div>
        ) : (
          groupedMajors.map((major) => {
            const groupRuntimes = installedByMajor[major];
            return (
              <div key={major} className="space-y-2">
                <div className="flex items-center gap-2">
                  <div className="w-8 h-8 rounded-lg bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 border border-emerald-500/30 flex items-center justify-center font-mono font-bold text-xs">J{major}</div>
                  <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java {major} 运行时</h3>
                  <span className="text-[10px] text-slate-500 dark:text-neutral-500">{groupRuntimes.length} 个</span>
                </div>
                {groupRuntimes.map((r) => (
                  <div key={r.id} className="p-3 rounded-lg bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 flex flex-wrap items-center justify-between gap-3 text-xs">
                    <div className="space-y-0.5 min-w-0">
                      <div className="flex items-center gap-2 flex-wrap">
                        <span className="font-semibold text-slate-800 dark:text-neutral-200">{r.vendor}</span>
                        <span className="text-slate-500 dark:text-neutral-500 font-mono text-[11px]">v{r.versionString}</span>
                        <span className="text-[10px] font-mono text-slate-600 dark:text-neutral-400 bg-slate-100 dark:bg-neutral-800 px-1 py-0.5 rounded">{r.architecture}</span>
                        {selectedRuntimeId === r.id && (
                          <span className="text-[10px] font-semibold text-emerald-700 dark:text-emerald-300 bg-emerald-500/15 border border-emerald-500/30 px-1.5 py-0.5 rounded">当前选用</span>
                        )}
                        {r.status === 'error' && (
                          <span className="text-[10px] text-red-600 dark:text-red-400">{r.incompatibleReason ?? '与当前系统不兼容'}</span>
                        )}
                      </div>
                      <div className="text-[11px] text-slate-500 dark:text-neutral-500 font-mono truncate max-w-xl" title={r.binaryPath}>
                        {r.binaryPath ? `路径: ${r.binaryPath}` : r.isDownloadedByLauncher ? '由启动器安装' : '手动指定'}
                      </div>
                    </div>
                    <div className="flex items-center gap-2 shrink-0">
                      {onSelectRuntime && (
                        <button type="button" onClick={() => onSelectRuntime(r.id)} disabled={selectedRuntimeId === r.id} title={selectedRuntimeId === r.id ? '当前已选用' : '设为本次启动使用的运行时'} className="px-2.5 py-1 rounded bg-emerald-500/15 hover:bg-emerald-500 text-emerald-700 dark:text-emerald-300 hover:text-white dark:hover:text-neutral-950 font-semibold flex items-center gap-1 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed disabled:hover:bg-emerald-500/15 disabled:hover:text-emerald-700 dark:disabled:hover:text-emerald-300">
                          <Check className="w-3 h-3" />
                          <span>{selectedRuntimeId === r.id ? '已选用' : '选用'}</span>
                        </button>
                      )}
                      <button type="button" onClick={() => void handleTestJava(r)} disabled={testingId === r.id || !onReload} title="重新探测已绑定与已安装的 Java" className="px-2.5 py-1 rounded bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 hover:text-slate-900 dark:hover:text-white flex items-center gap-1 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed">
                        {testingId === r.id ? <RefreshCw className="w-3 h-3 animate-spin text-emerald-500 dark:text-emerald-400" /> : <Play className="w-3 h-3 text-emerald-500 dark:text-emerald-400 fill-current" />}
                        <span>重新探测</span>
                      </button>
                      {(r.isDownloadedByLauncher || (!r.isDownloadedByLauncher && onRemoveLocalRuntime)) && (
                        <button
                          type="button"
                          onClick={() => {
                            if (r.isDownloadedByLauncher) setPendingUninstall(r);
                            else onRemoveLocalRuntime?.(r.id);
                          }}
                          className="p-1.5 rounded bg-slate-100 dark:bg-neutral-800 hover:bg-red-500/15 dark:hover:bg-red-500/20 text-slate-400 dark:text-neutral-500 hover:text-red-600 dark:hover:text-red-400 transition-colors cursor-pointer"
                          title={r.isDownloadedByLauncher ? '卸载启动器安装的 Java' : '移除绑定（不删除本机文件）'}
                          aria-label={r.isDownloadedByLauncher ? `卸载 ${r.vendor} Java ${r.majorVersion}` : `移除本机 Java ${r.majorVersion} 绑定`}
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      )}
                    </div>
                  </div>
                ))}
                {testResult && groupRuntimes.some((r) => r.id === testResult.id) && (
                  <div className={`p-2.5 rounded-lg border font-mono text-[10px] whitespace-pre-wrap leading-tight ${testResult.success ? 'bg-emerald-950/20 dark:bg-neutral-900 border-emerald-500/30 text-emerald-700 dark:text-emerald-400' : 'bg-red-500/10 border-red-500/30 text-red-600 dark:text-red-400'}`}>
                    {testResult.msg}
                  </div>
                )}
              </div>
            );
          })
        )}
      </div>

      <div className="px-6 py-4 border-t border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
        <div className="text-xs text-slate-500 dark:text-neutral-400 flex items-center gap-1.5">
          <CheckCircle2 className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
          <span>所有由启动器下载的 Java 运行时独立存放，不修改系统环境变量</span>
        </div>
        {!isInline && onClose && (
          <button type="button" onClick={onClose} className="px-4 py-2 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-xs font-semibold text-slate-800 dark:text-neutral-200 transition-colors cursor-pointer">
            完成
          </button>
        )}
      </div>

      {pendingUninstall && (
        <ConfirmDialog
          title="卸载 Java 运行时"
          message={`将删除启动器安装的 ${pendingUninstall.vendor} Java ${pendingUninstall.majorVersion}（${pendingUninstall.versionString}）及其文件，正在使用该运行时的实例需要重新选择或安装 Java。`}
          confirmLabel="卸载"
          danger
          onCancel={() => setPendingUninstall(null)}
          onConfirm={() => { const target = pendingUninstall; setPendingUninstall(null); onDeleteRuntime(target.id); }}
        />
      )}

      <BindJavaModal
        isOpen={bindModalOpen}
        localCount={runtimes.filter((runtime) => !runtime.isDownloadedByLauncher).length}
        message={javaPathMessage}
        choosing={choosingPath}
        canChoose={Boolean(onChooseJavaPath)}
        onChoose={() => void handleChooseJavaPath()}
        onClose={() => setBindModalOpen(false)}
      />
      <DownloadJavaModal
        isOpen={downloadModalOpen}
        installProgress={installProgress}
        installing={installing}
        selectedMajor={selectedMajor}
        onSelectMajor={(major) => { pinnedMajorRef.current = null; setSelectedMajor(major); }}
        javaVersions={javaVersions}
        versionsLoading={versionsLoading}
        versionsError={versionsError}
        onRetryVersions={() => setVersionsReloadToken((v) => v + 1)}
        runtimesMajorVersions={runtimes.map((r) => r.majorVersion)}
        licenseAccepted={licenseAccepted}
        onLicenseChange={setLicenseAccepted}
        onStartDownload={handleTriggerDownload}
        onCancelInstall={onCancelInstall ? handleCancelInstall : undefined}
        cancellingTaskId={cancellingTaskId}
        onClose={() => setDownloadModalOpen(false)}
      />
    </div>
  );
};
