import { errorMessage } from '../services/errors'
import React, { useEffect, useState } from 'react';
import {
  Settings,
  Cpu,
  Coffee,
  Globe,
  Sliders,
  Sparkles,
  Check,
  RefreshCw,
  Monitor,
  FolderOpen,
  HardDrive,
  Sun,
  Moon,
  Palette,
  Trash2
} from 'lucide-react';
import { LauncherSettings, JavaRuntime } from '../types/launcher';
import { ConfirmDialog } from './ConfirmDialog';
import { instanceService, subscribeCoreRebuildProgress } from '../services/instance';

/** 全局默认最大分配内存的下限（MB）：低于 2 GB 的堆无法启动现代 Minecraft。 */
const MIN_MEMORY_MB = 2048;

/** 物理内存探测失败时的回退上限（MB）：保守值，避免在未知机器上鼓励过度分配。 */
const FALLBACK_MAX_MEMORY_MB = 8192;

/**
 * 把物理内存总量换算成滑块上限。
 *
 * @param physicalMb 后端探测到的物理内存（MiB）；0 或负数表示未知
 * @returns 向下取整到整 GB 的上限，且不低于下限
 *
 * 向下取整而不是向上：上限一旦超过物理内存，滑块最右端就是「一定触发换页」的位置，
 * 用户拖到头反而得到最差的结果。硬件保留也会让报告值比标称容量略小
 * （例如 32 GB 机器报告 31.9 GB），取整正好抹平这点差异。
 */
function resolveMemoryCeilingMb(physicalMb?: number): number {
  if (!physicalMb || physicalMb <= 0) {
    return FALLBACK_MAX_MEMORY_MB;
  }
  const wholeGb = Math.floor(physicalMb / 1024) * 1024;
  return Math.max(MIN_MEMORY_MB, wholeGb);
}

/**
 * 按上限生成刻度：取 25% / 50% / 75% / 100% 四个点，并对齐到整 GB。
 *
 * 标签位置由 `mb` 换算成百分比定位，**不能**用 justify-between 均分：
 * 均分会把 8 GB 画到 33% 处，而它在滑块上的真实位置只有约 20%，
 * 导致「滑块停在 8G 上、标签却指向别处」。
 *
 * @param maxMb 滑块上限
 * @returns 递增的刻度列表，含下限点
 */
function buildMemoryTicks(maxMb: number): Array<{ mb: number; label: string }> {
  // 兜底：上限必须是有限正数，否则下面的取整会算出 NaN，标签直接显示「NaN GB」。
  const safeMax = Number.isFinite(maxMb) && maxMb > 0 ? maxMb : FALLBACK_MAX_MEMORY_MB;
  // 对齐到 4 GB：1 GB 粒度会在大内存机器上产出「95 GB」这类不圆整的标签，
  // 4 GB 对 8 GB 机器仍够细（25% 恰好是 2 GB），对大机器则整得好看。
  const granularity = 4 * 1024;
  const ratios = [0.25, 0.5, 0.75, 1];
  const points = ratios.map((ratio) => Math.round((safeMax * ratio) / granularity) * granularity);
  // 去重并夹在 [下限, 上限] 内：小内存机器上 25% 可能低于下限。
  const unique = Array.from(new Set([MIN_MEMORY_MB, ...points]))
    .map((mb) => Math.min(Math.max(mb, MIN_MEMORY_MB), safeMax))
    .sort((left, right) => left - right);
  return unique.map((mb) => ({
    mb,
    label: mb % 1024 === 0 ? `${mb / 1024} GB` : `${(mb / 1024).toFixed(1)} GB`,
  }));
}

interface SettingsViewProps {
  settings: LauncherSettings;
  onUpdateSettings: (newSettings: LauncherSettings) => void;
  /** 是否正在写入设置库。 */
  saving?: boolean;
  /** 写入失败的说明；为空表示没有错误。 */
  saveError?: string | null;
  /** 最近一次成功写入后端的时间戳；变化即表示刚刚保存成功。 */
  lastSavedAt?: number | null;
  /** 仅本会话有效、后端尚无对应持久化能力的字段名。 */
  unsupportedFields?: readonly string[];
  javaRuntimes: JavaRuntime[];
  onOpenJavaManager: () => void;
  onOpenFolder: (path: string) => void;
  /**
   * 本机物理内存总量（MiB），来自 `AppService.Snapshot()` 的真实探测。
   *
   * 0 或未提供表示未知：滑块回退到保守上限，界面不得假装知道机器有多大。
   */
  totalMemoryMb?: number;
  /** 当前选中实例：用于重建前显示该实例核心的磁盘空间预估。 */
  selectedInstanceId?: string;
}

export const SettingsView: React.FC<SettingsViewProps> = ({
  settings,
  onUpdateSettings,
  saving = false,
  saveError = null,
  lastSavedAt = null,
  unsupportedFields = [],
  javaRuntimes,
  onOpenJavaManager,
  onOpenFolder,
  totalMemoryMb,
  selectedInstanceId
}) => {
  const [localSettings, setLocalSettings] = useState<LauncherSettings>(settings);
  const [savedBadge, setSavedBadge] = useState(false);
  /** 核心重建的确认框、进行状态与结果提示。 */
  const [confirmRebuildOpen, setConfirmRebuildOpen] = useState(false);
  const [rebuildBusy, setRebuildBusy] = useState(false);
  const [rebuildMessage, setRebuildMessage] = useState<string | null>(null);
  /**
   * 重建进度：阶段文案与 0~1 的比例。
   *
   * 只用于观感；完成与否一律以 `rebuildCore()` 的返回值为准——事件可能丢失，
   * 把进度条走到 100% 当成「成功」会在中途失败时给出错误结论。
   */
  const [rebuildProgress, setRebuildProgress] = useState<{ phase: string; ratio: number } | null>(null);
  /** 重建确认框展示的磁盘空间预估；读取失败时为 null。 */
  const [rebuildSpace, setRebuildSpace] = useState<{
    needBytes: number; availableBytes: number; shortfallBytes: number; extraCacheBytes: number; sufficient: boolean; unknown?: boolean
  } | null>(null);
  /** 清理未使用核心的确认框、进行状态与结果提示。 */
  const [confirmCleanupOpen, setConfirmCleanupOpen] = useState(false);
  const [cleanupBusy, setCleanupBusy] = useState(false);
  const [cleanupMessage, setCleanupMessage] = useState<string | null>(null);
  /** 后端尚未支持的字段集合：对应控件禁用并如实提示「尚未支持」。 */
  const unsupported = new Set(unsupportedFields);

  // 滑块上限与刻度按真实物理内存计算，不再写死一个数字。
  const memoryCeilingMb = resolveMemoryCeilingMb(totalMemoryMb);
  const memoryTicks = buildMemoryTicks(memoryCeilingMb);
  // 已存的值可能超出当前上限（换了机器，或之前设得更大）：显示时夹紧，
  // 否则滑块 thumb 会跑到轨道外面。
  // 兜底：上游任何一环给出非有限值（旧快照、脏数据、HMR 混合状态）时，
  // 回落默认值，绝不让 NaN 泄漏到界面。
  const storedMemoryMb = Number.isFinite(localSettings.maxMemoryMb)
    ? localSettings.maxMemoryMb
    : FALLBACK_MAX_MEMORY_MB;
  const memoryValueMb = Math.min(Math.max(storedMemoryMb, MIN_MEMORY_MB), memoryCeilingMb);

  // 后端的真实回显会覆盖本地草稿：例如首次读取到设置库后，主题与下载线路
  // 应当以库里的值为准，而不是停留在初始默认值。
  useEffect(() => {
    setLocalSettings(settings);
  }, [settings]);

  // 只在后端确认写入成功（时间戳变化）后才提示「已自动保存」。
  // 早先用 saving 的 true→false 边沿判定，两次 setState 被 React 合并时
  // 边沿会丢失，导致保存成功却没有任何提示——改用时间戳这种不会被合并的信号。
  useEffect(() => {
    if (lastSavedAt === null) {
      return undefined;
    }
    setSavedBadge(true);
    const timer = setTimeout(() => setSavedBadge(false), 1500);
    return () => clearTimeout(timer);
  }, [lastSavedAt]);

  const handleSave = (updated: LauncherSettings) => {
    setLocalSettings(updated);
    onUpdateSettings(updated);
  };

  // 重建期间订阅后端进度事件；不在重建时不解绑也行，但常驻订阅会为
  // 一个几乎不触发的功能保留回调，因此随 busy 状态订阅与解绑。
  useEffect(() => {
    if (!rebuildBusy) {
      return undefined;
    }
    return subscribeCoreRebuildProgress((progress) => {
      setRebuildProgress({ phase: progress.phase, ratio: progress.progress });
    });
  }, [rebuildBusy]);

  /** 打开确认框：重建会整体替换核心目录，必须先让用户知道代价。 */
  const handleRebuildCore = async () => {
    if (rebuildBusy) return;
    setRebuildSpace(null);
    if (selectedInstanceId) {
      try {
        setRebuildSpace(await instanceService.previewCoreSpace(selectedInstanceId));
      } catch {
        setRebuildSpace(null);
      }
    }
    setConfirmRebuildOpen(true);
  };

  /** 清理未使用核心：只删无人引用、由启动器安装的版本目录。 */
  const confirmCleanupUnusedCore = () => {
    setConfirmCleanupOpen(false);
    void (async () => {
      setCleanupBusy(true);
      setCleanupMessage(null);
      try {
        const report = await instanceService.cleanupUnusedCore();
        const megabytes = (report.freedBytes / (1024 * 1024)).toFixed(1);
        const removed = report.removed ?? [];
        const skipped = report.skipped ?? [];
        if (removed.length === 0) {
          setCleanupMessage(
            skipped.length > 0
              ? `没有可回收的版本（${skipped.length} 个被跳过：仍被引用、正在运行或不是启动器安装的）。`
              : '没有可回收的版本。'
          );
        } else {
          setCleanupMessage(`已回收 ${removed.length} 个版本，释放 ${megabytes} MB。`);
        }
      } catch (cause) {
        setCleanupMessage(errorMessage(cause));
      } finally {
        setCleanupBusy(false);
      }
    })();
  };

  const confirmRebuildCore = () => {
    setConfirmRebuildOpen(false);
    void (async () => {
      setRebuildBusy(true);
      setRebuildMessage(null);
      setRebuildProgress({ phase: '正在准备重建', ratio: 0.01 });
      try {
        const result = await instanceService.rebuildCore();
        const megabytes = (result.bytes / (1024 * 1024)).toFixed(1);
        setRebuildMessage(
          `已重建 ${result.versions} 个版本、${result.files} 个文件（${megabytes} MB）。`
        );
      } catch (cause) {
        setRebuildMessage(errorMessage(cause));
      } finally {
        setRebuildBusy(false);
        // 结束后清掉进度：留着 100% 的条会让人以为还可以再点一次同样的操作。
        setRebuildProgress(null);
      }
    })();
  };

  return (
    <div className="flex-1 overflow-y-auto bg-slate-100 dark:bg-neutral-950 p-6 flex flex-col space-y-6 transition-colors duration-150">
      {/* Header */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 pb-4 border-b border-slate-200 dark:border-neutral-800/80">
        <div>
          <h1 className="text-xl font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
            <span>启动器全局设置</span>
            {savedBadge && (
              <span className="text-xs text-emerald-700 dark:text-emerald-400 font-semibold bg-emerald-500/10 border border-emerald-500/30 px-2 py-0.5 rounded-full animate-in fade-in">
                已自动保存
              </span>
            )}
            {saving && (
              <span className="text-xs text-slate-500 dark:text-neutral-400 font-medium">保存中…</span>
            )}
            {saveError && (
              <span className="text-xs text-rose-600 dark:text-rose-400 font-medium bg-rose-500/10 border border-rose-500/30 px-2 py-0.5 rounded-full">
                保存失败：{saveError}
              </span>
            )}
          </h1>
          <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1">
            仅主题、Java 路径、默认最大内存与下载镜像开关会写入设置库；标注「尚未支持」的控件不会生效也不会保存。
          </p>
          <div className="mt-2 flex flex-wrap items-center gap-1.5 text-[10px]">
            <span className="px-2 py-0.5 rounded-full bg-emerald-500/10 border border-emerald-500/30 text-emerald-700 dark:text-emerald-400 font-semibold">
              来源：global 全局设置（SQLite 持久化，启动时读取）
            </span>
            {unsupportedFields.length > 0 && (
              <span className="px-2 py-0.5 rounded-full bg-amber-500/10 border border-amber-500/30 text-amber-700 dark:text-amber-400 font-semibold">
                temporary / 尚未支持：{unsupportedFields.join('、')}（仅本次会话，不保存）
              </span>
            )}
          </div>
        </div>
      </div>

      <div className="max-w-4xl space-y-6">
        {/* Section: Appearance & Theme (New!) */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center gap-2.5">
            <Palette className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
            <div>
              <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">界面主题外观 (Theme Appearance)</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                支持深色（Dark）与浅色（Light）模式即时无缝切换
              </p>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            {/* Dark Theme Card */}
            <div
              onClick={() => handleSave({ ...localSettings, theme: 'dark' })}
              className={`p-4 rounded-xl border cursor-pointer transition-all flex items-center justify-between ${
                localSettings.theme === 'dark'
                  ? 'bg-neutral-900 text-white border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                  : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700'
              }`}
            >
              <div className="flex items-center gap-3">
                <div className="w-10 h-10 rounded-xl bg-neutral-950 flex items-center justify-center text-amber-400 border border-neutral-800 shadow-inner">
                  <Moon className="w-5 h-5" />
                </div>
                <div>
                  <div className="text-xs font-bold text-slate-900 dark:text-white">深色模式 (Dark Theme)</div>
                  <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5">
                    暗色护眼，体素光影质感，适合长时间沉浸
                  </div>
                </div>
              </div>

              {localSettings.theme === 'dark' && (
                <span className="text-emerald-400 text-xs flex items-center gap-1 font-semibold">
                  <Check className="w-4 h-4" /> 选用
                </span>
              )}
            </div>

            {/* Light Theme Card */}
            <div
              onClick={() => handleSave({ ...localSettings, theme: 'light' })}
              className={`p-4 rounded-xl border cursor-pointer transition-all flex items-center justify-between ${
                localSettings.theme === 'light'
                  ? 'bg-white text-slate-900 border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                  : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700'
              }`}
            >
              <div className="flex items-center gap-3">
                <div className="w-10 h-10 rounded-xl bg-amber-50 dark:bg-neutral-800 flex items-center justify-center text-amber-500 border border-amber-200 dark:border-neutral-700 shadow-inner">
                  <Sun className="w-5 h-5" />
                </div>
                <div>
                  <div className="text-xs font-bold text-slate-900 dark:text-white">浅色模式 (Light Theme)</div>
                  <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5">
                    清爽明亮，高对比度排版，明亮日光下清晰易读
                  </div>
                </div>
              </div>

              {localSettings.theme === 'light' && (
                <span className="text-emerald-600 dark:text-emerald-400 text-xs flex items-center gap-1 font-semibold">
                  <Check className="w-4 h-4" /> 选用
                </span>
              )}
            </div>
          </div>
        </div>

        {/* Section 1: Java Runtime Management */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <Coffee className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
              <div>
                <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java Runtime 独立隔离环境</h2>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  本地存储目录: <code className="text-emerald-600 dark:text-emerald-400 font-mono font-bold">数据根/runtimes/</code>
                </p>
              </div>
            </div>

            <div className="flex items-center gap-2">
              <button
                onClick={() => onOpenFolder('Ninevoxel/javaruntime')}
                className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 text-xs flex items-center gap-1.5 transition-colors cursor-pointer"
              >
                <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
                <span>打开目录</span>
              </button>
              <button
                onClick={onOpenJavaManager}
                className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-colors cursor-pointer shadow-sm"
              >
                <Coffee className="w-3.5 h-3.5" />
                <span>进入 Java 管理中心</span>
              </button>
            </div>
          </div>

          {/* Java List preview */}
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            {javaRuntimes.map((j) => (
              <div
                key={j.id}
                className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 flex items-center justify-between text-xs"
              >
                <div>
                  <div className="flex items-center gap-2">
                    <span className="font-bold text-slate-800 dark:text-neutral-200">{j.vendor}</span>
                    <span className="text-[10px] font-mono bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 px-1.5 rounded font-semibold">
                      Java {j.majorVersion}
                    </span>
                  </div>
                  <div className="text-[10px] text-slate-500 dark:text-neutral-500 font-mono mt-0.5 truncate max-w-[240px]">
                    {j.folderPath ?? (j.isDownloadedByLauncher ? '由启动器安装' : '手动指定')}
                  </div>
                </div>
                <span
                  className={`text-[10px] font-semibold ${
                    j.status === 'ready'
                      ? 'text-emerald-600 dark:text-emerald-400'
                      : j.status === 'downloading'
                        ? 'text-amber-600 dark:text-amber-400'
                        : 'text-red-600 dark:text-red-400'
                  }`}
                >
                  {j.status === 'ready' ? '就绪' : j.status === 'downloading' ? '下载中' : '不可用'}
                </span>
              </div>
            ))}
          </div>

          <div className="flex items-center justify-between pt-2">
            <label className="flex items-center gap-2 text-xs text-slate-700 dark:text-neutral-300 cursor-pointer">
              <input
                type="checkbox"
                checked={localSettings.autoDownloadJava}
                disabled={unsupported.has('autoDownloadJava')}
                onChange={(e) => handleSave({ ...localSettings, autoDownloadJava: e.target.checked })}
                className="accent-emerald-500"
              />
              <span>
                启动游戏时若缺失指定大版本 Java，自动从镜像源静默下载到 javaruntime/
                {unsupported.has('autoDownloadJava') && <em className="ml-2 not-italic text-amber-600 dark:text-amber-400">尚未支持（仅本次会话）</em>}
              </span>
            </label>
          </div>
        </div>

        {/* Section 2: Instance Sandbox Folder */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center justify-between">
            <div className="flex items-center gap-2.5">
              <HardDrive className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
              <div>
                <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">多实例沙盒存储路径</h2>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  每个实例在此目录下拥有专属隔离文件夹，存档、模组、配置相互独立
                </p>
              </div>
            </div>

            <button
              onClick={() => onOpenFolder(localSettings.instancesDirectory)}
              disabled={unsupported.has('instancesDirectory')}
              className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 text-xs flex items-center gap-1.5 transition-colors cursor-pointer"
            >
              <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
              <span>打开 instances 文件夹</span>
            </button>
          </div>

          <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 flex items-center justify-between text-xs">
            <div className="space-y-0.5 font-mono">
              <span className="text-slate-500 dark:text-neutral-400">实例根目录: </span>
              <span className="text-slate-800 dark:text-neutral-200 font-semibold">{localSettings.instancesDirectory}</span>
            </div>
            <span className="text-[11px] text-slate-500 dark:text-neutral-500">
              {unsupported.has('instancesDirectory') ? '尚未支持修改（当前为设计占位）' : '实例独立核心目录'}
            </span>
          </div>

          <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
            <p>
              每个实例默认拥有独立的 core 目录（versions、loaders、libraries、assets、core-index）；
              启动只读取实例自己的核心，数据根下的核心目录仅作为下载缓存。
            </p>
            <p>
              删除实例不会立即释放核心磁盘空间：版本目录会保留到没有实例引用为止，
              可用下方「清理未使用核心」手动回收。
            </p>
          </div>
        </div>

        {/* Section 2.5: Core Rebuild */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center justify-between gap-4">
            <div className="flex items-center gap-2.5">
              <RefreshCw className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
              <div>
                <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">重建游戏核心</h2>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  按已安装清单生成一份干净的核心并原子切换；未登记的残留文件不会进入新核心
                </p>
              </div>
            </div>
            <button
                    onClick={() => { void handleRebuildCore() }}
              disabled={rebuildBusy}
              className="shrink-0 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-60 disabled:cursor-not-allowed text-white text-xs font-semibold transition-colors cursor-pointer"
            >
              {rebuildBusy ? '重建中…' : '重建核心'}
            </button>
          </div>

          <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
            <p>重建前会逐文件校验；发现损坏会先尝试修复，无法修复时要求重新安装对应实例。</p>
            <p>暂存核心与旧核心会短暂同时存在，请确保磁盘至少有一份核心大小的可用空间。</p>
            <p>有游戏正在运行时无法重建；请先退出游戏。</p>
          </div>

          {rebuildBusy && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between text-[11px]">
                <span className="text-slate-600 dark:text-neutral-300">
                  {rebuildProgress?.phase ?? '正在重建…'}
                </span>
                <span className="font-mono text-slate-500 dark:text-neutral-400">
                  {Math.round((rebuildProgress?.ratio ?? 0) * 100)}%
                </span>
              </div>
              {/* 进度条宽度用内联 style：Tailwind 无法按运行时数值生成类名。 */}
              <div className="h-1.5 w-full rounded-full bg-slate-200 dark:bg-neutral-800 overflow-hidden">
                <div
                  className="h-full rounded-full bg-emerald-500 transition-all duration-300"
                  style={{ width: `${Math.round((rebuildProgress?.ratio ?? 0) * 100)}%` }}
                />
              </div>
            </div>
          )}

          {rebuildMessage && (
            <p className="text-[11px] text-slate-600 dark:text-neutral-300">{rebuildMessage}</p>
          )}
        </div>

        {/* Section 2.6: Reclaim unused core */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center justify-between gap-4">
            <div className="flex items-center gap-2.5">
              <Trash2 className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
              <div>
                <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">清理未使用核心</h2>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  删除没有任何实例引用的版本目录（versions / loaders）
                </p>
              </div>
            </div>
            <button
              onClick={() => {
                if (cleanupBusy) return;
                setConfirmCleanupOpen(true);
              }}
              disabled={cleanupBusy}
              className="shrink-0 px-3 py-1.5 rounded-lg bg-slate-700 hover:bg-slate-600 disabled:opacity-60 disabled:cursor-not-allowed text-white text-xs font-semibold transition-colors cursor-pointer"
            >
              {cleanupBusy ? '清理中…' : '清理核心'}
            </button>
          </div>

          <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 space-y-1 text-[11px] text-slate-500 dark:text-neutral-400">
            <p>只删除由启动器安装、且没有任何实例（含回收站）引用的版本；手动放入的版本目录永不自动删除。</p>
            <p>正在运行或仍被引用的版本会被跳过；依赖库与资源不在本次回收范围内。</p>
          </div>

          {cleanupMessage && (
            <p className="text-[11px] text-slate-600 dark:text-neutral-300">{cleanupMessage}</p>
          )}
        </div>

        {/* Section 3: Memory Allocation & GC */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center gap-2.5">
            <Cpu className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
            <div>
              <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">默认内存分配与 JVM 垃圾回收优化</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                {totalMemoryMb && totalMemoryMb > 0
                  ? `本机物理内存总计: ${totalMemoryMb} MB (${(totalMemoryMb / 1024).toFixed(1)} GB)`
                  : '本机物理内存: 未知（按 8 GB 保守上限显示）'}
              </p>
            </div>
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <span className="text-xs text-slate-700 dark:text-neutral-300 font-semibold">全局默认最大分配内存</span>
              <span className="font-mono text-xs font-bold text-emerald-600 dark:text-emerald-400">
                {memoryValueMb} MB ({(memoryValueMb / 1024).toFixed(1)} GB)
              </span>
            </div>

            {/* 拖动过程中只更新本地草稿：range 每移动一格都会触发 onChange，
                若每格都写设置库，拖一次会产生几十次写入。松手或键盘抬起时才落盘。 */}
            <input
              type="range"
              min={MIN_MEMORY_MB}
              max={memoryCeilingMb}
              step="512"
              value={memoryValueMb}
              onChange={(e) => setLocalSettings({ ...localSettings, maxMemoryMb: Number(e.target.value) })}
              onPointerUp={(e) =>
                handleSave({ ...localSettings, maxMemoryMb: Number(e.currentTarget.value) })
              }
              onKeyUp={(e) =>
                handleSave({ ...localSettings, maxMemoryMb: Number(e.currentTarget.value) })
              }
              className="w-full accent-emerald-500 cursor-pointer"
            />

            {/* 刻度按真实数值比例定位；首尾贴边，避免文字被容器裁掉。 */}
            <div className="relative h-4">
              {memoryTicks.map((tick, index) => {
                const ratio = (tick.mb - MIN_MEMORY_MB) / (memoryCeilingMb - MIN_MEMORY_MB);
                const shift =
                  index === 0
                    ? 'translateX(0)'
                    : index === memoryTicks.length - 1
                      ? 'translateX(-100%)'
                      : 'translateX(-50%)';
                return (
                  <span
                    key={tick.mb}
                    className="absolute top-0 text-[10px] text-slate-400 dark:text-neutral-500 font-mono whitespace-nowrap"
                    style={{ left: `${ratio * 100}%`, transform: shift }}
                  >
                    {tick.label}
                  </span>
                );
              })}
            </div>
          </div>

          {/* 最小内存下限：与全局/实例内存配合，低于下限时启动前提升 */}
          <div className="flex flex-wrap items-center justify-between gap-2 pt-2 border-t border-slate-100 dark:border-neutral-800 text-xs">
            <div>
              <span className="text-slate-700 dark:text-neutral-200 font-semibold">最小内存下限（MiB）</span>
              <span className="ml-2 text-[10px] text-slate-500 dark:text-neutral-500">来源：global · 启动时生效</span>
            </div>
            <input
              type="number"
              min={512}
              max={memoryCeilingMb}
              step={512}
              value={Number.isFinite(localSettings.minMemoryMb) ? localSettings.minMemoryMb : 2048}
              disabled={unsupported.has('minMemoryMb')}
              onChange={(e) => setLocalSettings({ ...localSettings, minMemoryMb: Number(e.target.value) })}
              onBlur={(e) => handleSave({ ...localSettings, minMemoryMb: Number(e.currentTarget.value) })}
              className="w-28 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 font-mono text-slate-800 dark:text-neutral-200 disabled:opacity-50"
            />
          </div>

          {/* JVM Presets */}
          <div className="space-y-2 pt-2 border-t border-slate-100 dark:border-neutral-800">
            <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300 block">
              垃圾收集器预设 (GC Preset)
              {unsupported.has('jvmPreset') && <span className="ml-2 font-normal text-amber-600 dark:text-amber-400">尚未支持（仅本次会话）</span>}
            </label>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              {[
                { id: 'aikar' as const, name: "Aikar's Flags", desc: '经典 Minecraft 调优，稳定帧率' },
                { id: 'zgc' as const, name: 'Generational ZGC', desc: 'Java 21 现代化低延迟，停顿 <1ms' },
                { id: 'standard' as const, name: '标准 G1GC', desc: '官方默认回收策略' },
              ].map((preset) => (
                <button
                  key={preset.id}
                  type="button"
                  disabled={unsupported.has('jvmPreset')}
                  onClick={() => handleSave({ ...localSettings, jvmPreset: preset.id })}
                  className={`p-3 rounded-xl border text-left transition-all cursor-pointer ${
                    localSettings.jvmPreset === preset.id
                      ? 'bg-emerald-500/15 border-emerald-500/50 text-emerald-800 dark:text-emerald-300 ring-1 ring-emerald-500/20 font-semibold'
                      : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700 text-slate-700 dark:text-neutral-300'
                  }`}
                >
                  <div className="text-xs font-bold">{preset.name}</div>
                  <div className="text-[10px] text-slate-500 dark:text-neutral-500 mt-1">{preset.desc}</div>
                </button>
              ))}
            </div>
          </div>
        </div>

        {/* Section 4: Download Sources */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center gap-2.5">
            <Globe className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
            <div>
              <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">下载源与网络镜像</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400">选择距离您网络延迟最低的资源同步线路</p>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            {[
              { id: 'bmclapi' as const, name: 'BMCLAPI 智能镜像', speed: '5-15 ms', desc: '中国大陆多线 BGP 节点 (推荐)' },
              { id: 'official' as const, name: 'Mojang 官方源', speed: '120-180 ms', desc: '官方全量资源库，海外直连' },
            ].map((src) => (
              <div
                key={src.id}
                onClick={() => handleSave({ ...localSettings, downloadSource: src.id })}
                className={`p-3.5 rounded-xl border cursor-pointer transition-all ${
                  localSettings.downloadSource === src.id
                    ? 'bg-emerald-500/15 border-emerald-500/50 ring-1 ring-emerald-500/20'
                    : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700'
                }`}
              >
                <div className="flex items-center justify-between">
                  <span className="text-xs font-bold text-slate-800 dark:text-neutral-200">{src.name}</span>
                  <span className="text-[10px] font-mono text-emerald-600 dark:text-emerald-400 font-semibold">{src.speed}</span>
                </div>
                <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-1">{src.desc}</div>
              </div>
            ))}
          </div>
        </div>

        {/* Section 5: Window & Behavior */}
        <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
          <div className="flex items-center gap-2.5">
            <Monitor className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
            <div>
              <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">游戏视窗与启动器行为</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400">控制游戏启动时的分辨率以及启动器后台状态</p>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4 text-xs">
            <label className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
              <input
                type="checkbox"
                checked={localSettings.fullscreen}
                disabled={unsupported.has('fullscreen')}
                onChange={(e) => handleSave({ ...localSettings, fullscreen: e.target.checked })}
                className="accent-emerald-500"
              />
              <span>启动游戏时自动全屏模式运行{unsupported.has('fullscreen') && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}</span>
            </label>

            <label className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
              <input
                type="checkbox"
                checked={localSettings.closeOnLaunch}
                disabled={unsupported.has('closeOnLaunch')}
                onChange={(e) => handleSave({ ...localSettings, closeOnLaunch: e.target.checked })}
                className="accent-emerald-500"
              />
              <span>游戏成功启动后最小化启动器主窗口{unsupported.has('closeOnLaunch') && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}</span>
            </label>

            <div className="sm:col-span-2 flex flex-wrap items-center gap-3 pt-1 text-xs text-slate-700 dark:text-neutral-300">
              <span className="font-semibold">游戏窗口分辨率 <span className="ml-1 font-normal text-[10px] text-slate-500 dark:text-neutral-500">来源：global · 启动时作为 --width/--height</span></span>
              <label className="flex items-center gap-1.5">
                <span className="text-slate-500 dark:text-neutral-400">宽</span>
                <input
                  type="number"
                  min={320}
                  max={7680}
                  value={localSettings.resolutionWidth}
                  disabled={unsupported.has('resolutionWidth')}
                  onChange={(e) => setLocalSettings({ ...localSettings, resolutionWidth: Number(e.target.value) })}
                  onBlur={(e) => handleSave({ ...localSettings, resolutionWidth: Number(e.currentTarget.value) })}
                  className="w-24 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 font-mono disabled:opacity-50"
                />
              </label>
              <label className="flex items-center gap-1.5">
                <span className="text-slate-500 dark:text-neutral-400">高</span>
                <input
                  type="number"
                  min={240}
                  max={4320}
                  value={localSettings.resolutionHeight}
                  disabled={unsupported.has('resolutionHeight')}
                  onChange={(e) => setLocalSettings({ ...localSettings, resolutionHeight: Number(e.target.value) })}
                  onBlur={(e) => handleSave({ ...localSettings, resolutionHeight: Number(e.currentTarget.value) })}
                  className="w-24 px-2 py-1 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 font-mono disabled:opacity-50"
                />
              </label>
            </div>

            <label className="flex items-center gap-2.5 text-slate-700 dark:text-neutral-300 cursor-pointer">
              <input
                type="checkbox"
                checked={localSettings.enableDiscordRPC}
                disabled={unsupported.has('enableDiscordRPC')}
                onChange={(e) => handleSave({ ...localSettings, enableDiscordRPC: e.target.checked })}
                className="accent-emerald-500"
              />
              <span>启用 Discord Rich Presence 状态同步{unsupported.has('enableDiscordRPC') && <em className="ml-1 not-italic text-amber-600 dark:text-amber-400">（尚未支持）</em>}</span>
            </label>
          </div>
        </div>
      </div>

      {confirmRebuildOpen && (
        <ConfirmDialog
          title="重建游戏核心"
          message={`将按当前选中实例的安装清单重建该实例自己的 core 目录，其他实例与共享下载缓存不受影响。过程中请勿退出启动器；该实例有游戏运行时会被拒绝。${
            rebuildSpace
              ? rebuildSpace.unknown
                ? ' 无法读取当前磁盘可用空间，将在开始重建前再次检查。'
                : ` 预计需要 ${(rebuildSpace.needBytes / 1048576).toFixed(1)} MB，当前可用 ${(rebuildSpace.availableBytes / 1048576).toFixed(1)} MB，${rebuildSpace.sufficient ? '空间充足' : `缺少 ${(rebuildSpace.shortfallBytes / 1048576).toFixed(1)} MB`}；独立 core 会在下载缓存之外额外占用约 ${(rebuildSpace.extraCacheBytes / 1048576).toFixed(1)} MB 副本。`
              : ''
          }`}
          confirmLabel="开始重建"
          onConfirm={confirmRebuildCore}
          onCancel={() => setConfirmRebuildOpen(false)}
        />
      )}

      {confirmCleanupOpen && (
        <ConfirmDialog
          title="清理未使用核心"
          message="将删除没有任何实例引用的版本目录，释放磁盘空间。此操作不可撤销，但不会影响仍被引用的实例；正在运行的版本会自动跳过。"
          confirmLabel="开始清理"
          onConfirm={confirmCleanupUnusedCore}
          onCancel={() => setConfirmCleanupOpen(false)}
        />
      )}
    </div>
  );
};

