import { errorMessage } from '../services/errors'
import React, { useEffect, useRef, useState } from 'react';
import {
  AlertTriangle,
  Check,
  Download,
  ExternalLink,
  Package,
  Palette,
  RefreshCw,
  Search,
  Sun,
  X,
} from 'lucide-react';
import type { Instance } from '../types/launcher';
import type { ContentKind, ContentTask, DependencyPlan, ProjectHit } from '../types/content';
import {
  planInstall,
  retryContentTask,
  searchProjects,
  startInstallTask,
} from '../services/content';
import { useContentTasks } from '../hooks/useContentTasks';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../hooks/useModalEscape';
import { openExternalUrl } from '../services/window';
import { AppSelect } from './AppSelect';
import { loaderDisplayName } from '../types/loader';
import { ContentTaskPanel } from './ContentTaskPanel';

export interface ModsHubViewProps {
  /** 进入工坊时的初始目标实例（通常是全局当前实例或发起跳转的详情实例）。 */
  currentInstance: Instance;
  /** 可安装的目标实例列表；传入后允许在工坊内直接切换目标，不改动启动实例。 */
  instances?: Instance[];
  /** 从实例详情的内容页签进入时预选的类别。 */
  initialKind?: ContentKind;
}

/** 每页从 Modrinth 拉取的项目数量。 */
const PAGE_SIZE = 18;

/** 项目类别页签。 */
const KIND_TABS: Array<{ id: ContentKind; label: string; hint: string; icon: React.ComponentType<{ className?: string }> }> = [
  { id: 'mod', label: '模组', hint: 'Mod', icon: Package },
  { id: 'shader', label: '光影包', hint: 'Shader', icon: Sun },
  { id: 'resourcepack', label: '资源材质包', hint: 'Resource Pack', icon: Palette },
];

/** 各类别下由 Modrinth 分类标签驱动的筛选项。 */
const CATEGORY_OPTIONS: Record<ContentKind, Array<{ id: string; label: string }>> = {
  mod: [
    { id: 'all', label: '全部模组' },
    { id: 'optimization', label: '性能优化' },
    { id: 'technology', label: '科技机械' },
    { id: 'magic', label: '魔法' },
    { id: 'adventure', label: '冒险探索' },
    { id: 'utility', label: '实用工具' },
    { id: 'library', label: '前置库' },
    { id: 'worldgen', label: '世界生成' },
  ],
  shader: [
    { id: 'all', label: '全部光影' },
    { id: 'atmosphere', label: '氛围' },
    { id: 'bloom', label: '辉光' },
    { id: 'colored-lighting', label: '彩色照明' },
    { id: 'fantasy', label: '奇幻' },
    { id: 'realistic', label: '写实' },
  ],
  resourcepack: [
    { id: 'all', label: '全部材质' },
    { id: '16x', label: '16x' },
    { id: '32x', label: '32x' },
    { id: '64x', label: '64x' },
    { id: '128x', label: '128x' },
    { id: 'realistic', label: '写实' },
    { id: 'themed', label: '主题' },
    { id: 'vanilla-like', label: '原版风' },
  ],
};

const SORT_OPTIONS = [
  { id: '', label: '智能排序' },
  { id: 'downloads', label: '下载量' },
  { id: 'follows', label: '关注量' },
  { id: 'newest', label: '最新发布' },
  { id: 'updated', label: '最近更新' },
];

const KIND_NOUN: Record<ContentKind, string> = {
  mod: '模组',
  shader: '光影包',
  resourcepack: '资源材质包',
};

const KIND_PLACEHOLDER: Record<ContentKind, string> = {
  mod: '搜索模组名称、关键词或作者（如 Sodium、Fabric API、机械动力）...',
  shader: '搜索光影包（如 Complementary、BSL、Photon）...',
  resourcepack: '搜索资源材质包（如 Fresh Animations、Stay True）...',
};

/** 把下载量/关注量转成紧凑中文数字，避免卡片出现十几位长数字。 */
function formatCompact(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return '0';
  if (value >= 100_000_000) return `${(value / 100_000_000).toFixed(1)}亿`;
  if (value >= 10_000) return `${(value / 10_000).toFixed(value >= 1_000_000 ? 0 : 1)}万`;
  return value.toLocaleString('zh-CN');
}

/** 项目图标：加载失败或缺失时退回类别图标，不让裂图破坏卡片。 */
const ProjectIcon: React.FC<{ hit: ProjectHit; kind: ContentKind }> = ({ hit, kind }) => {
  const [failed, setFailed] = useState(false);
  useEffect(() => setFailed(false), [hit.iconUrl]);
  const fallback = kind === 'mod' ? '🧩' : kind === 'shader' ? '🌅' : '🎨';
  return (
    <div className="w-11 h-11 rounded-xl bg-slate-100 dark:bg-neutral-800 border border-slate-200 dark:border-neutral-700 flex items-center justify-center overflow-hidden shrink-0 shadow-inner">
      {hit.iconUrl && !failed ? (
        <img
          src={hit.iconUrl}
          alt=""
          loading="lazy"
          className="w-full h-full object-cover"
          onError={() => setFailed(true)}
        />
      ) : (
        <span className="text-xl" aria-hidden="true">{fallback}</span>
      )}
    </div>
  );
};

/**
 * 模组工坊：直接查询 Modrinth 官方目录并按当前实例的版本与加载器筛选。
 *
 * 安装会调用后端真实下载：先解析 required 依赖，全部文件完成 SHA-512 与大小
 * 校验后才写入实例；界面不使用任何本地模拟项目。
 */
interface InstallPreviewState {
  hit: ProjectHit;
  plan: DependencyPlan | null;
  loading: boolean;
  confirming: boolean;
  error: string | null;
}

/** 模组工坊：直接查询 Modrinth 官方目录并按当前实例的版本与加载器筛选。
 * 安装前先调用 planInstall 展示依赖计划，确认后再创建后台任务。 */
export const ModsHubView: React.FC<ModsHubViewProps> = ({ currentInstance, instances, initialKind }) => {
  const [kind, setKind] = useState<ContentKind>(initialKind ?? 'mod');
  const [search, setSearch] = useState('');
  const [category, setCategory] = useState('all');
  const [sort, setSort] = useState('');
  const [refreshKey, setRefreshKey] = useState(0);
  const [hits, setHits] = useState<ProjectHit[]>([]);
  const [totalHits, setTotalHits] = useState(0);
  const [searching, setSearching] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [installingIds, setInstallingIds] = useState<string[]>([]);
  const [notice, setNotice] = useState<{ type: 'success' | 'error'; text: string } | null>(null);
  /** 工坊内独立选择的安装目标；切换它不会改动首页启动用的当前实例。 */
  const [selectedTargetId, setSelectedTargetId] = useState(currentInstance.id);
  const targetOptions = instances && instances.length > 0 ? instances : [currentInstance];
  const targetInstance = targetOptions.find((item) => item.id === selectedTargetId) ?? currentInstance;
  /** 外部入口（如从某实例详情进入或点击侧栏重置目标）改变初始目标时同步选择器。 */
  useEffect(() => {
    setSelectedTargetId(currentInstance.id);
  }, [currentInstance.id]);
  const [installPreview, setInstallPreview] = useState<InstallPreviewState | null>(null);

  useModalEscape(Boolean(installPreview) && !installPreview?.confirming, () => setInstallPreview(null), ESCAPE_LAYER_PRIORITY.modal);
  /** 搜索条件版本号：切换实例/类别/搜索词后，旧请求的结果一律丢弃。 */
  const searchTokenRef = useRef(0);
  /** 当前实例的内容安装任务：事件驱动更新，活动期间低频补偿轮询。 */
  const { tasks, followTask, cancelTask } = useContentTasks(targetInstance.id);

  useEffect(() => {
    if (!initialKind) return;
    setKind(initialKind);
    setCategory('all');
  }, [initialKind]);

  useEffect(() => {
    let active = true;
    const token = ++searchTokenRef.current;
    setSearching(true);
    setError(null);
    setNotice((current) => (current?.type === 'error' ? null : current));
    setHits([]);
    setTotalHits(0);
    setLoadingMore(false);
    const timer = window.setTimeout(() => {
      void (async () => {
        try {
          const result = await searchProjects({
            instanceId: targetInstance.id,
            kind,
            query: search.trim(),
            category,
            sort,
            limit: PAGE_SIZE,
            offset: 0,
          });
          if (!active || searchTokenRef.current !== token) return;
          setHits(result.hits);
          setTotalHits(result.totalHits);
        } catch (cause) {
          if (!active) return;
          setError(errorMessage(cause));
          setHits([]);
          setTotalHits(0);
        } finally {
          if (active) setSearching(false);
        }
      })();
    }, search.trim() ? 380 : 0);
    return () => {
      active = false;
      window.clearTimeout(timer);
    };
  }, [targetInstance.id, kind, search, category, sort, refreshKey]);

  useEffect(() => {
    if (!notice || notice.type !== 'success') return;
    const timer = window.setTimeout(() => setNotice((current) => (current === notice ? null : current)), 5200);
    return () => window.clearTimeout(timer);
  }, [notice]);

  const selectKind = (next: ContentKind) => {
    if (next === kind) return;
    setKind(next);
    setCategory('all');
    setNotice(null);
  };

  const loadMore = async () => {
    if (loadingMore || searching || hits.length >= totalHits) return;
    // 记录发起时的搜索版本：返回时若实例或筛选条件已变化，结果直接丢弃，避免串列表。
    const token = searchTokenRef.current;
    setLoadingMore(true);
    setError(null);
    try {
      const result = await searchProjects({
        instanceId: targetInstance.id,
        kind,
        query: search.trim(),
        category,
        sort,
        limit: PAGE_SIZE,
        offset: hits.length,
      });
      if (searchTokenRef.current !== token) return;
      // 追加时按 projectId 去重，避免上游分页边界出现重复项目。
      setHits((previous) => {
        const seen = new Set(previous.map((item) => item.projectId));
        return [...previous, ...result.hits.filter((item) => !seen.has(item.projectId))];
      });
      setTotalHits(result.totalHits);
    } catch (cause) {
      if (searchTokenRef.current !== token) return;
      setError(errorMessage(cause));
    } finally {
      if (searchTokenRef.current === token) setLoadingMore(false);
    }
  };

  /** 点击卡片「安装」先弹出依赖计划预览，不立即下载。 */
  const openInstallPreview = async (hit: ProjectHit) => {
    if (installingIds.includes(hit.projectId) || hit.installed || !hit.compatible) return;
    setNotice(null);
    setInstallPreview({ hit, plan: null, loading: true, confirming: false, error: null });
    try {
      const plan = await planInstall({
        instanceId: targetInstance.id,
        kind,
        projectId: hit.projectId,
      });
      setInstallPreview((current) =>
        current && current.hit.projectId === hit.projectId ? { ...current, plan, loading: false } : current,
      );
    } catch (cause) {
      setInstallPreview((current) =>
        current && current.hit.projectId === hit.projectId
          ? { ...current, loading: false, error: errorMessage(cause) }
          : current,
      );
    }
  };

  /** 用户确认依赖计划后才创建后台安装任务；关闭弹窗以便看到页面上的任务进度。 */
  const confirmInstallPreview = () => {
    const current = installPreview;
    if (!current || current.loading || current.error || !current.plan || current.confirming) return;
    setInstallPreview(null);
    void runInstall(current.hit);
  };

  const runInstall = async (hit: ProjectHit) => {
    if (installingIds.includes(hit.projectId) || hit.installed || !hit.compatible) return;
    setInstallingIds((previous) => [...previous, hit.projectId]);
    setNotice(null);
    try {
      const started = await startInstallTask({
        instanceId: targetInstance.id,
        kind,
        projectId: hit.projectId,
      });
      const finished = await followTask(started);
      if (finished.status === 'cancelled') {
        setNotice({ type: 'error', text: `已取消安装 ${hit.title}。` });
        return;
      }
      if (finished.status !== 'success') {
        throw new Error(finished.error || '安装失败');
      }
      const result = finished.result ?? { files: [], message: '安装完成' };
      const installedProjectIds = new Set(result.files.map((file) => file.projectId));
      installedProjectIds.add(hit.projectId);
      setHits((previous) =>
        previous.map((item) =>
          installedProjectIds.has(item.projectId) ? { ...item, installed: true } : item,
        ),
      );
      const dependencyCount = result.files.filter((file) => file.required).length;
      const message = result.files.length === 0
        ? result.message
        : `已安装 ${hit.title}${dependencyCount > 0 ? `，并自动安装 ${dependencyCount} 个必需依赖` : ''}`;
      setNotice({ type: 'success', text: `${message}。可在实例详情的「${kind === 'mod' ? '模组管理' : kind === 'shader' ? '光影包' : '资源材质包'}」页签查看。` });
      setRefreshKey((value) => value + 1);
    } catch (cause) {
      setNotice({ type: 'error', text: `安装 ${hit.title} 失败：${errorMessage(cause)}` });
    } finally {
      setInstallingIds((previous) => previous.filter((id) => id !== hit.projectId));
    }
  };

  /** 重试失败或已取消的任务。 */
  const handleRetryTask = async (task: ContentTask) => {
    setNotice(null);
    setInstallingIds((previous) => (previous.includes(task.projectId) ? previous : [...previous, task.projectId]));
    try {
      const restarted = await retryContentTask(task.taskId);
      const finished = await followTask(restarted);
      if (finished.status === 'success') {
        setNotice({ type: 'success', text: finished.result?.message ?? '安装完成。' });
        setRefreshKey((value) => value + 1);
      } else if (finished.status === 'cancelled') {
        setNotice({ type: 'error', text: '任务已取消。' });
      } else {
        setNotice({ type: 'error', text: `重试失败：${finished.error || '安装失败'}` });
      }
    } catch (cause) {
      setNotice({ type: 'error', text: `重试失败：${errorMessage(cause)}` });
    } finally {
      setInstallingIds((previous) => previous.filter((id) => id !== task.projectId));
    }
  };

  /** 取消运行中或排队中的任务。 */
  const handleCancelTask = async (task: ContentTask) => {
    try {
      const updated = await cancelTask(task.taskId);
      if (!updated) {
        setNotice({ type: 'error', text: '取消失败：无法读取任务状态，请稍后重试。' });
        return;
      }
      // 取消请求已送达后端；最终状态由事件/followTask 确认，不在这里提前标记结束。
    } catch (cause) {
      setNotice({ type: 'error', text: `取消失败：${errorMessage(cause)}` });
    }
  };

  const categories = CATEGORY_OPTIONS[kind];
  const activeTab = KIND_TABS.find((item) => item.id === kind) ?? KIND_TABS[0];

  return (
    <div className="flex-1 overflow-y-auto bg-slate-100 dark:bg-neutral-950 p-6 flex flex-col space-y-5 transition-colors duration-150">
      {/* Header and kind switcher */}
      <div className="flex flex-col xl:flex-row xl:items-center justify-between gap-4 pb-4 border-b border-slate-200 dark:border-neutral-700/80">
        <div>
          <h1 className="text-xl font-bold text-slate-900 dark:text-neutral-100">模组工坊 (Mod Hub)</h1>
          <div className="mt-2.5 flex flex-wrap items-center gap-2.5">
            <span className="text-xs font-semibold text-slate-600 dark:text-neutral-400">安装目标实例</span>
            <div className="w-72 max-w-full">
              <AppSelect
                ariaLabel="选择安装目标实例"
                value={targetInstance.id}
                onChange={setSelectedTargetId}
                options={targetOptions.map((item) => ({
                  value: item.id,
                  label: `${item.name} · MC ${item.mcVersion} · ${item.loader.toUpperCase()}`,
                }))}
              />
            </div>
            {/* 下拉按钮文案过长时会截断，单独常驻展示版本与加载器避免误装。 */}
            <div className="flex items-center gap-1.5 text-xs shrink-0" aria-label="目标实例兼容信息">
              <span className="px-2 py-1 rounded-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 font-mono font-semibold text-slate-700 dark:text-neutral-200">MC {targetInstance.mcVersion}</span>
              <span className="px-2 py-1 rounded-md bg-emerald-500/10 border border-emerald-500/30 font-semibold text-emerald-700 dark:text-emerald-300 uppercase">{loaderDisplayName(targetInstance.loader)}</span>
            </div>
            <span className="text-xs text-slate-500 dark:text-neutral-400">仅切换内容安装目标，不改变首页启动的实例</span>
          </div>
          <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1.5 flex items-center gap-1.5 flex-wrap">
            <span className="inline-flex items-center gap-1 font-semibold text-emerald-700 dark:text-emerald-400">
              <span className="w-1.5 h-1.5 rounded-full bg-emerald-500" /> Modrinth 官方数据
            </span>
            <span>· 按目标实例版本与加载器筛选 · 安装前预览依赖 · 下载后校验文件完整性</span>
          </p>
        </div>

        {/* Content kind tabs */}
        <div className="flex items-center gap-1.5 p-1 bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-xl shadow-xs shrink-0">
          {KIND_TABS.map((tab) => {
            const Icon = tab.icon;
            const selected = tab.id === kind;
            return (
              <button
                key={tab.id}
                type="button"
                onClick={() => selectKind(tab.id)}
                aria-pressed={selected}
                className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer flex items-center gap-1.5 ${
                  selected
                    ? 'bg-emerald-500/20 text-emerald-800 dark:text-emerald-300 font-bold'
                    : 'text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-200'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                <span>{tab.label}</span>
                <span className="text-[11px] font-mono opacity-60 hidden sm:inline">{tab.hint}</span>
              </button>
            );
          })}
        </div>
      </div>

      {kind === 'mod' && targetInstance.loader === 'vanilla' && (
        <div className="flex items-start gap-2.5 p-3.5 rounded-xl bg-amber-500/10 border border-amber-500/30 text-xs text-amber-800 dark:text-amber-300">
          <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" />
          <div>
            <p className="font-bold">目标实例是原版，无法直接安装模组</p>
            <p className="text-xs mt-0.5 opacity-90">
              仍可浏览下方兼容 {targetInstance.mcVersion} 的 Modrinth 模组；安装前请先到「版本实例 → 管理版本配置 → 加载器」为「{targetInstance.name}」安装 Fabric、Quilt、Forge 或 NeoForge。
            </p>
          </div>
        </div>
      )}
      {/* 内容安装任务面板：真实进度、取消与重试 */}
      <ContentTaskPanel tasks={tasks} onCancel={(task) => { void handleCancelTask(task) }} onRetry={(task) => { void handleRetryTask(task) }} />

      {/* Search, sort and categories */}
      <div className="flex flex-col gap-3">
        <div className="flex flex-col lg:flex-row lg:items-center gap-3">
          <div className="relative flex-1 max-w-xl">
            <Search className="w-4 h-4 text-slate-400 dark:text-neutral-400 absolute left-3 top-1/2 -translate-y-1/2" />
            <input
              type="search"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder={KIND_PLACEHOLDER[kind]}
              aria-label={`搜索${KIND_NOUN[kind]}`}
              className="w-full pl-9 pr-4 py-2 bg-white dark:bg-neutral-900/80 border border-slate-200 dark:border-neutral-700 rounded-lg text-xs text-slate-900 dark:text-neutral-200 placeholder-slate-400 dark:placeholder-neutral-500 focus:outline-none focus:border-emerald-500 transition-colors shadow-xs"
            />
          </div>
          <div className="flex items-center gap-2">
            <AppSelect
              size="sm"
              value={sort}
              onChange={setSort}
              ariaLabel="排序方式"
              options={SORT_OPTIONS.map((option) => ({ value: option.id, label: option.label }))}
              className="w-32 shrink-0"
            />
            <button
              type="button"
              onClick={() => setRefreshKey((value) => value + 1)}
              disabled={searching}
              title="重新向 Modrinth 查询"
              aria-label="刷新搜索结果"
              className="p-2 rounded-lg bg-white dark:bg-neutral-900/80 border border-slate-200 dark:border-neutral-700 text-slate-600 dark:text-neutral-400 hover:text-emerald-600 dark:hover:text-emerald-400 disabled:opacity-40 transition-colors cursor-pointer"
            >
              <RefreshCw className={`w-3.5 h-3.5 ${searching ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>
        <div className="flex items-center justify-between gap-3 flex-wrap">
          <div className="flex items-center gap-1.5 flex-wrap" role="group" aria-label="分类筛选">
            {categories.map((option) => (
              <button
                key={option.id}
                type="button"
                onClick={() => setCategory(option.id)}
                aria-pressed={category === option.id}
                className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer ${
                  category === option.id
                    ? 'bg-slate-200 dark:bg-neutral-800 text-slate-900 dark:text-neutral-100 font-bold border border-slate-300 dark:border-neutral-700'
                    : 'text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-200 hover:bg-slate-200/60 dark:hover:bg-neutral-900/60 border border-transparent'
                }`}
              >
                {option.label}
              </button>
            ))}
          </div>
          <span className="text-xs text-slate-500 dark:text-neutral-400">
            {searching ? `正在查询 Modrinth 的${KIND_NOUN[kind]}…` : `共 ${formatCompact(totalHits)} 个匹配结果 · 当前为${activeTab.label}`}
          </span>
        </div>
      </div>

      {notice && (
        <div
          role={notice.type === 'error' ? 'alert' : 'status'}
          className={`flex items-start gap-2 p-3 rounded-xl border text-xs ${
            notice.type === 'error'
              ? 'bg-rose-500/10 border-rose-500/30 text-rose-700 dark:text-rose-300'
              : 'bg-emerald-500/10 border-emerald-500/30 text-emerald-800 dark:text-emerald-300'
          }`}
        >
          {notice.type === 'error' ? <AlertTriangle className="w-4 h-4 shrink-0" /> : <Check className="w-4 h-4 shrink-0" />}
          <span>{notice.text}</span>
        </div>
      )}

      {error && (
        <div role="alert" className="flex items-center justify-between gap-3 p-4 rounded-xl bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300">
          <div className="flex items-start gap-2">
            <AlertTriangle className="w-4 h-4 shrink-0 mt-0.5" />
            <div>
              <p className="font-bold">查询 Modrinth 失败</p>
              <p className="mt-0.5">{error}</p>
            </div>
          </div>
          <button
            type="button"
            onClick={() => setRefreshKey((value) => value + 1)}
            className="px-3 py-1.5 rounded-lg bg-white dark:bg-neutral-900 border border-rose-500/30 hover:border-rose-500/60 font-bold shrink-0 cursor-pointer"
          >
            重试
          </button>
        </div>
      )}

      {/* Results grid */}
      {searching && hits.length === 0 ? (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4" aria-label="正在加载搜索结果">
          {Array.from({ length: 6 }).map((_, index) => (
            <div key={index} className="p-4 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 animate-pulse h-48">
              <div className="flex items-center gap-3">
                <div className="w-11 h-11 rounded-xl bg-slate-200 dark:bg-neutral-800" />
                <div className="flex-1 space-y-2">
                  <div className="h-3 bg-slate-200 dark:bg-neutral-800 rounded w-2/3" />
                  <div className="h-2.5 bg-slate-100 dark:bg-neutral-800/70 rounded w-1/2" />
                </div>
              </div>
              <div className="mt-4 space-y-2">
                <div className="h-2.5 bg-slate-100 dark:bg-neutral-800/70 rounded" />
                <div className="h-2.5 bg-slate-100 dark:bg-neutral-800/70 rounded w-4/5" />
              </div>
              <div className="mt-6 h-7 bg-slate-100 dark:bg-neutral-800/70 rounded-lg w-28" />
            </div>
          ))}
        </div>
      ) : hits.length > 0 ? (
        <>
          <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
            {hits.map((hit) => {
              const installing = installingIds.includes(hit.projectId);
              const categoriesShown = hit.categories.filter((tag) => tag !== 'fabric' && tag !== 'forge' && tag !== 'neoforge' && tag !== 'quilt').slice(0, 3);
              return (
                <article
                  key={hit.projectId}
                  className="p-4 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-700 transition-all flex flex-col justify-between group shadow-xs hover:shadow-sm"
                >
                  <div>
                    <div className="flex items-start justify-between gap-3">
                      <div className="flex items-center gap-3 min-w-0">
                        <ProjectIcon hit={hit} kind={kind} />
                        <div className="min-w-0">
                          <h3 className="text-xs font-bold text-slate-900 dark:text-neutral-100 truncate group-hover:text-emerald-600 dark:group-hover:text-emerald-400 transition-colors" title={hit.title}>
                            {hit.title}
                          </h3>
                          <div className="text-xs text-slate-500 dark:text-neutral-400 flex items-center gap-1.5 mt-0.5 min-w-0">
                            <span className="truncate">作者: {hit.author || '未知'}</span>
                            <span>·</span>
                            <span className="capitalize text-slate-500 dark:text-neutral-400 font-mono text-[11px]">Modrinth</span>
                          </div>
                        </div>
                      </div>
                      <button
                        type="button"
                        onClick={() => {
                          // 不能依赖 <a target="_blank">：macOS WKWebView 默认拦截新窗口导航，统一走系统浏览器打开。
                          void openExternalUrl(`https://modrinth.com/${kind}/${hit.slug}`);
                        }}
                        aria-label={`在浏览器打开 ${hit.title} 的 Modrinth 项目页`}
                        title="在浏览器打开 Modrinth 项目页"
                        className="p-1.5 rounded-lg text-slate-400 dark:text-neutral-400 hover:text-emerald-600 dark:hover:text-emerald-400 hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors shrink-0"
                      >
                        <ExternalLink className="w-3.5 h-3.5" />
                      </button>
                    </div>

                    <p className="text-xs text-slate-600 dark:text-neutral-400 mt-3 line-clamp-2 leading-relaxed min-h-[2.5rem]" title={hit.description}>
                      {hit.description || '该项目暂无简介。'}
                    </p>

                    <div className="mt-3 flex flex-wrap items-center gap-1.5 text-[11px]">
                      <span className="bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400 px-1.5 py-0.5 rounded font-mono">
                        下载量: {formatCompact(hit.downloads)}
                      </span>
                      <span className="bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400 px-1.5 py-0.5 rounded font-mono">
                        关注: {formatCompact(hit.follows)}
                      </span>
                      {hit.compatible ? (
                        <span className="px-1.5 py-0.5 rounded font-mono font-medium bg-emerald-500/10 text-emerald-700 dark:text-emerald-400">
                          适配 MC {targetInstance.mcVersion}{kind === 'mod' ? ` · ${targetInstance.loader.toUpperCase()}` : ''}
                        </span>
                      ) : (
                        <span
                          className="px-1.5 py-0.5 rounded font-mono font-medium bg-amber-500/10 text-amber-700 dark:text-amber-400"
                          title={hit.compatibilityNote}
                        >
                          不兼容目标实例
                        </span>
                      )}
                      {categoriesShown.map((tag) => {
                        const label = Object.values(CATEGORY_OPTIONS).flat().find((option) => option.id === tag)?.label
                          ?? ({ performance: '性能优化', graphics: '画质增强', management: '游戏管理', fabric: 'Fabric', forge: 'Forge', neoforge: 'NeoForge', quilt: 'Quilt' } as Record<string, string>)[tag]
                          ?? tag;
                        return (
                          <span key={tag} title={tag} className="px-1.5 py-0.5 rounded bg-slate-50 dark:bg-neutral-800 border border-slate-200 dark:border-neutral-700 text-slate-600 dark:text-neutral-300">
                            {label}
                          </span>
                        );
                      })}
                    </div>
                    {!hit.compatible && hit.compatibilityNote && (
                      <p className="mt-2 text-[11px] text-amber-700 dark:text-amber-400 leading-relaxed">{hit.compatibilityNote}</p>
                    )}
                  </div>

                  <div className="mt-4 pt-3 border-t border-slate-100 dark:border-neutral-800/60 flex items-center justify-between gap-2">
                    <span className="text-xs text-slate-500 dark:text-neutral-400">
                      优先正式版 · 装前预览依赖
                    </span>

                    {hit.installed ? (
                      <span className="text-xs font-semibold text-emerald-600 dark:text-emerald-400 flex items-center gap-1">
                        <Check className="w-3.5 h-3.5" /> 已装入目标实例
                      </span>
                    ) : (
                      <button
                        type="button"
                        onClick={() => void openInstallPreview(hit)}
                        disabled={installing || !hit.compatible}
                        title={!hit.compatible ? hit.compatibilityNote : '查看版本与依赖计划后确认安装'}
                        className="px-3.5 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 disabled:bg-slate-200 dark:disabled:bg-neutral-800 text-neutral-950 disabled:text-slate-400 dark:disabled:text-neutral-500 font-bold text-xs flex items-center gap-1.5 shadow-sm transition-all cursor-pointer disabled:cursor-not-allowed"
                      >
                        {installing ? (
                          <>
                            <span className="w-3 h-3 border-2 border-neutral-950 border-t-transparent rounded-full animate-spin" />
                            <span>下载并校验…</span>
                          </>
                        ) : !hit.compatible ? (
                          <>
                            <AlertTriangle className="w-3.5 h-3.5" />
                            <span>暂不可安装</span>
                          </>
                        ) : (
                          <>
                            <Download className="w-3.5 h-3.5" />
                            <span>安装</span>
                          </>
                        )}
                      </button>
                    )}
                  </div>
                </article>
              );
            })}
          </div>

          {hits.length < totalHits && (
            <div className="flex justify-center pt-1 pb-2">
              <button
                type="button"
                onClick={() => void loadMore()}
                disabled={loadingMore}
                className="px-5 py-2 rounded-lg bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 hover:border-emerald-500/60 text-xs font-bold text-slate-700 dark:text-neutral-300 disabled:opacity-50 transition-colors cursor-pointer"
              >
                {loadingMore ? '正在加载更多…' : `加载更多（已显示 ${hits.length} / ${formatCompact(totalHits)}）`}
              </button>
            </div>
          )}
        </>
      ) : !error ? (
        <div className="flex flex-col items-center justify-center py-16 text-center">
          <div className="w-14 h-14 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 flex items-center justify-center text-2xl mb-3">
            {kind === 'mod' ? '🧩' : kind === 'shader' ? '🌅' : '🎨'}
          </div>
          <p className="text-sm font-bold text-slate-700 dark:text-neutral-300">没有找到匹配的{KIND_NOUN[kind]}</p>
          <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1 max-w-md">
            {search.trim() || category !== 'all'
              ? '试试更换关键词、切回「全部」分类，或确认项目是否支持当前 Minecraft 版本与加载器。'
              : 'Modrinth 没有返回可与当前实例组合的内容。'}
          </p>
          {(search || category !== 'all' || sort) && (
            <button
              type="button"
              onClick={() => { setSearch(''); setCategory('all'); setSort(''); }}
              className="mt-4 px-4 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 text-xs font-bold cursor-pointer"
            >
              清空筛选条件
            </button>
          )}
        </div>
      ) : null}

      <p className="text-[11px] text-slate-400 dark:text-neutral-400 leading-relaxed">
        目录与文件由 Modrinth 提供。下载与依赖处理在本地进行，所有必需依赖会先校验文件完整性后一并安装；可选依赖与内嵌依赖不会自动安装。
        删除内容会先移入实例回收站，不会直接永久删除。
      </p>

      {installPreview && (
        <div className="fixed inset-0 z-50 flex items-center justify-center bg-slate-950/50 backdrop-blur-xs p-4">
          <div
            role="dialog"
            aria-modal="true"
            aria-label={`确认安装 ${installPreview.hit.title}`}
            className="w-full max-w-xl rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 shadow-2xl flex flex-col max-h-[85vh] overflow-hidden"
          >
            <div className="px-5 py-4 border-b border-slate-200 dark:border-neutral-700 flex items-start justify-between gap-3">
              <div>
                <h2 className="text-base font-bold text-slate-900 dark:text-neutral-100">确认安装{KIND_NOUN[kind]}</h2>
                <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1">
                  目标实例：「{targetInstance.name}」 · MC {targetInstance.mcVersion} · {targetInstance.loader.toUpperCase()}
                </p>
              </div>
              <button
                type="button"
                onClick={() => setInstallPreview(null)}
                className="p-1 rounded-lg text-slate-400 hover:text-slate-700 dark:hover:text-neutral-200 hover:bg-slate-100 dark:hover:bg-neutral-800 cursor-pointer"
                aria-label="关闭安装预览"
              >
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="p-5 overflow-y-auto space-y-4 text-xs">
              <div className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-700">
                <p className="font-bold text-sm text-slate-900 dark:text-neutral-100">{installPreview.hit.title}</p>
                
                <p className="text-xs text-emerald-700 dark:text-emerald-400 mt-1.5">
                  版本策略：优先最新正式版；无正式版时取最新可用版本。
                </p>
              </div>

              {installPreview.loading ? (
                <p className="py-6 text-center text-slate-500 dark:text-neutral-400">正在准备安装内容…</p>
              ) : installPreview.error ? (
                <div role="alert" className="p-3 rounded-xl bg-rose-500/10 border border-rose-500/30 text-rose-700 dark:text-rose-300 space-y-2">
                  <p className="font-semibold">无法准备安装内容</p>
                  <p className="text-xs">{installPreview.error}</p>
                  <button
                    type="button"
                    onClick={() => void openInstallPreview(installPreview.hit)}
                    className="px-3 py-1.5 rounded-lg bg-white dark:bg-neutral-900 border border-rose-500/30 font-bold cursor-pointer"
                  >
                    重试
                  </button>
                </div>
              ) : installPreview.plan ? (
                <div className="space-y-3">
                  <p className="font-semibold text-slate-700 dark:text-neutral-300">
                    将安装 {installPreview.plan.install.length + installPreview.plan.replace.length} 个文件
                    {installPreview.plan.replace.length > 0 ? `（替换 ${installPreview.plan.replace.length} 个）` : ''}
                    ，已安装并保留 {installPreview.plan.keep.length} 个
                  </p>
                  {(installPreview.plan.conflict?.length ?? 0) > 0 && (
                    <div role="alert" className="p-2.5 rounded-lg bg-amber-500/10 border border-amber-500/30 text-amber-800 dark:text-amber-300 space-y-1">
                      {installPreview.plan.conflict?.map((item) => (
                        <p key={`${item.projectId}:${item.requiredVersionId}`} className="text-xs">{item.reason || '该内容存在版本冲突'}</p>
                      ))}
                    </div>
                  )}

                  {[
                    { title: '新装与依赖', items: installPreview.plan.install, badgeTone: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-400' },
                    { title: '替换已有版本', items: installPreview.plan.replace, badgeTone: 'bg-sky-500/10 text-sky-700 dark:text-sky-300' },
                    { title: '已满足（保留现有文件）', items: installPreview.plan.keep, badgeTone: 'bg-slate-100 dark:bg-neutral-800 text-slate-500 dark:text-neutral-400' },
                    { title: '可选依赖（本次不自动安装）', items: installPreview.plan.optional, badgeTone: 'bg-amber-500/10 text-amber-700 dark:text-amber-300' },
                  ].map((section) => section.items.length > 0 && (
                    <div key={section.title} className="space-y-1.5">
                      <p className="text-xs font-bold text-slate-600 dark:text-neutral-400">{section.title}（{section.items.length}）</p>
                      <ul className="rounded-xl border border-slate-200 dark:border-neutral-700 divide-y divide-slate-100 dark:divide-neutral-800/80 max-h-40 overflow-y-auto">
                        {section.items.map((item) => (
                          <li key={`${section.title}:${item.projectId}:${item.versionId}`} className="px-3 py-2 flex items-center justify-between gap-2">
                            <div className="min-w-0">
                              <p className="font-medium text-slate-800 dark:text-neutral-200 truncate font-mono text-xs">
                                {item.versionNumber || '未知版本'}
                              </p>
                              {item.fileName && (
                                <p className="text-[11px] text-slate-500 dark:text-neutral-400 truncate">{item.fileName}</p>
                              )}
                            </div>
                            <span className={`px-1.5 py-0.5 rounded text-[11px] font-semibold shrink-0 ${section.badgeTone}`}>
                              {item.projectId === installPreview.hit.projectId
                                ? '所选内容'
                                : item.dependencyType === 'required'
                                  ? '必需依赖'
                                  : '依赖项'}
                            </span>
                          </li>
                        ))}
                      </ul>
                    </div>
                  ))}
                </div>
              ) : null}
            </div>

            <div className="px-5 py-3.5 border-t border-slate-200 dark:border-neutral-700 flex items-center justify-end gap-2">
              <button
                type="button"
                onClick={() => setInstallPreview(null)}
                className="px-3.5 py-2 rounded-lg text-xs font-semibold text-slate-600 dark:text-neutral-300 hover:bg-slate-100 dark:hover:bg-neutral-800 cursor-pointer"
              >
                取消
              </button>
              <button
                type="button"
                onClick={confirmInstallPreview}
                disabled={installPreview.loading || Boolean(installPreview.error) || !installPreview.plan}
                className="px-4 py-2 rounded-lg bg-emerald-500 hover:bg-emerald-400 disabled:bg-slate-200 dark:disabled:bg-neutral-800 text-neutral-950 disabled:text-slate-400 dark:disabled:text-neutral-500 text-xs font-bold cursor-pointer disabled:cursor-not-allowed"
              >
                确认安装并下载
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
};

