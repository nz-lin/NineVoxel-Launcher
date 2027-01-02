import defaultHeroImage from '../assets/images/hero-default.jpg';
import React, { useEffect, useRef, useState } from 'react';
import { formatJavaRequirement } from '../utils/javaRequirement';
import {
  Play,
  CheckCircle2,
  AlertCircle,
  FolderOpen,
  Sliders,
  ChevronDown,
  Layers,
  Sparkles,
  Square,
  OctagonX,
  RefreshCw,
  Wrench
} from 'lucide-react';
import { Instance, Account } from '../types/launcher';
import type { LaunchState } from '../types/launch';
import { resolveMemoryDisplay, formatMemoryDisplay } from '../services/memory';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../hooks/useModalEscape';

/** 启动准备过程中的后端状态：这些状态下游戏进程尚未创建。 */
const PREPARING_LAUNCH_STATES: ReadonlySet<LaunchState> = new Set([
  'preparing',
  'resolving_runtime',
  'building_arguments',
  'starting_process',
]);

/** 会占用唯一启动名额的活动状态（后端同时只允许一个活动启动）。 */
const ACTIVE_LAUNCH_STATES: ReadonlySet<LaunchState> = new Set([
  'preparing',
  'resolving_runtime',
  'building_arguments',
  'starting_process',
  'running',
  'stopping',
]);

/** 把后端准备阶段状态映射为可读进度；状态本身已足以让用户知道启动卡在哪一步。 */
export function preparingStageLabel(state: LaunchState, locallyPreparing: boolean): string {
  switch (state) {
    case 'preparing':
      return '正在准备启动…';
    case 'resolving_runtime':
      return '正在检查并补全实例文件…';
    case 'building_arguments':
      return '正在准备 Java 与启动参数…';
    case 'starting_process':
      return '正在启动游戏进程…';
    default:
      return locallyPreparing ? '正在检查启动条件…' : '正在准备启动…';
  }
}

export interface LaunchViewProps {
  currentInstance: Instance;
  allInstances: Instance[];
  currentAccount: Account;
  /**
   * 全局默认最大内存（MB），来自设置快照。
   *
   * 实例跟随全局时 `memoryMb` 为 0；直接显示会得到「内存: 0 MB」，
   * 比不显示更误导，因此需要全局值兜底。
   */
  globalMemoryMb?: number;
  onSelectInstance: (instance: Instance) => void;
  onLaunchGame: () => void;
  /** 安装失败/尚未安装时的直接重试入口；缺省时按钮如实禁用。 */
  onRetryInstall?: (instance: Instance) => void;
  locallyPreparing?: boolean;
  onStopGame: () => void;
  onForceStopGame: () => void;
  /** 后端最近一次启动的原始状态；只有与 launchInstanceId 匹配时才属于当前实例。 */
  launchState: LaunchState;
  /** 最近一次启动所属实例；空字符串表示没有实例归属（兼容旧启动）。 */
  launchInstanceId?: string;
  launchError: string | null;
  onNavigateTab: (tab: any) => void;
  onOpenFolder: (path: string) => void;
  /** 关闭常驻的启动错误提示。 */
  onDismissLaunchError?: () => void;
  /** 打开当前实例的校验与修复入口；缺省时跳到实例页。 */
  onRepairInstance?: (instance: Instance) => void;
  /** 启动页主视觉地址：来自设置中的壁纸选择（内置暗色 / 亮色或自定义图片）。 */
  heroImage?: string;
  /** 主视觉明暗倾向：浅色画面使用浅色遮罩与深色文字，保证可读性。 */
  heroTone?: 'dark' | 'light';
}

export const LaunchView: React.FC<LaunchViewProps> = ({
  currentInstance,
  allInstances,
  currentAccount,
  globalMemoryMb,
  onSelectInstance,
  onLaunchGame,
  onRetryInstall,
  locallyPreparing = false,
  onStopGame,
  onForceStopGame,
  launchState,
  launchInstanceId = '',
  launchError,
  onNavigateTab,
  onOpenFolder,
  onDismissLaunchError,
  onRepairInstance,
  heroImage = defaultHeroImage,
  heroTone = 'dark'
}) => {
  const [selectorOpen, setSelectorOpen] = useState(false);
  const selectorRef = useRef<HTMLDivElement>(null);
  /** 壁纸加载失败时回退到内置暗色主视觉，避免首屏出现破图。 */
  const [heroImageFailed, setHeroImageFailed] = useState(false);
  const heroSource = currentInstance.bannerUrl || heroImage || defaultHeroImage;

  useEffect(() => {
    setHeroImageFailed(false);
  }, [heroSource]);

  const resolvedHeroSource = heroImageFailed ? defaultHeroImage : heroSource;
  // 实例自带 banner 沿用旧版深色遮罩；其余按壁纸实际明暗选择遮罩与文字配色。
  const isLightHero = !currentInstance.bannerUrl && !heroImageFailed && heroTone === 'light';

  // 下拉选择器支持 Esc 与点击外部关闭，避免只能再次点击触发按钮收起。
  useModalEscape(selectorOpen, () => setSelectorOpen(false), ESCAPE_LAYER_PRIORITY.dropdown);

  useEffect(() => {
    if (!selectorOpen) return undefined;
    const handlePointerDown = (event: MouseEvent) => {
      if (selectorRef.current && !selectorRef.current.contains(event.target as Node)) {
        setSelectorOpen(false);
      }
    };
    document.addEventListener('mousedown', handlePointerDown);
    return () => {
      document.removeEventListener('mousedown', handlePointerDown);
    };
  }, [selectorOpen]);

  // 实例跟随全局内存时 memoryMb 为 0，显示全局值并标注来源。
  const memoryDisplay = resolveMemoryDisplay({
    memoryMode: currentInstance.memoryMode,
    memoryMb: currentInstance.memoryMb,
    globalMemoryMb,
  });

  const installState = currentInstance.installationState ?? 'not_installed';
  const isInstalled = installState === 'installed';
  const isInstalling = installState === 'installing';
  const installFailed = installState === 'failed';
  const needsRepair = installState === 'damaged' || installState === 'incomplete';
  const installationPercent = Math.round(Math.max(0, Math.min(1, currentInstance.installationProgress ?? 0)) * 100);
  /** 启动状态只有在属于当前实例时才驱动当前实例的按钮；别的实例的状态不能串台。 */
  const belongsToCurrentInstance = !!launchInstanceId && launchInstanceId === currentInstance.id;
  const isPreparingBackend = belongsToCurrentInstance && PREPARING_LAUNCH_STATES.has(launchState);
  const isLaunching = isPreparingBackend || locallyPreparing;
  const isRunning = belongsToCurrentInstance && launchState === 'running';
  const isStopping = belongsToCurrentInstance && launchState === 'stopping';
  const anotherInstanceActive = !belongsToCurrentInstance && ACTIVE_LAUNCH_STATES.has(launchState);

  /**
   * 主按钮动作：安装状态优先于全局启动状态。
   *
   * 后端只允许一个活动启动，所以别的实例在跑时当前实例不能启动；但已安装且空闲
   * 时一律显示「启动游戏」，不再按上一次退出记录改成「再次启动」。
   */
  const primaryAction: {
    label: string;
    disabled: boolean;
    tone: 'launch' | 'progress' | 'muted' | 'action';
    icon: 'play' | 'spinner' | 'retry' | 'repair';
    onActivate?: () => void;
  } = (() => {
    if (isInstalled) {
      if (isLaunching) {
        return {
          label: preparingStageLabel(isPreparingBackend ? launchState : '', locallyPreparing),
          disabled: true, tone: 'progress', icon: 'spinner',
        };
      }
      if (anotherInstanceActive) {
        return { label: '其他实例运行中', disabled: true, tone: 'muted', icon: 'play' };
      }
      return { label: '启动游戏', disabled: false, tone: 'launch', icon: 'play', onActivate: onLaunchGame };
    }
    if (isInstalling) {
      return { label: `正在安装 ${installationPercent}%`, disabled: true, tone: 'progress', icon: 'spinner' };
    }
    if (installFailed) {
      return {
        label: '安装失败 · 重试安装', disabled: !onRetryInstall, tone: 'action', icon: 'retry',
        onActivate: onRetryInstall ? () => onRetryInstall(currentInstance) : undefined,
      };
    }
    if (needsRepair) {
      return {
        label: '核心异常 · 去修复', disabled: false, tone: 'action', icon: 'repair',
        onActivate: () => {
          if (onRepairInstance) onRepairInstance(currentInstance);
          else onNavigateTab('instances');
        },
      };
    }
    return {
      label: '尚未安装 · 去安装', disabled: !onRetryInstall, tone: 'action', icon: 'retry',
      onActivate: onRetryInstall ? () => onRetryInstall(currentInstance) : undefined,
    };
  })();

  const primaryActionClass = primaryAction.tone === 'progress'
    ? 'bg-amber-600 text-white cursor-wait'
    : primaryAction.tone === 'muted'
      ? 'bg-slate-500/70 text-white cursor-not-allowed'
      : primaryAction.tone === 'action'
        ? 'bg-emerald-500 hover:bg-emerald-400 active:scale-98 text-neutral-950 shadow-emerald-500/25 hover:shadow-emerald-500/40'
        : 'bg-emerald-500 hover:bg-emerald-400 active:scale-98 text-neutral-950 shadow-emerald-500/25 hover:shadow-emerald-500/40';

  /** 使用指引：没有后端公告来源时只展示确定性的帮助文案，不伪造官方公告。 */
  const guideItems = [
    {
      id: 'guide-1',
      title: '选择实例并完成安装',
      category: '快速开始',
      summary: '在上方实例下拉框或下方「快速切换实例」中选择后即可启动；若实例尚未安装游戏资源，请先等待安装完成或进入实例详情查看状态。'
    },
    {
      id: 'guide-2',
      title: '在实例详情管理内容',
      category: '内容管理',
      summary: '模组、光影包与资源包数量来自实例目录扫描；可在模组工坊安装内容，并在内容回收站恢复误删文件。'
    },
    {
      id: 'guide-3',
      title: '运行期间保护实例内容',
      category: '数据安全',
      summary: '游戏运行时无法修改模组、设置或修复文件，请先退出游戏。'
    }
  ];

  // 主视觉上的文字配色随壁纸明暗切换：亮色壁纸使用深色文字与浅色遮罩，暗色壁纸沿用浅色文字。
  const heroSecondaryText = isLightHero ? 'text-slate-700' : 'text-neutral-300';
  const heroPrimaryText = isLightHero ? 'text-slate-900' : 'text-neutral-100';
  const heroTitleText = isLightHero ? 'text-slate-900' : 'text-white';
  const heroAccentText = isLightHero ? 'text-emerald-700' : 'text-emerald-400';
  const heroBodyText = isLightHero ? 'text-slate-700' : 'text-neutral-200';

  return (
    <div className="flex-1 overflow-y-auto bg-slate-100 dark:bg-neutral-950 flex flex-col transition-colors duration-150">
      {/* Hero Banner Area */}
      <div className="relative h-[340px] w-full overflow-hidden shrink-0 select-none">
        {/* Background image with fallback */}
        <img
          src={resolvedHeroSource}
          alt={currentInstance.name}
          referrerPolicy="no-referrer"
          onError={() => setHeroImageFailed(true)}
          className={`w-full h-full object-cover object-center transition-[filter] duration-200 ${
            isLightHero ? 'brightness-[0.98] contrast-[1.02]' : 'brightness-[0.8] contrast-[1.05]'
          }`}
        />

        {/* Gradient Scrim for WCAG AA readability：按主视觉明暗切换浅色 / 深色遮罩 */}
        <div
          className={`absolute inset-0 ${
            isLightHero
              ? 'bg-gradient-to-t from-white/95 via-white/58 to-transparent'
              : 'bg-gradient-to-t from-neutral-950/92 via-neutral-950/62 to-transparent'
          }`}
        />
        <div
          className={`absolute inset-0 ${
            isLightHero
              ? 'bg-gradient-to-r from-white/88 via-white/24 to-transparent'
              : 'bg-gradient-to-r from-slate-950/80 via-transparent to-transparent'
          }`}
        />

        {/* Top Floating Selector Overlay */}
        <div className="absolute top-5 left-8 z-30">
          <div ref={selectorRef} className="relative">
            <button
              type="button"
              aria-haspopup="listbox"
              aria-expanded={selectorOpen}
              onClick={() => setSelectorOpen(!selectorOpen)}
              className="flex items-center gap-2.5 px-3 py-1.5 rounded-lg bg-white/90 dark:bg-neutral-900/80 hover:bg-white dark:hover:bg-neutral-900 border border-slate-200 dark:border-neutral-700/80 backdrop-blur-md text-xs text-slate-800 dark:text-neutral-200 transition-all shadow-md group cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
            >
              <span className="text-base">{currentInstance.icon}</span>
              <span className="font-semibold text-slate-900 dark:text-neutral-100">{currentInstance.name}</span>
              <span className="text-slate-400 dark:text-neutral-400">|</span>
              <span className="text-emerald-600 dark:text-emerald-400 font-mono text-xs uppercase font-bold">{currentInstance.loader}</span>
              <ChevronDown className={`w-3.5 h-3.5 text-slate-400 dark:text-neutral-400 group-hover:text-slate-700 dark:group-hover:text-neutral-200 transition-transform ${selectorOpen ? 'rotate-180' : ''}`} />
            </button>

            {/* Quick Switch Dropdown */}
            {selectorOpen && (
              <div className="absolute top-full left-0 mt-2 w-80 bg-white/95 dark:bg-neutral-900/95 border border-slate-200 dark:border-neutral-700/80 rounded-xl shadow-2xl backdrop-blur-xl p-2 z-50 animate-in fade-in zoom-in-95 duration-150">
                <div className="px-2 py-1.5 text-xs font-semibold text-slate-500 dark:text-neutral-400 uppercase tracking-wider flex items-center justify-between">
                  <span>选择游戏实例</span>
                  <button
                    onClick={() => {
                      setSelectorOpen(false);
                      onNavigateTab('instances');
                    }}
                    className="text-emerald-600 dark:text-emerald-400 hover:underline cursor-pointer"
                  >
                    查看全部 ({allInstances.length})
                  </button>
                </div>
                <div className="space-y-1 mt-1 max-h-60 overflow-y-auto">
                  {allInstances.map((inst) => (
                    <button
                      key={inst.id}
                      onClick={() => {
                        onSelectInstance(inst);
                        setSelectorOpen(false);
                      }}
                      className={`w-full flex items-center gap-2.5 px-2.5 py-2 rounded-lg text-left text-xs transition-colors cursor-pointer ${
                        inst.id === currentInstance.id
                          ? 'bg-emerald-500/15 text-emerald-800 dark:text-emerald-300 font-medium border border-emerald-500/30'
                          : 'text-slate-700 dark:text-neutral-300 hover:bg-slate-100 dark:hover:bg-neutral-800/80 hover:text-slate-900 dark:hover:text-neutral-100'
                      }`}
                    >
                      <span className="text-sm">{inst.icon}</span>
                      <div className="min-w-0 flex-1">
                        <div className="truncate font-medium">{inst.name}</div>
                        <div className="text-xs text-slate-500 dark:text-neutral-400 flex items-center gap-1.5 mt-0.5">
                          <span>{inst.mcVersion}</span>
                          <span>·</span>
                          <span className="capitalize">{inst.loader}</span>
                          <span>·</span>
                          <span>{inst.modsCount} 模组</span>
                        </div>
                      </div>
                      {inst.id === currentInstance.id && (
                        <CheckCircle2 className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400 shrink-0" />
                      )}
                    </button>
                  ))}
                </div>
              </div>
            )}
          </div>
        </div>

        {/* Hero Content Information */}
        <div className="absolute bottom-6 left-8 right-8 flex flex-col md:flex-row md:items-end justify-between gap-6 z-20">
          <div className="space-y-2 max-w-2xl">
            <div className={`flex items-center gap-2 text-xs ${heroSecondaryText}`}>
              <span className={`font-semibold uppercase tracking-wide ${heroAccentText}`}>
                {currentInstance.loader === 'vanilla'
                  ? `原版 VANILLA ${currentInstance.loaderVersion || ''}`.trim()
                  : `${currentInstance.loader.toUpperCase()} LOADER ${currentInstance.loaderVersion}`}
              </span>
              <span>·</span>
              <span className={heroPrimaryText}>MC {currentInstance.mcVersion}</span>
              <span>·</span>
              <span>累计游玩 {Math.floor(currentInstance.playTimeMinutes / 60)}小时{currentInstance.playTimeMinutes % 60}分</span>
            </div>

            <h1 className={`text-2xl md:text-3xl font-extrabold tracking-tight text-balance ${heroTitleText} ${isLightHero ? '' : 'drop-shadow-sm'}`}>
              {currentInstance.name}
            </h1>

            <p className={`text-xs md:text-sm line-clamp-2 leading-relaxed ${heroBodyText} ${isLightHero ? '' : 'drop-shadow-xs'}`}>
              {currentInstance.description}
            </p>

            {/* Micro spec tags */}
            <div className={`flex flex-wrap items-center gap-3 pt-1 text-xs ${heroSecondaryText}`}>
                <span className={`${heroPrimaryText} font-medium`} title="该版本要求的 Java 版本">Java 要求：{formatJavaRequirement(currentInstance.javaVersion)}</span>
              <span>/</span>
              <span className={`${heroPrimaryText} font-medium`}>
                内存：{formatMemoryDisplay(memoryDisplay)}
                {memoryDisplay.followsGlobal && memoryDisplay.known && (
                  <span className={`${heroSecondaryText} font-medium`}>（全局）</span>
                )}
              </span>
              <span>/</span>
                  <span className={`${heroPrimaryText} font-medium`}>共 {currentInstance.modsCount} 个模组</span>
              <span>/</span>
              <button
                onClick={() => onOpenFolder(currentInstance.id)}
                className={`${heroBodyText} ${isLightHero ? 'hover:text-slate-950' : 'hover:text-white'} flex items-center gap-1 transition-colors cursor-pointer underline underline-offset-2`}
              >
                <FolderOpen className={`w-3 h-3 ${heroSecondaryText}`} /> 打开目录
              </button>
            </div>
          </div>

          {/* Primary Launch Action Area */}
          <div className="flex flex-col items-end gap-2 shrink-0">
            {isRunning || isStopping ? (
              <div className="flex items-center gap-2">
                <button
                  onClick={() => onNavigateTab('console')}
                  className="px-5 py-3 rounded-xl bg-slate-900/90 dark:bg-neutral-800 hover:bg-slate-800 dark:hover:bg-neutral-700 text-white font-semibold text-sm transition-all border border-slate-700 dark:border-neutral-700 flex items-center gap-2 shadow-lg cursor-pointer"
                >
                  <Sliders className="w-4 h-4 text-emerald-400" />
                  <span>游戏控制台</span>
                </button>
                <button
                  onClick={onStopGame}
                  disabled={isStopping}
                  className="px-4 py-3 rounded-xl bg-slate-900/90 dark:bg-neutral-800 hover:bg-slate-800 dark:hover:bg-neutral-700 text-white font-semibold text-sm transition-all border border-slate-700 dark:border-neutral-700 flex items-center gap-2 shadow-lg cursor-pointer disabled:cursor-wait disabled:opacity-70"
                  title="请求停止：Minecraft 客户端通常不响应启动器的停止请求；10 秒内未退出将强制结束，未保存数据可能丢失"
                >
                  <Square className="w-4 h-4 fill-white" />
                  <span>{isStopping ? '正在停止…' : '请求停止'}</span>
                </button>
                <button
                  onClick={onForceStopGame}
                  disabled={isStopping}
                  className="px-3 py-3 rounded-xl bg-red-600/90 hover:bg-red-500 text-white font-semibold text-sm transition-all flex items-center gap-2 shadow-lg cursor-pointer disabled:cursor-not-allowed disabled:opacity-40"
                  title="强制结束可能丢失未保存的游戏数据"
                >
                  <OctagonX className="w-4 h-4" />
                  <span>强制结束</span>
                </button>
              </div>
            ) : (
              <button
                onClick={() => primaryAction.onActivate?.()}
                disabled={primaryAction.disabled}
                className={`group relative px-8 py-3.5 rounded-xl font-bold text-sm tracking-wide transition-all shadow-xl flex items-center gap-3 disabled:opacity-80 ${primaryActionClass}`}
              >
                {primaryAction.icon === 'spinner' ? (
                  <div className="w-4 h-4 border-2 border-white border-t-transparent rounded-full animate-spin" />
                ) : primaryAction.icon === 'retry' ? (
                  <RefreshCw className="w-5 h-5" />
                ) : primaryAction.icon === 'repair' ? (
                  <Wrench className="w-5 h-5" />
                ) : (
                  <Play className={`w-5 h-5 group-hover:scale-110 transition-transform ${primaryAction.tone === 'launch' ? 'fill-neutral-950' : ''}`} />
                )}
                <span className="text-base">{primaryAction.label}</span>
              </button>
            )}

            {isRunning && (
              <p className={`max-w-sm text-right text-xs ${heroBodyText}`}>
                游戏进程已启动；若游戏窗口尚未出现，请稍候。
              </p>
            )}

            {anotherInstanceActive && isInstalled && (
              <p className={`max-w-sm text-right text-xs ${heroBodyText}`}>
                另一个实例正在运行或启动中，请先退出后再启动此实例。
              </p>
            )}

            {installFailed && (
              <p
                role="alert"
                className={`max-w-sm text-right text-xs rounded-lg px-2.5 py-1.5 break-words ${
                  isLightHero
                    ? 'text-rose-700 bg-rose-50/95 border border-rose-200'
                    : 'text-rose-200 bg-rose-950/70 border border-rose-800/60'
                }`}
              >
                安装失败{currentInstance.installationError ? `：${currentInstance.installationError}` : '，请重试安装。'}
              </p>
            )}

            {launchError && (
              <div
                role="alert"
                className={`max-w-sm rounded-lg border px-3 py-2 text-left text-xs shadow-lg ${
                  isLightHero
                    ? 'border-rose-200 bg-rose-50/95 text-rose-700'
                    : 'border-rose-700/70 bg-rose-950/85 text-rose-100'
                }`}
              >
                <div className="flex items-start gap-1.5">
                  <AlertCircle className={`mt-0.5 h-3.5 w-3.5 shrink-0 ${isLightHero ? 'text-rose-600' : 'text-rose-300'}`} />
                  <span className="break-words">{launchError}</span>
                </div>
                <div className="mt-2 flex flex-wrap justify-end gap-1.5">
                  <button
                    type="button"
                    onClick={() => onNavigateTab('console')}
                    className={`rounded-md border px-2 py-1 font-medium cursor-pointer ${
                      isLightHero
                        ? 'border-rose-300/60 bg-rose-100/80 text-rose-700 hover:bg-rose-200/80'
                        : 'border-rose-300/30 bg-rose-900/60 text-rose-100 hover:bg-rose-800/70'
                    }`}
                  >
                    查看日志
                  </button>
                  <button
                    type="button"
                    onClick={() => {
                      if (onRepairInstance) onRepairInstance(currentInstance);
                      else onNavigateTab('instances');
                    }}
                    className={`rounded-md border px-2 py-1 font-medium cursor-pointer ${
                      isLightHero
                        ? 'border-rose-300/60 bg-rose-100/80 text-rose-700 hover:bg-rose-200/80'
                        : 'border-rose-300/30 bg-rose-900/60 text-rose-100 hover:bg-rose-800/70'
                    }`}
                  >
                    校验并修复
                  </button>
                  {onDismissLaunchError && (
                    <button
                      type="button"
                      onClick={onDismissLaunchError}
                      className={`rounded-md px-2 py-1 cursor-pointer ${
                        isLightHero
                          ? 'text-rose-600 hover:bg-rose-100/80'
                          : 'text-rose-200 hover:bg-rose-900/70'
                      }`}
                    >
                      关闭
                    </button>
                  )}
                </div>
              </div>
            )}

            {needsRepair && (
              <p
                role="alert"
                className={`max-w-sm text-right text-xs rounded-lg px-2.5 py-1.5 ${
                  isLightHero
                    ? 'text-rose-700 bg-rose-50/95 border border-rose-200'
                    : 'text-rose-200 bg-rose-950/70 border border-rose-800/60'
                }`}
              >
                核心文件{installState === 'incomplete' ? '不完整' : '已损坏'}
                {(currentInstance.verificationProblemCount ?? 0) > 0 ? `（${currentInstance.verificationProblemCount} 个异常）` : ''}。请到实例详情执行「校验并修复」，或重新安装。
              </p>
            )}

            <div
              className={`inline-flex items-center gap-1.5 rounded-md px-2.5 py-1 text-xs shadow-xs backdrop-blur-xs ${
                isLightHero
                  ? 'bg-white/85 text-slate-700 border border-white/70'
                  : 'bg-slate-950/70 text-neutral-200'
              }`}
            >
              <span>登录身份：</span>
              <span className={`font-semibold ${isLightHero ? 'text-slate-900' : 'text-white'}`}>{currentAccount.username}</span>
              <span className={heroSecondaryText}>({currentAccount.type === 'microsoft' ? '微软' : currentAccount.type === 'third_party' ? '第三方账号' : '离线'})</span>
            </div>
          </div>
        </div>
      </div>

      {/* Main Bottom Grid: Quick Launch Bar + News & Tips */}
      <div className="p-8 space-y-6">
        {/* Quick Launch Profiles Bar */}
        <div>
          <div className="flex items-center justify-between mb-3">
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-200 flex items-center gap-2">
              <Layers className="w-4 h-4 text-emerald-600 dark:text-emerald-400" />
              <span>快速切换实例</span>
            </h2>
            <button
              onClick={() => onNavigateTab('instances')}
              className="text-xs text-slate-500 dark:text-neutral-400 hover:text-emerald-600 dark:hover:text-emerald-400 transition-colors cursor-pointer"
            >
              管理全部实例 →
            </button>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-4 gap-3">
            {allInstances.slice(0, 4).map((inst) => {
              const isSelected = inst.id === currentInstance.id;
              return (
                <div
                  key={inst.id}
                  role="button"
                  tabIndex={0}
                  aria-pressed={isSelected}
                  onClick={() => onSelectInstance(inst)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault();
                      onSelectInstance(inst);
                    }
                  }}
                  className={`p-3.5 rounded-xl border transition-all cursor-pointer text-left flex flex-col justify-between focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
                    isSelected
                      ? 'bg-white dark:bg-neutral-900 border-emerald-500/60 shadow-md shadow-emerald-500/10'
                      : 'bg-white/80 dark:bg-neutral-900/40 hover:bg-white dark:hover:bg-neutral-900/80 border-slate-200 dark:border-neutral-800/80 hover:border-slate-300 dark:hover:border-neutral-700 shadow-xs'
                  }`}
                >
                  <div className="flex items-start justify-between gap-2">
                    <span className="text-xl">{inst.icon}</span>
                    <span className="text-[11px] font-mono uppercase bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400 px-1.5 py-0.5 rounded font-medium">
                      {inst.loader}
                    </span>
                  </div>

                  <div className="mt-3">
                    <div className="text-xs font-semibold text-slate-900 dark:text-neutral-200 truncate">{inst.name}</div>
                    <div className="text-xs text-slate-500 dark:text-neutral-400 mt-0.5">
                      MC {inst.mcVersion} · {inst.modsCount} 模组
                    </div>
                  </div>

                  <div className="mt-3 pt-2 border-t border-slate-100 dark:border-neutral-800/60 flex items-center justify-between text-[11px] text-slate-500 dark:text-neutral-400">
                    <span>上次游玩: {inst.lastPlayed}</span>
                    {isSelected && (
                      <span className="text-emerald-600 dark:text-emerald-400 font-semibold">当前选用</span>
                    )}
                  </div>
                </div>
              );
            })}
          </div>
        </div>

        {/* Lower Split: Community News & Performance Tips */}
        <div className="grid grid-cols-1 lg:grid-cols-3 gap-6 pt-2">
          {/* News Feed */}
          <div className="lg:col-span-2 space-y-3">
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-200 flex items-center gap-2">
              <Sparkles className="w-4 h-4 text-emerald-600 dark:text-emerald-400" />
              <span>使用指引</span>
            </h2>

            <div className="space-y-2.5">
              {guideItems.map((guide) => (
                <div
                  key={guide.id}
                  className="p-3.5 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800/70 hover:border-slate-300 dark:hover:border-neutral-700 transition-colors flex items-start justify-between gap-4 shadow-xs"
                >
                  <div className="space-y-1">
                    <div className="flex items-center gap-2 text-xs">
                      <span className="text-emerald-600 dark:text-emerald-400 font-medium">{guide.category}</span>
                    </div>
                    <h3 className="text-xs font-semibold text-slate-900 dark:text-neutral-200">
                      {guide.title}
                    </h3>
                    <p className="text-xs text-slate-600 dark:text-neutral-400 leading-relaxed">
                      {guide.summary}
                    </p>
                  </div>
                </div>
              ))}
            </div>
          </div>

          {/* Quick Launcher Health & Optimization Tips */}
          <div className="space-y-3">
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-200">运行环境建议</h2>

            <div className="p-4 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800/70 space-y-3 text-xs shadow-xs">
              <div className="flex items-start gap-2.5">
                <CheckCircle2 className="w-4 h-4 text-emerald-600 dark:text-emerald-400 shrink-0 mt-0.5" />
                <div>
                  <div className="font-semibold text-slate-900 dark:text-neutral-200">内存与 Java 设置</div>
                  <div className="text-xs text-slate-600 dark:text-neutral-400 mt-0.5">
                    全局默认内存与 Java 设置会保存并在启动时生效，实例可在详情页单独覆盖。
                  </div>
                </div>
              </div>

              <div className="h-px bg-slate-100 dark:bg-neutral-800/60" />

              <div className="flex items-start gap-2.5">
                <AlertCircle className="w-4 h-4 text-amber-500 dark:text-amber-400 shrink-0 mt-0.5" />
                <div>
                  <div className="font-semibold text-slate-900 dark:text-neutral-200">光影包兼容性</div>
                  <div className="text-xs text-slate-600 dark:text-neutral-400 mt-0.5">
                    光影效果取决于游戏版本、加载器与显卡驱动，请安装后进入游戏验证。
                  </div>
                </div>
              </div>

              <button
                onClick={() => onNavigateTab('settings')}
                className="w-full mt-2 py-2 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700/80 text-slate-800 dark:text-neutral-200 text-xs font-semibold transition-colors text-center cursor-pointer"
              >
                打开全局设置
              </button>
            </div>
          </div>
        </div>
      </div>
    </div>
  );
};
