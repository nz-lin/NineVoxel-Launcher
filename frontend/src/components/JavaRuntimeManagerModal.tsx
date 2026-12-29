import { errorMessage } from '../services/errors'
import React, { useEffect, useRef, useState } from 'react';
import {
  X,
  Coffee,
  Download,
  FolderOpen,
  CheckCircle2,
  Trash2,
  RefreshCw,
  Cpu,
  Play,
  Sparkles,
  AlertCircle,
  Check,
  CircleX
} from 'lucide-react';
import { JavaRuntime } from '../types/launcher';
import type { RuntimeInstallProgress, RuntimeProbeWarning } from '../types/runtime';
import { runtimeService } from '../services/runtime';
import { ConfirmDialog } from './ConfirmDialog';

interface JavaRuntimeManagerModalProps {
  isOpen: boolean;
  onClose: () => void;
  runtimes: JavaRuntime[];
  onDownloadRuntime: (majorVersion: number) => void;
  onDeleteRuntime: (id: string) => void;
  onOpenFolder: (path: string) => void;
  /** 当前选中的运行时标识（来自后端 java_runtimes.selected）。 */
  selectedRuntimeId?: string;
  /** 选择某个运行时；不传则渲染为只读列表。 */
  onSelectRuntime?: (runtimeId: string) => void;
  /** 重新探测已绑定与已安装的 Java；返回是否成功。不传则「重新探测」按钮不可用。 */
  onReload?: () => Promise<boolean>;
  /** 运行时列表是否正在读取；加载中不展示「还没有可用运行时」的空态。 */
  loading?: boolean;
  /** 读取或探测失败的错误信息。 */
  error?: string | null;
  /** 最近一次探测产生的非致命告警。 */
  warnings?: RuntimeProbeWarning[];
  /** 最近一次探测时间（毫秒时间戳），0 表示未知。 */
  probedAtMs?: number;
  /** 让用户选择并追加一个本机 Java 可执行文件；返回是否成功与提示文案。 */
  onChooseJavaPath?: () => Promise<{ ok: boolean; canceled?: boolean; message: string }>;
  /** 移除一个手动绑定的本机 Java；只移除绑定，不删除本机文件。 */
  onRemoveLocalRuntime?: (runtimeId: string) => void;
  /** 正在进行的安装进度；null 或未提供表示当前没有安装任务。 */
  installProgress?: RuntimeInstallProgress | null;
  /** 取消进行中的 Java 安装；只传 taskId，阶段以后端事件为准。 */
  onCancelInstall?: (taskId: string) => void;
  /**
   * 打开弹窗时要直接下载的 Java 大版本。
   *
   * 正数时自动展开下载子面板并预选该版本（即使不在固定版本列表里）；
   * 空 / 0 / 负数保持普通主弹窗。主代理负责在关闭弹窗后清空该 prop。
   */
  initialDownloadMajor?: number | null;
}

/** 安装进度视图：主弹窗与下载弹窗共用，避免两处文案/进度条不一致。 */
const RuntimeInstallProgressView: React.FC<{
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
        <span>
          安装失败
          {progress.errorCode ? `（${progress.errorCode}）` : ''}
        </span>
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
          style={{
            width: `${Math.min(100, Math.max(2, Math.round(progress.progress * 100)))}%`,
          }}
        />
      </div>
      {progress.phase === 'committing' ? (
        <div className="mt-1.5 text-[11px] text-slate-500 dark:text-neutral-400">
          正在完成，无法取消
        </div>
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

export const JavaRuntimeManagerModal: React.FC<JavaRuntimeManagerModalProps> = ({
  isOpen,
  onClose,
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
  initialDownloadMajor
}) => {
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<{ id: string; success: boolean; msg: string } | null>(null);
  /** 等待确认卸载的启动器托管运行时；确认前不执行删除。 */
  const [pendingUninstall, setPendingUninstall] = useState<JavaRuntime | null>(null);
  const [downloadModalOpen, setDownloadModalOpen] = useState(false);
  const [bindModalOpen, setBindModalOpen] = useState(false);
  const [selectedMajor, setSelectedMajor] = useState<number>(21);
  // 许可必须由用户显式勾选：后端在 acceptLicense 为 false 时直接拒绝安装。
  const [licenseAccepted, setLicenseAccepted] = useState(false);
  // Java 版本列表来自后端（固定为 25/21/17/16/8）；加载失败时保留错误并允许重试。
  const [javaVersions, setJavaVersions] = useState<number[]>([]);
  const [versionsLoading, setVersionsLoading] = useState(false);
  const [versionsError, setVersionsError] = useState<string | null>(null);
  const [versionsReloadToken, setVersionsReloadToken] = useState(0);
  // 手动指定 Java 的交互结果：成功与失败都回显，不做静默处理。
  const [javaPathMessage, setJavaPathMessage] = useState<{ ok: boolean; text: string } | null>(null);
  const [choosingPath, setChoosingPath] = useState(false);
  // 取消请求已发出的任务 id：防止重复点击，也避免两处进度视图同时重复发起。
  const cancellingTaskIdRef = useRef<string | null>(null);
  const cancelResetTimerRef = useRef<number | null>(null);
  const [cancellingTaskId, setCancellingTaskId] = useState<string | null>(null);
  // 由 initialDownloadMajor 指定的大版本：不因不在固定版本列表里而被覆盖成列表第一项。
  const pinnedMajorRef = useRef<number | null>(null);

  // 从不打开变为打开（或指定的大版本变化）时，决定是否自动展开下载子面板。
  // 依赖只有 isOpen 与 initialDownloadMajor：用户后续在面板内的操作不会触发重置。
  useEffect(() => {
    if (!isOpen) {
      // 关闭时收起内部下载面板并撤销许可勾选，避免下次以普通方式打开时残留状态。
      setDownloadModalOpen(false);
      setLicenseAccepted(false);
      pinnedMajorRef.current = null;
      return;
    }
    if (
      typeof initialDownloadMajor === 'number'
      && Number.isFinite(initialDownloadMajor)
      && initialDownloadMajor > 0
    ) {
      pinnedMajorRef.current = initialDownloadMajor;
      setSelectedMajor(initialDownloadMajor);
      // 许可必须由用户在本次操作中显式勾选，绝不随初始大版本自动接受。
      setLicenseAccepted(false);
      setDownloadModalOpen(true);
    }
  }, [isOpen, initialDownloadMajor]);

  // 安装阶段或任务变化后解除取消点击锁；组件卸载时清掉解锁定时器。
  useEffect(() => {
    cancellingTaskIdRef.current = null;
    setCancellingTaskId(null);
    if (cancelResetTimerRef.current !== null) {
      window.clearTimeout(cancelResetTimerRef.current);
      cancelResetTimerRef.current = null;
    }
  }, [installProgress?.taskId, installProgress?.phase]);

  useEffect(() => () => {
    if (cancelResetTimerRef.current !== null) {
      window.clearTimeout(cancelResetTimerRef.current);
      cancelResetTimerRef.current = null;
    }
  }, []);

  // 下载弹窗打开时拉取固定 Java 版本列表。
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
        // 只有未显式指定大版本（普通打开）时才回退到列表第一项；
        // 由 initialDownloadMajor 指定的大版本即使不在列表里也要保留，
        // 否则 Minecraft 1.17 需要的 Java 16 会被覆盖成列表第一项。
        if (
          versions.length > 0
          && pinnedMajorRef.current === null
          && !versions.includes(selectedMajor)
        ) {
          setSelectedMajor(versions[0]);
        }
      })
      .catch((cause) => {
        if (cancelled) return;
        setVersionsError(errorMessage(cause));
      })
      .finally(() => {
        if (!cancelled) setVersionsLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [downloadModalOpen, versionsReloadToken]);

  // 安装列表按实际存在的大版本分组，不再展示固定的 8/17/21/25 卡片。
  const installedByMajor = runtimes.reduce<Record<number, JavaRuntime[]>>((groups, runtime) => {
    const key = runtime.majorVersion;
    if (!groups[key]) groups[key] = [];
    groups[key].push(runtime);
    return groups;
  }, {});
  const groupedMajors = Object.keys(installedByMajor)
    .map((value) => Number(value))
    .sort((left, right) => right - left);

  const installing = installProgress != null
    && (installProgress.phase === 'downloading' || installProgress.phase === 'committing');

  const handleTestJava = async (runtime: JavaRuntime) => {
    setTestingId(runtime.id);
    setTestResult(null);
    try {
      // 后端没有「执行 java -version」的接口，这里调用真实重新探测，
      // 并把探测到的事实回显，不编造命令行输出；失败时如实给出失败结果。
      const ok = onReload ? await onReload() : false;
      if (!ok) {
        setTestResult({ id: runtime.id, success: false, msg: '重新探测失败，请查看列表上方的错误提示。' });
        return;
      }
      setTestResult({
        id: runtime.id,
        success: true,
        msg: `已重新探测：${runtime.vendor} ${runtime.versionString}（${runtime.architecture}）`,
      });
    } catch (cause) {
      const message = errorMessage(cause);
      setTestResult({ id: runtime.id, success: false, msg: `重新探测失败：${message}` });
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
      // 用户取消文件选择：不显示成功文案，也不弹错误。
      if (result.canceled) return;
      setJavaPathMessage({ ok: result.ok, text: result.message });
    } catch (cause) {
      const message = errorMessage(cause);
      setJavaPathMessage({ ok: false, text: `选择 Java 失败：${message}` });
    } finally {
      setChoosingPath(false);
    }
  };

  const handleTriggerDownload = () => {
    // 未勾选许可时按钮本就禁用，这里再守一道，避免以任何方式绕过。
    if (!licenseAccepted) return;
    onDownloadRuntime(selectedMajor);
    // 不关闭弹窗：下载进度要在这个弹窗内展示，避免用户关掉后看不到结果。
  };

  /**
   * 转发取消请求：空 taskId 或重复点击直接忽略。
   *
   * 阶段仍由后端事件驱动；这里只在短时间窗口内防止重复提交同一任务的取消。
   */
  const handleCancelInstall = (taskId: string) => {
    if (!onCancelInstall || taskId.trim() === '') return;
    if (cancellingTaskIdRef.current === taskId) return;
    cancellingTaskIdRef.current = taskId;
    setCancellingTaskId(taskId);
    if (cancelResetTimerRef.current !== null) {
      window.clearTimeout(cancelResetTimerRef.current);
    }
    cancelResetTimerRef.current = window.setTimeout(() => {
      cancelResetTimerRef.current = null;
      cancellingTaskIdRef.current = null;
      setCancellingTaskId(null);
    }, 2000);
    onCancelInstall(taskId);
  };

  // 顶层弹窗支持 Esc 关闭；打开子面板时先让子面板自身处理，不直接关闭整个管理器。
  useEffect(() => {
    if (!isOpen) return undefined;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      if (bindModalOpen) {
        setBindModalOpen(false);
        return;
      }
      if (downloadModalOpen) {
        setDownloadModalOpen(false);
        return;
      }
      onClose();
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [isOpen, bindModalOpen, downloadModalOpen, onClose]);

  // 提前返回必须放在所有 hooks 之后：否则弹窗开合会改变 hook 调用数量，
  // React 会抛出「Rendered more hooks than during the previous render」。
  if (!isOpen) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/60 dark:bg-black/75 backdrop-blur-sm animate-in fade-in duration-200">
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Java 管理"
        className="w-full max-w-3xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700/80 rounded-2xl shadow-2xl flex flex-col max-h-[85vh] overflow-hidden"
      >
        {/* Header */}
        <div className="px-6 py-4 border-b border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
          <div className="flex items-center gap-2.5 min-w-0 flex-1">
            <div className="w-8 h-8 shrink-0 rounded-lg bg-emerald-500/20 border border-emerald-500/30 flex items-center justify-center text-emerald-600 dark:text-emerald-400">
              <Coffee className="w-4 h-4" />
            </div>
            <div className="min-w-0">
               <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java 管理</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400 line-clamp-2">
                管理启动器安装的 Java，也可以添加电脑上已有的 Java。
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2 shrink-0">
            <button
              onClick={() => onOpenFolder('Ninevoxel/javaruntime')}
              className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-xs text-slate-700 dark:text-neutral-300 flex items-center gap-1.5 transition-colors cursor-pointer"
            >
              <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
              <span>打开运行时目录</span>
            </button>
            <button
              onClick={onClose}
              className="p-1.5 rounded-lg text-slate-400 dark:text-neutral-400 hover:text-slate-800 dark:hover:text-white hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Action strip */}
        <div className="px-6 py-3 border-b border-slate-200 dark:border-neutral-800/80 bg-slate-100/70 dark:bg-neutral-950/40 text-xs">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <span className="text-slate-600 dark:text-neutral-400">
              启动器会自动根据游戏实例选择对应大版本的 <code className="text-slate-900 dark:text-neutral-200 font-bold">bin/java</code>
            </span>

            <div className="flex items-center gap-2 shrink-0">
              <button
                onClick={() => {
                  setJavaPathMessage(null);
                  setBindModalOpen(true);
                }}
                className="px-3.5 py-1.5 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-200 font-semibold text-xs flex items-center gap-1.5 transition-colors cursor-pointer"
              >
                <FolderOpen className="w-3.5 h-3.5" />
                <span>绑定本地 Java</span>
              </button>
              <button
                onClick={() => setDownloadModalOpen(true)}
                className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-all shadow-sm cursor-pointer"
              >
                <Download className="w-3.5 h-3.5 stroke-[2.5]" />
                <span>下载Java运行时</span>
              </button>
            </div>
          </div>
        </div>

        {/* 安装进度：后端复用 download.task.changed.v1 推进度，taskId 形如
            runtime-install-<id>。这里只渲染事件真实携带的 progress 与阶段，
            不编造已下载字节数与速度。 */}
        {installProgress ? (
          <div className="px-6 py-2.5 border-b border-slate-200 dark:border-neutral-800/80 bg-white dark:bg-neutral-900">
            <RuntimeInstallProgressView
              progress={installProgress}
              onCancel={onCancelInstall ? handleCancelInstall : undefined}
              cancelling={cancellingTaskId === installProgress.taskId}
            />
          </div>
        ) : null}

        {/* Installed runtimes */}
        <div className="p-6 flex-1 overflow-y-auto space-y-4">
          {error && (
            <div role="alert" className="p-3 rounded-lg bg-red-500/10 border border-red-500/30 text-xs text-red-600 dark:text-red-400 flex items-start justify-between gap-3">
              <span className="break-all">{error}</span>
              {onReload && (
                <button
                  type="button"
                  onClick={() => void onReload()}
                  className="shrink-0 px-2 py-1 rounded bg-red-500/15 hover:bg-red-500/25 font-semibold cursor-pointer"
                >
                  重试
                </button>
              )}
            </div>
          )}
          {warnings.length > 0 && (
            <ul className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-[11px] text-amber-800 dark:text-amber-300 space-y-1">
              {warnings.map((warning, index) => (
                <li key={`${warning.code}-${index}`}>{warning.message}</li>
              ))}
            </ul>
          )}
          {probedAtMs > 0 && (
            <p className="text-[10px] text-slate-500 dark:text-neutral-500">
              最近探测：{new Date(probedAtMs).toLocaleString()}
            </p>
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
                <div className="text-sm font-semibold text-slate-800 dark:text-neutral-200">
                  {error ? 'Java 运行时读取失败' : '还没有可用的 Java 运行时'}
                </div>
                <div className="text-[11px] text-slate-500 dark:text-neutral-400">
                  {error
                    ? '请检查上方错误信息后重试。'
                    : '下载一个 Java 版本（由 Azul Zulu 提供），或绑定本机已安装的 Java。'}
                </div>
              </div>
              <button
                onClick={() => setDownloadModalOpen(true)}
                className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-all shadow-sm cursor-pointer"
              >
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
                    <div className="w-8 h-8 rounded-lg bg-emerald-500/15 text-emerald-600 dark:text-emerald-300 border border-emerald-500/30 flex items-center justify-center font-mono font-bold text-xs">
                      J{major}
                    </div>
                    <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java {major} 运行时</h3>
                    <span className="text-[10px] text-slate-500 dark:text-neutral-500">{groupRuntimes.length} 个</span>
                  </div>

                  {groupRuntimes.map((r) => (
                    <div
                      key={r.id}
                      className="p-3 rounded-lg bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 flex items-center justify-between text-xs"
                    >
                      <div className="space-y-0.5 min-w-0">
                        <div className="flex items-center gap-2">
                          <span className="font-semibold text-slate-800 dark:text-neutral-200">{r.vendor}</span>
                          <span className="text-slate-500 dark:text-neutral-500 font-mono text-[11px]">v{r.versionString}</span>
                          <span className="text-[10px] font-mono text-slate-600 dark:text-neutral-400 bg-slate-100 dark:bg-neutral-800 px-1 py-0.5 rounded">
                            {r.architecture}
                          </span>
                          {selectedRuntimeId === r.id && (
                            <span className="text-[10px] font-semibold text-emerald-700 dark:text-emerald-300 bg-emerald-500/15 border border-emerald-500/30 px-1.5 py-0.5 rounded">
                              当前选用
                            </span>
                          )}
                          {r.status === 'error' && (
                            <span className="text-[10px] text-red-600 dark:text-red-400">
                              {r.incompatibleReason ?? '与当前系统不兼容'}
                            </span>
                          )}
                        </div>
                        <div className="text-[11px] text-slate-500 dark:text-neutral-500 font-mono truncate max-w-xl">
                          {r.binaryPath
                            ? `路径: ${r.binaryPath}`
                            : r.isDownloadedByLauncher
                              ? '由启动器安装'
                              : '手动指定'}
                        </div>
                      </div>

                      <div className="flex items-center gap-2 shrink-0">
                        {onSelectRuntime && (
                          <button
                            onClick={() => onSelectRuntime(r.id)}
                            disabled={selectedRuntimeId === r.id}
                            className="px-2.5 py-1 rounded bg-emerald-500/15 hover:bg-emerald-500 text-emerald-700 dark:text-emerald-300 hover:text-white dark:hover:text-neutral-950 font-semibold flex items-center gap-1 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed disabled:hover:bg-emerald-500/15 disabled:hover:text-emerald-700 dark:disabled:hover:text-emerald-300"
                            title={selectedRuntimeId === r.id ? '当前已选用' : '设为本次启动使用的运行时'}
                          >
                            <Check className="w-3 h-3" />
                            <span>{selectedRuntimeId === r.id ? '已选用' : '选用'}</span>
                          </button>
                        )}

                        <button
                          onClick={() => void handleTestJava(r)}
                          disabled={testingId === r.id || !onReload}
                          className="px-2.5 py-1 rounded bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 hover:text-slate-900 dark:hover:text-white flex items-center gap-1 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                          title="重新探测已绑定与已安装的 Java"
                        >
                          {testingId === r.id ? (
                            <RefreshCw className="w-3 h-3 animate-spin text-emerald-500 dark:text-emerald-400" />
                          ) : (
                            <Play className="w-3 h-3 text-emerald-500 dark:text-emerald-400 fill-current" />
                          )}
                          <span>重新探测</span>
                        </button>

                        
                        {((r.isDownloadedByLauncher)
                          || (!r.isDownloadedByLauncher && onRemoveLocalRuntime)) && (
                          <button
                            onClick={() => {
                              if (r.isDownloadedByLauncher) {
                                // 卸载会删除磁盘上的运行时目录，必须先让用户确认。
                                setPendingUninstall(r);
                              } else {
                                onRemoveLocalRuntime?.(r.id);
                              }
                            }}
                            className="p-1.5 rounded bg-slate-100 dark:bg-neutral-800 hover:bg-red-500/15 dark:hover:bg-red-500/20 text-slate-400 dark:text-neutral-500 hover:text-red-600 dark:hover:text-red-400 transition-colors cursor-pointer"
                            title={r.isDownloadedByLauncher
                              ? '卸载启动器安装的 Java'
                              : '移除绑定（不删除本机文件）'}
                            aria-label={r.isDownloadedByLauncher
                              ? `卸载 ${r.vendor} Java ${r.majorVersion}`
                              : `移除本机 Java ${r.majorVersion} 绑定`}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        )}
                      </div>
                    </div>
                  ))}

                  {testResult && groupRuntimes.some((r) => r.id === testResult.id) && (
                    <div className={`p-2.5 rounded-lg border font-mono text-[10px] whitespace-pre-wrap leading-tight ${
                      testResult.success
                        ? 'bg-emerald-950/20 dark:bg-neutral-900 border-emerald-500/30 text-emerald-700 dark:text-emerald-400'
                        : 'bg-red-500/10 border-red-500/30 text-red-600 dark:text-red-400'
                    }`}>
                      {testResult.msg}
                    </div>
                  )}
                </div>
              );
            })
          )}
        </div>

        {/* Modal footer */}
        <div className="px-6 py-4 border-t border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
          <div className="text-xs text-slate-500 dark:text-neutral-400 flex items-center gap-1.5">
            <CheckCircle2 className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
            <span>所有由启动器下载的 Java 运行时独立存放，不修改系统环境变量</span>
          </div>

          <button
            onClick={onClose}
            className="px-4 py-2 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-xs font-semibold text-slate-800 dark:text-neutral-200 transition-colors cursor-pointer"
          >
            完成
          </button>
        </div>
      </div>

      {pendingUninstall && (
        <ConfirmDialog
          title="卸载 Java 运行时"
          message={`将删除启动器安装的 ${pendingUninstall.vendor} Java ${pendingUninstall.majorVersion}（${pendingUninstall.versionString}）及其文件，正在使用该运行时的实例需要重新选择或安装 Java。`}
          confirmLabel="卸载"
          danger
          onCancel={() => setPendingUninstall(null)}
          onConfirm={() => {
            const target = pendingUninstall;
            setPendingUninstall(null);
            onDeleteRuntime(target.id);
          }}
        />
      )}

      {/* Sub-modal: Bind external Java */}
      {bindModalOpen && (
        <div className="fixed inset-0 z-60 flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
          <div className="w-full max-w-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl p-6 space-y-4">
            <div className="flex items-center justify-between pb-3 border-b border-slate-200 dark:border-neutral-800">
              <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
                <FolderOpen className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
                <span>绑定本地 Java</span>
              </h3>
              <button onClick={() => setBindModalOpen(false)} className="text-slate-400 hover:text-slate-700 dark:text-neutral-400 dark:hover:text-white cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>

            <p className="text-[11px] text-slate-500 dark:text-neutral-400 leading-relaxed">
              外部 Java 不会被自动发现（不读 JAVA_HOME、不扫 PATH）。每次选择都会新增一条独立绑定，不会替换之前添加的版本；只记录位置、不复制文件。
            </p>

            <p className="text-[11px] text-slate-600 dark:text-neutral-400">
              当前已手动绑定 {runtimes.filter((runtime) => !runtime.isDownloadedByLauncher).length} 个本机 Java；可继续添加其他版本。
            </p>

            {javaPathMessage ? (
              <div
                className={`font-mono text-[11px] leading-relaxed whitespace-pre-wrap ${
                  javaPathMessage.ok
                    ? 'text-emerald-700 dark:text-emerald-400'
                    : 'text-red-600 dark:text-red-400'
                }`}
              >
                {javaPathMessage.text}
              </div>
            ) : null}

            <div className="flex items-center justify-end gap-2 pt-1">
              <button
                onClick={() => void handleChooseJavaPath()}
                disabled={choosingPath || !onChooseJavaPath}
                className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                title="选择一个 java 可执行文件；选定后会校验可执行性并写入设置"
              >
                <FolderOpen className="w-3.5 h-3.5" />
                <span>{choosingPath ? '选择中…' : '选择 Java…'}</span>
              </button>
              <button
                onClick={() => setBindModalOpen(false)}
                className="px-4 py-1.5 rounded-lg bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-xs font-semibold text-slate-800 dark:text-neutral-200 transition-colors cursor-pointer"
              >
                完成
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Sub-modal: Download specific runtime */}
      {downloadModalOpen && (
        <div className="fixed inset-0 z-60 flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
          <div className="w-full max-w-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl p-6 space-y-4">
            <div className="flex items-center justify-between pb-3 border-b border-slate-200 dark:border-neutral-800">
              <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
                <Download className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
                <span>一键下载本地 Java 运行时</span>
              </h3>
              <button onClick={() => setDownloadModalOpen(false)} className="text-slate-400 hover:text-slate-700 dark:text-neutral-400 dark:hover:text-white cursor-pointer">
                <X className="w-4 h-4" />
              </button>
            </div>

            {installProgress ? (
              <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800">
                <RuntimeInstallProgressView
                  progress={installProgress}
                  onCancel={onCancelInstall ? handleCancelInstall : undefined}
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
                    <button
                      type="button"
                      onClick={() => setVersionsReloadToken((value) => value + 1)}
                      className="px-2.5 py-1 rounded bg-red-500/15 hover:bg-red-500/25 font-semibold transition-colors cursor-pointer"
                    >
                      重试
                    </button>
                  </div>
                ) : (
                  <>
                    <select
                      value={selectedMajor}
                      onChange={(e) => {
                        pinnedMajorRef.current = null;
                        setSelectedMajor(Number(e.target.value));
                      }}
                      disabled={javaVersions.length === 0}
                      className="w-full px-3 py-2 bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 rounded-lg text-xs text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500 disabled:opacity-50 disabled:cursor-not-allowed"
                    >
                      {selectedMajor > 0 && !javaVersions.includes(selectedMajor) && (
                        <option value={selectedMajor}>
                          Java {selectedMajor}（指定版本，不在可选列表）
                        </option>
                      )}
                      {javaVersions.map((version) => (
                        <option key={version} value={version}>
                          Java {version}
                          {version === javaVersions[0] ? '（最新）' : ''}
                          {runtimes.some((runtime) => runtime.majorVersion === version) ? '（已安装）' : ''}
                        </option>
                      ))}
                    </select>
                    {javaVersions.length === 0 && (
                      <p className="mt-1 text-[10px] text-slate-500 dark:text-neutral-400">
                        未获取到可用的 Java 版本。
                      </p>
                    )}
                    {javaVersions.length > 0 && (
                      <p className="mt-1 text-[10px] text-slate-500 dark:text-neutral-500">
                        {runtimes.some((runtime) => runtime.majorVersion === selectedMajor)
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
                  onChange={(e) => setLicenseAccepted(e.target.checked)}
                  className="mt-0.5 w-3.5 h-3.5 accent-emerald-500 cursor-pointer"
                />
                <span>
                  我已阅读并同意该发行版的许可条款（Azul Zulu，GPLv2 + Classpath Exception）。
                  未勾选时后端会拒绝安装。
                </span>
              </label>

              <button
                onClick={handleTriggerDownload}
                disabled={installing || !licenseAccepted || versionsLoading || Boolean(versionsError) || javaVersions.length === 0}
                className="w-full py-2.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs shadow-md transition-all cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed disabled:hover:bg-emerald-500"
              >
                {installing ? '正在安装…' : `立即开始下载 Azul Zulu Java ${selectedMajor}`}
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};
