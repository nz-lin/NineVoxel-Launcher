import React, { useEffect, useState } from 'react';
import { formatJavaRequirement } from '../utils/javaRequirement';
import {
  Plus,
  Search,
  Play,
  Wrench,
  Settings,
  FolderOpen,
  Copy,
  Trash2,
  ArchiveRestore,
  Star,
  HardDrive,
  ShieldCheck,
  Grid,
  Layers,
  Table2,
  ListChecks,
} from 'lucide-react';
import { Instance, InstanceGroup } from '../types/launcher';
import { loaderDisplayName } from '../types/loader';
import { GroupManagerModal } from './GroupManagerModal';
import { resolveMemoryDisplay, formatMemoryDisplay } from '../services/memory';

interface InstancesViewProps {
  instances: Instance[];
  currentInstanceId: string;
  /** 真正处于启动/运行/停止流程中的实例 ID；批量修改和删除必须避开它。 */
  activeLaunchInstanceId?: string;
  onSelectCurrent: (instance: Instance) => void;
  onLaunchInstance: (instance: Instance) => void;
  launchingInstanceId?: string;
  onOpenManageInstance: (instance: Instance) => void;
  onOpenCreateModal: () => void;
  /** 打开可按 Minecraft 版本与加载器范围批量新建的弹窗。 */
  onOpenBatchCreateModal: () => void;
  onOpenTrash: () => void;
  onDeleteInstance: (id: string) => void;
  onRetryInstall: (instance: Instance) => void;
  /** 损坏/不完整实例的直接校验修复；缺省时回退到打开管理页。 */
  onRepairCore?: (instance: Instance) => Promise<unknown>;
  onCancelInstall: (instance: Instance) => void;
  /** 批量修改分组/收藏；返回 Promise 供界面等待并清空本次选择。 */
  onBatchUpdate: (instanceIds: string[], patch: { partition?: string; isFavorite?: boolean }) => Promise<boolean>;
  /** 请求批量移入回收站；最终确认由上层模态框负责。 */
  onBatchDelete: (instanceIds: string[]) => void;
  onDuplicateInstance: (instance: Instance) => void;
  onOpenFolder: (path: string) => void;
  groups: InstanceGroup[];
  defaultGroup: string;
  /**
   * 全局默认最大内存（MB）。
   *
   * 实例跟随全局时 `memoryMb` 为 0，直接显示「分配内存 0 MB」会误导用户。
   */
  globalMemoryMb?: number;
  onCreateGroup: (name: string) => Promise<void>;
  onDeleteGroup: (name: string, moveTo?: string) => Promise<void>;
}

export const InstancesView: React.FC<InstancesViewProps> = ({
  instances,
  currentInstanceId,
  activeLaunchInstanceId = '',
  onSelectCurrent,
  onLaunchInstance,
  launchingInstanceId = '',
  onOpenManageInstance,
  onOpenCreateModal,
  onOpenBatchCreateModal,
  onOpenTrash,
  onDeleteInstance,
  onDuplicateInstance,
  onRetryInstall,
  onRepairCore,
  onCancelInstall,
  onBatchUpdate,
  onBatchDelete,
  onOpenFolder,
  groups,
  defaultGroup,
  globalMemoryMb,
  onCreateGroup,
  onDeleteGroup
}) => {
  const [searchQuery, setSearchQuery] = useState('');
  const [selectedPartition, setSelectedPartition] = useState<string>('all');
  const [viewMode, setViewMode] = useState<'grouped' | 'grid' | 'table'>('grouped');
  const [groupModalOpen, setGroupModalOpen] = useState(false);
  /** 表格中独立于“当前实例”的批量勾选集合。 */
  const [batchSelectedIds, setBatchSelectedIds] = useState<Set<string>>(() => new Set());
  /** 批量请求进行中时禁用操作按钮，避免重复提交。 */
  const [batchBusy, setBatchBusy] = useState(false);
  /** 正在执行校验修复的实例 ID；防止重复点击并在按钮上展示进行中状态。 */
  const [repairingIds, setRepairingIds] = useState<Set<string>>(() => new Set());

  const runRepairCore = async (inst: Instance) => {
    if (!onRepairCore || repairingIds.has(inst.id)) return;
    setRepairingIds((previous) => new Set(previous).add(inst.id));
    try {
      await onRepairCore(inst);
    } catch {
      // 错误提示由上层统一弹出；这里只负责恢复按钮可点击状态。
    } finally {
      setRepairingIds((previous) => {
        const next = new Set(previous);
        next.delete(inst.id);
        return next;
      });
    }
  };

  /** 主操作按钮点击分发：已安装启动；损坏/不完整优先校验修复；其余走安装/重试。 */
  const runPrimaryAction = (inst: Instance) => {
    const state = inst.installationState;
    if (state === 'installed') {
      onLaunchInstance(inst);
      return;
    }
    if (state === 'damaged' || state === 'incomplete') {
      if (onRepairCore) void runRepairCore(inst);
      else onOpenManageInstance(inst);
      return;
    }
    onRetryInstall(inst);
  };

  const groupNames = groups.length > 0
    ? groups.map((group) => group.name)
    : Array.from(new Set(instances.map((instance) => instance.partition || defaultGroup)));
  const countForGroup = (name: string) => instances.filter((instance) => (instance.partition || defaultGroup) === name).length;

  useEffect(() => {
    if (selectedPartition !== 'all' && !groupNames.includes(selectedPartition)) {
      setSelectedPartition('all');
    }
  }, [groupNames, selectedPartition]);

  // 多选只对当前可见筛选有效；筛选或视图切换时清空，避免误操作看不到的实例。
  useEffect(() => {
    setBatchSelectedIds((previous) => (previous.size === 0 ? previous : new Set()));
  }, [searchQuery, selectedPartition, viewMode]);

  // 实例被删除、移入回收站或刷新后，把已不存在的 ID 从选择中剔除。
  useEffect(() => {
    setBatchSelectedIds((previous) => {
      if (previous.size === 0) return previous;
      const existing = new Set(instances.map((instance) => instance.id));
      const next = new Set(Array.from(previous).filter((id) => existing.has(id)));
      return next.size === previous.size ? previous : next;
    });
  }, [instances]);

  // 搜索始终返回全部匹配项；同名精确匹配排在最前，既方便直达目标又不隐藏前缀相近的实例。
  const normalizedQuery = searchQuery.trim().toLowerCase();
  const filteredInstances = instances.filter((inst) => {
    const q = normalizedQuery;
    const matchesSearch =
      inst.name.toLowerCase().includes(q) ||
      inst.mcVersion.toLowerCase().includes(q) ||
      inst.loader.toLowerCase().includes(q) ||
      (inst.partition?.toLowerCase().includes(q) ?? false);
    const matchesPartition = selectedPartition === 'all' || (inst.partition || defaultGroup) === selectedPartition;
    return matchesSearch && matchesPartition;
  }).sort((a, b) => {
    const aExact = normalizedQuery !== '' && a.name.toLowerCase() === normalizedQuery ? 0 : 1;
    const bExact = normalizedQuery !== '' && b.name.toLowerCase() === normalizedQuery ? 0 : 1;
    return aExact - bExact;
  });
  /** 是否存在生效中的搜索或分组筛选，用于区分「没有实例」与「筛选无匹配」。 */
  const hasActiveFilters = normalizedQuery !== '' || selectedPartition !== 'all';
  const clearFilters = () => {
    setSearchQuery('');
    setSelectedPartition('all');
  };
  const isInstanceBusy = (inst: Instance) =>
    inst.id === activeLaunchInstanceId || inst.id === launchingInstanceId;
  /** 全选只涵盖当前筛选结果中允许批量处理的实例。 */
  const selectableInstances = filteredInstances.filter((inst) => !isInstanceBusy(inst));
  const allVisibleSelected = selectableInstances.length > 0
    && selectableInstances.every((inst) => batchSelectedIds.has(inst.id));
  const someVisibleSelected = selectableInstances.some((inst) => batchSelectedIds.has(inst.id));

  return (
    <div className="flex-1 overflow-y-auto bg-slate-100 dark:bg-neutral-950 p-6 flex flex-col space-y-6 transition-colors duration-150">
      {/* Top Header & Toolbar */}
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 pb-4 border-b border-slate-200 dark:border-neutral-800/80">
        <div>
          <div className="flex items-center gap-2.5">
            <h1 className="text-xl font-bold text-slate-900 dark:text-neutral-100">实例管理</h1>
            <span className="text-xs font-mono font-semibold text-emerald-700 dark:text-emerald-400 bg-emerald-500/10 border border-emerald-500/30 px-2 py-0.5 rounded-full flex items-center gap-1">
              <ShieldCheck className="w-3.5 h-3.5" /> 存档互不影响
            </span>
          </div>
        </div>

        {/* Primary Action: Create Instance */}
        <div className="flex items-center gap-2">
          {/* View mode toggle */}
          <div className="flex items-center bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 p-1 rounded-xl text-xs shadow-xs">
            <button
              type="button"
              onClick={() => setViewMode('grouped')}
              aria-pressed={viewMode === 'grouped'}
              className={`px-2.5 py-1 rounded-lg transition-colors flex items-center gap-1.5 cursor-pointer ${
                viewMode === 'grouped' ? 'bg-slate-100 dark:bg-neutral-800 text-slate-900 dark:text-white font-bold' : 'text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white'
              }`}
              title="按分组显示"
            >
              <Layers className="w-3.5 h-3.5" />
              <span>按分组</span>
            </button>
            <button
              type="button"
              onClick={() => setViewMode('grid')}
              aria-pressed={viewMode === 'grid'}
              className={`px-2.5 py-1 rounded-lg transition-colors flex items-center gap-1.5 cursor-pointer ${
                viewMode === 'grid' ? 'bg-slate-100 dark:bg-neutral-800 text-slate-900 dark:text-white font-bold' : 'text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white'
              }`}
              title="普通网格展示"
            >
              <Grid className="w-3.5 h-3.5" />
              <span>网格视图</span>
            </button>
            <button
              onClick={() => setViewMode('table')}
              aria-pressed={viewMode === 'table'}
              className={`px-2.5 py-1 rounded-lg transition-colors flex items-center gap-1.5 cursor-pointer ${
                viewMode === 'table' ? 'bg-slate-100 dark:bg-neutral-800 text-slate-900 dark:text-white font-bold' : 'text-slate-500 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white'
              }`}
              title="以表格查看并批量管理实例"
            >
              <Table2 className="w-3.5 h-3.5" />
              <span>表格视图</span>
            </button>
          </div>

          <button
            onClick={() => setGroupModalOpen(true)}
            className="px-3.5 py-2.5 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 hover:bg-slate-50 dark:hover:bg-neutral-800 text-slate-700 dark:text-neutral-200 font-bold text-xs flex items-center gap-2 transition-colors shrink-0 cursor-pointer"
          >
            <Layers className="w-4 h-4" />
            <span>分组管理</span>
          </button>

          <button
            onClick={onOpenTrash}
            className="px-3.5 py-2.5 rounded-xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-800 hover:bg-slate-50 dark:hover:bg-neutral-800 text-slate-700 dark:text-neutral-200 font-bold text-xs flex items-center gap-2 transition-colors shrink-0 cursor-pointer"
            title="查看、还原或永久删除已移除的实例"
          >
            <ArchiveRestore className="w-4 h-4" />
            <span>实例回收站</span>
          </button>

          <button
            onClick={onOpenBatchCreateModal}
            className="px-3.5 py-2.5 rounded-xl bg-white dark:bg-neutral-900 border border-emerald-500/40 hover:bg-emerald-500/10 text-emerald-700 dark:text-emerald-300 font-bold text-xs flex items-center gap-2 transition-colors shrink-0 cursor-pointer"
            title="按 Minecraft 版本和加载器范围一次新建多个实例"
          >
            <ListChecks className="w-4 h-4" />
            <span>批量新建</span>
          </button>

          <button
            onClick={onOpenCreateModal}
            className="px-4 py-2.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-2 shadow-lg shadow-emerald-500/20 active:scale-98 transition-all shrink-0 cursor-pointer"
          >
            <Plus className="w-4 h-4 stroke-[2.5]" />
            <span>新建实例</span>
          </button>
        </div>
      </div>

      {/* Filter and Search Bar */}
      <div className="flex flex-col lg:flex-row lg:items-center justify-between gap-3">
        {/* Search input */}
        <div className="relative flex-1 max-w-md">
          <Search className="w-4 h-4 text-slate-400 dark:text-neutral-400 absolute left-3 top-1/2 -translate-y-1/2" />
          <input
            type="text"
            value={searchQuery}
            onChange={(e) => setSearchQuery(e.target.value)}
            placeholder="搜索实例名称、分组、MC 版本或加载器..."
            className="w-full pl-9 pr-4 py-2 bg-white dark:bg-neutral-900/80 border border-slate-200 dark:border-neutral-800 rounded-lg text-xs text-slate-900 dark:text-neutral-200 placeholder-slate-400 dark:placeholder-neutral-500 focus:outline-none focus:border-emerald-500 transition-colors shadow-xs"
          />
        </div>

        {/* Partition Tabs */}
        <div className="flex items-center gap-1.5 flex-wrap">
          <button
            onClick={() => setSelectedPartition('all')}
            className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer ${
              selectedPartition === 'all'
                ? 'bg-emerald-500/15 border border-emerald-500/30 text-emerald-800 dark:text-emerald-300 font-bold'
                : 'text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-200 hover:bg-slate-200/60 dark:hover:bg-neutral-900/60'
            }`}
          >
            全部分组 ({instances.length})
          </button>
          {groupNames.map((p) => (
            <button
              key={p}
              onClick={() => setSelectedPartition(p)}
              className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors cursor-pointer ${
                selectedPartition === p
                  ? 'bg-slate-200 dark:bg-neutral-800 text-slate-900 dark:text-neutral-100 font-semibold border border-slate-300 dark:border-neutral-700'
                  : 'text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-200 hover:bg-slate-200/60 dark:hover:bg-neutral-900/60'
              }`}
            >
              {p} ({countForGroup(p)})
            </button>
          ))}
        </div>
      </div>

      {viewMode === 'table' && (
        <div
          role="toolbar"
          aria-label="实例批量操作"
          className="flex flex-wrap items-center gap-2 rounded-xl border border-slate-200 dark:border-neutral-800 bg-white dark:bg-neutral-900/60 px-3 py-2 text-xs shadow-xs"
        >
          <span className="font-semibold text-slate-700 dark:text-neutral-200" aria-live="polite">
            已选 {batchSelectedIds.size} 个实例
          </span>
          <span className="text-slate-400 dark:text-neutral-400">多选与“当前实例”相互独立</span>
          <span className="flex-1" />
          <select
            aria-label="批量设置分组"
            value=""
            disabled={batchSelectedIds.size === 0 || batchBusy}
            onChange={(event) => {
              const partition = event.target.value;
              if (partition) void runBatchUpdate({ partition });
            }}
            className="px-2.5 py-1.5 rounded-lg border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 text-slate-700 dark:text-neutral-200 disabled:opacity-40 disabled:cursor-not-allowed"
          >
            <option value="">修改分组…</option>
            {groupNames.map((name) => (
              <option key={name} value={name}>{name}</option>
            ))}
          </select>
          <button
            type="button"
            onClick={() => void runBatchUpdate({ isFavorite: true })}
            disabled={batchSelectedIds.size === 0 || batchBusy}
            className="px-2.5 py-1.5 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-50 dark:hover:bg-neutral-800 disabled:opacity-40 disabled:cursor-not-allowed"
          >
            批量收藏
          </button>
          <button
            type="button"
            onClick={() => void runBatchUpdate({ isFavorite: false })}
            disabled={batchSelectedIds.size === 0 || batchBusy}
            className="px-2.5 py-1.5 rounded-lg border border-slate-200 dark:border-neutral-700 hover:bg-slate-50 dark:hover:bg-neutral-800 disabled:opacity-40 disabled:cursor-not-allowed"
          >
            取消收藏
          </button>
          <button
            type="button"
            onClick={() => {
              const ids = Array.from(batchSelectedIds);
              if (ids.length === 0) return;
              // 选择在删除真正生效（实例列表刷新剔除已删除项）后再消失；取消确认时保留原选择。
              onBatchDelete(ids);
            }}
            disabled={batchSelectedIds.size === 0 || batchBusy}
            className="px-2.5 py-1.5 rounded-lg border border-rose-400/40 text-rose-600 dark:text-rose-400 hover:bg-rose-500/10 disabled:opacity-40 disabled:cursor-not-allowed"
          >
            移入回收站
          </button>
        </div>
      )}

      {/* INSTANCES RENDERING: GROUPED OR GRID */}
      {viewMode === 'grouped' ? (
        filteredInstances.length === 0 ? null : (
        <div className="space-y-8">
          {(selectedPartition === 'all' ? groupNames : [selectedPartition]).map((partitionName) => {
            const partitionInstances = filteredInstances.filter(i => (i.partition || defaultGroup) === partitionName);
            if (partitionInstances.length === 0 && searchQuery.trim() !== '') return null;

            return (
              <div key={partitionName} className="space-y-3">
                <div className="flex items-center justify-between pb-1.5 border-b border-slate-200 dark:border-neutral-800/60">
                  <div className="flex items-center gap-2">
                    <span className="w-2.5 h-2.5 rounded-full bg-emerald-500"></span>
                    <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-200">{partitionName}</h2>
                    <span className="text-[11px] font-mono text-slate-400 dark:text-neutral-400">
                      ({partitionInstances.length} 个独立版本)
                    </span>
                  </div>
                </div>

                {partitionInstances.length === 0 ? (
                  <div className="rounded-xl border border-dashed border-slate-300 dark:border-neutral-700 p-6 text-center text-xs text-slate-500 dark:text-neutral-400">
                    该分组暂无实例
                  </div>
                ) : (
                  <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
                    {partitionInstances.map((inst) => renderInstanceCard(inst))}
                  </div>
                )}
              </div>
            );
          })}
        </div>
        )
      ) : viewMode === 'grid' ? (
        <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
          {filteredInstances.map((inst) => renderInstanceCard(inst))}
        </div>
      ) : renderInstanceTable()}

      {filteredInstances.length === 0 && (
        <div className="text-center py-16 space-y-3 bg-white dark:bg-neutral-900/30 rounded-2xl border border-slate-200 dark:border-neutral-800/60 shadow-xs">
          <HardDrive className="w-8 h-8 text-slate-400 dark:text-neutral-400 mx-auto" />
          {instances.length === 0 ? (
            <>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-neutral-300">还没有实例</h3>
              <p className="text-xs text-slate-500 dark:text-neutral-400 max-w-sm mx-auto">
                点击右上角创建实例，游戏资源会下载到独立目录。
              </p>
            </>
          ) : (
            <>
              <h3 className="text-sm font-semibold text-slate-800 dark:text-neutral-300">当前筛选条件下没有匹配实例</h3>
              <p className="text-xs text-slate-500 dark:text-neutral-400 max-w-sm mx-auto">
                已存在 {instances.length} 个实例，可以调整搜索词或分组筛选，也可以直接清除全部筛选。
              </p>
              {hasActiveFilters && (
                <button
                  type="button"
                  onClick={clearFilters}
                  className="px-3 py-1.5 rounded-lg bg-emerald-500/15 hover:bg-emerald-500/25 border border-emerald-500/30 text-xs font-semibold text-emerald-700 dark:text-emerald-300 transition-colors cursor-pointer"
                >
                  清除筛选
                </button>
              )}
            </>
          )}
        </div>
      )}

      {groupModalOpen && (
        <GroupManagerModal
          onClose={() => setGroupModalOpen(false)}
          groups={groups}
          defaultGroup={defaultGroup}
          onCreateGroup={onCreateGroup}
          onDeleteGroup={onDeleteGroup}
        />
      )}
    </div>
  );

  function renderInstanceCard(inst: Instance) {
    const isCurrent = inst.id === currentInstanceId;
    const locallyLaunching = launchingInstanceId === inst.id;
    const activeLaunching = inst.id === activeLaunchInstanceId;
    const otherInstanceActive = !!activeLaunchInstanceId && !activeLaunching;
    const busy = isInstanceBusy(inst);
    const state = inst.installationState;
    /** 后端未返回异常数量时不编造数字，只在已知数量大于 0 时展示明细。 */
    const rawProblemCount = inst.verificationProblemCount ?? 0;
    const problemSuffix = rawProblemCount > 0 ? `（${rawProblemCount} 个文件异常${state === 'incomplete' ? '或缺失' : ''}）` : '';
    const statusText = state === 'installing'
      ? `正在安装 ${Math.round((inst.installationProgress ?? 0) * 100)}%`
      : state === 'failed'
        ? `安装失败：${inst.installationError || '未知原因，请重试'}`
        : state === 'damaged'
          ? `核心文件损坏${problemSuffix}，请校验修复或重新安装`
          : state === 'incomplete'
            ? `核心文件不完整${problemSuffix}，请校验修复或重新安装`
            : state === 'installed'
              ? (activeLaunching ? '游戏运行中' : '游戏资源已安装')
              : '尚未安装游戏资源';
    const statusTone = state === 'failed' || state === 'damaged' || state === 'incomplete'
      ? 'text-rose-500'
      : activeLaunching
        ? 'text-emerald-600 dark:text-emerald-400'
        : 'text-slate-500 dark:text-neutral-400';
    const needsRepair = state === 'damaged' || state === 'incomplete';
    const repairing = repairingIds.has(inst.id);
    const primaryLabel = state === 'installing'
      ? '安装中…'
      : state === 'failed'
        ? '重试安装'
        : needsRepair
          ? (repairing ? '正在修复…' : onRepairCore ? '校验并修复' : '去修复')
          : state === 'installed'
              ? (activeLaunching ? '运行中' : locallyLaunching ? '正在准备启动…' : '启动')
            : '安装';
    const primaryDisabled = state === 'installing' || busy || repairing || (state === 'installed' && !!activeLaunchInstanceId);
    const primaryTitle = activeLaunching
      ? '该实例正在运行'
      : needsRepair
        ? '只校验并补齐缺失或损坏的核心文件；如需重装可在管理页操作'
        : otherInstanceActive
          ? '已有其他实例正在运行，退出游戏后才能启动'
          : undefined;

    return (
      <div
        key={inst.id}
        className={`group rounded-xl border p-4 flex flex-col justify-between transition-all bg-white dark:bg-neutral-900/50 hover:bg-slate-50/90 dark:hover:bg-neutral-900/90 relative shadow-xs ${
          isCurrent
            ? 'border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md shadow-emerald-500/10'
            : 'border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700'
        }`}
      >
        {/* Card Header */}
        <div className="flex items-start justify-between gap-3">
          {/* min-w-0 必须加在这一层直接 flex 子项上，否则长版本号会撑大最小内容宽度把右侧徽章推出卡片。 */}
          <div className="flex items-center gap-3 min-w-0 flex-1">
            <div className="w-10 h-10 rounded-xl bg-slate-100 dark:bg-neutral-800/90 border border-slate-200 dark:border-neutral-700 flex items-center justify-center text-xl shrink-0 shadow-inner">
              {inst.icon}
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 truncate group-hover:text-emerald-600 dark:group-hover:text-emerald-400 transition-colors">
                  {inst.name}
                </h3>
                {inst.isFavorite && (
                  <Star className="w-3.5 h-3.5 text-amber-500 fill-amber-500 shrink-0" />
                )}
              </div>
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5 min-w-0">
                <span
                  className="inline-flex items-center gap-1.5 max-w-full"
                  title={`MC ${inst.mcVersion} · ${loaderDisplayName(inst.loader)}${inst.loader !== 'vanilla' && inst.loaderVersion ? ` ${inst.loaderVersion}` : ''}`}
                >
                  <span className="font-semibold text-slate-700 dark:text-neutral-300 shrink-0">MC {inst.mcVersion}</span>
                  <span className="shrink-0">·</span>
                  <span className="font-mono text-emerald-600 dark:text-emerald-400 uppercase text-[10px] font-bold truncate min-w-0">
                    {loaderDisplayName(inst.loader)}{inst.loader !== 'vanilla' && inst.loaderVersion ? ` ${inst.loaderVersion}` : ''}
                  </span>
                </span>
                <span className="text-slate-600 dark:text-neutral-300 text-[10px] bg-slate-100 dark:bg-neutral-800 px-1.5 py-0.5 rounded whitespace-nowrap">
                  {inst.partition}
                </span>
              </div>
            </div>
          </div>

          {isCurrent ? (
            <span className="text-[10px] font-semibold text-emerald-700 dark:text-emerald-400 bg-emerald-500/10 border border-emerald-500/30 px-2 py-0.5 rounded-full shrink-0">
              当前选用
            </span>
          ) : (
            <button
              onClick={() => onSelectCurrent(inst)}
              className="opacity-0 group-hover:opacity-100 group-focus-within:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 text-[10px] text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white px-2 py-0.5 rounded bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 border border-slate-200 dark:border-neutral-700 transition-all shrink-0 cursor-pointer"
            >
              设为当前
            </button>
          )}
        </div>

        {/* Description & Sandbox path */}
        <div className="mt-3">
          <p className="text-xs text-slate-600 dark:text-neutral-400 line-clamp-2 leading-relaxed">
            {inst.description}
          </p>
          <div
            className="mt-2 text-[10px] font-mono text-slate-500 dark:text-neutral-400 truncate flex items-center gap-1"
            title={inst.folderPath}
          >
            <ShieldCheck className="w-3 h-3 text-emerald-600 dark:text-emerald-400 shrink-0" />
            <span>独立目录 · 存档与模组互不影响</span>
          </div>
        </div>

        {/* Spec list */}
        <div className="grid grid-cols-3 gap-2 py-2.5 my-3 border-y border-slate-100 dark:border-neutral-800/60 text-[11px]">
          <div>
            <span className="text-slate-400 dark:text-neutral-400 block text-[10px]">模组加载</span>
            <span className="font-semibold text-slate-800 dark:text-neutral-200">{inst.modsCount} 个已启用</span>
          </div>
          <div>
            <span className="text-slate-400 dark:text-neutral-400 block text-[10px]">分配内存</span>
            {/* 跟随全局时 memoryMb 为 0：显示全局值并标注来源，避免「0 MB」。 */}
            {(() => {
              const display = resolveMemoryDisplay({
                memoryMode: inst.memoryMode,
                memoryMb: inst.memoryMb,
                globalMemoryMb,
              });
              return (
                <span className="font-semibold text-slate-800 dark:text-neutral-200">
                  {formatMemoryDisplay(display)}
                  {display.followsGlobal && display.known && (
                    <span className="text-slate-400 dark:text-neutral-400 font-normal">（全局）</span>
                  )}
                </span>
              );
            })()}
          </div>
          <div>
            <span className="text-slate-400 dark:text-neutral-400 block text-[10px]">Java 要求</span>
            <span className="font-semibold text-slate-800 dark:text-neutral-200 truncate block">
              {formatJavaRequirement(inst.javaVersion)}
            </span>
          </div>
        </div>

        <div className="mb-3 text-xs space-y-2" role="status">
          <p className={statusTone}>{statusText}</p>
          {state === 'installing' && <progress aria-label="实例安装进度" className="w-full h-1.5 accent-emerald-500" max={1} value={inst.installationProgress ?? 0} />}
        </div>
        {/* Bottom Actions */}
        <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
          {/* Secondary tools */}
          <div className="flex items-center gap-1 text-slate-500 dark:text-neutral-400">
            <button
              onClick={() => onOpenManageInstance(inst)}
              className="px-2 py-1 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-xs text-slate-800 dark:text-neutral-200 flex items-center gap-1 whitespace-nowrap shrink-0 transition-colors cursor-pointer"
              title="修改实例配置"
            >
              <Settings className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" />
              <span>实例详情</span>
            </button>

            <button
              onClick={() => onOpenFolder(inst.id)}
              className="p-1.5 rounded-lg hover:text-slate-900 dark:hover:text-neutral-200 hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer"
              title="打开实例专属文件夹"
            >
              <FolderOpen className="w-3.5 h-3.5" />
            </button>

            <button
              onClick={() => onDuplicateInstance(inst)}
              disabled={busy}
              className="p-1.5 rounded-lg hover:text-slate-900 dark:hover:text-neutral-200 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
              title={busy ? '实例正在运行或启动中，暂不可复制' : '复制配置并安装新实例（不复制存档）'}
            >
              <Copy className="w-3.5 h-3.5" />
            </button>

            {(
              <button
                onClick={() => onDeleteInstance(inst.id)}
                disabled={busy}
                className="p-1.5 rounded-lg hover:text-red-600 dark:hover:text-red-400 hover:bg-red-500/10 disabled:opacity-40 disabled:cursor-not-allowed transition-colors cursor-pointer"
                title={busy ? '实例正在运行或启动中，退出游戏后才能移入回收站' : '移入实例回收站'}
              >
                <Trash2 className="w-3.5 h-3.5" />
              </button>
            )}
          </div>

          {/* Primary Launch Action */}
          <button
            onClick={() => runPrimaryAction(inst)}
            disabled={primaryDisabled}
            title={primaryTitle}
            className="px-3.5 py-1.5 rounded-lg bg-emerald-500/15 hover:bg-emerald-500 text-emerald-800 dark:text-emerald-300 hover:text-neutral-950 font-bold text-xs flex items-center gap-1.5 whitespace-nowrap shrink-0 transition-all cursor-pointer disabled:opacity-50 disabled:cursor-wait"
          >
            {needsRepair ? <Wrench className="w-3.5 h-3.5" /> : <Play className="w-3.5 h-3.5 fill-current" />}
            <span>{primaryLabel}</span>
          </button>
          {state === 'installing' && (
            <button
              type="button"
              onClick={() => onCancelInstall(inst)}
              className="px-2.5 py-1.5 rounded-lg bg-rose-500/10 border border-rose-500/30 hover:bg-rose-500/20 text-rose-700 dark:text-rose-300 font-bold text-xs whitespace-nowrap shrink-0 cursor-pointer"
              title="取消当前安装任务并清理临时文件；可在取消后重试"
            >
              取消安装
            </button>
          )}
        </div>
      </div>
    );
  }

  /** 批量修改前固定本次 ID 快照；仅在上层明确返回成功时清空选择，失败保留以便重试。 */
  async function runBatchUpdate(patch: { partition?: string; isFavorite?: boolean }) {
    const ids = Array.from(batchSelectedIds);
    if (ids.length === 0 || batchBusy) return;
    setBatchBusy(true);
    try {
      const succeeded = await onBatchUpdate(ids, patch);
      if (succeeded) setBatchSelectedIds(new Set());
    } catch {
      // 错误提示由上层负责；这里保留选择，允许用户调整后重试。
    } finally {
      setBatchBusy(false);
    }
  }

  function toggleAllVisible() {
    setBatchSelectedIds((previous) => {
      if (allVisibleSelected) {
        const next = new Set(previous);
        for (const inst of selectableInstances) next.delete(inst.id);
        return next;
      }
      // 选择只覆盖当前筛选结果，不把隐藏分组或其它加载器筛选下的实例纳入。
      return new Set([...Array.from(previous), ...selectableInstances.map((inst) => inst.id)]);
    });
  }

  function toggleBatchRow(id: string) {
    setBatchSelectedIds((previous) => {
      const next = new Set(previous);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  function renderInstanceTable() {
    if (filteredInstances.length === 0) return null;
    return (
      <div className="overflow-x-auto rounded-xl border border-slate-200 dark:border-neutral-800 bg-white dark:bg-neutral-900/50 shadow-xs">
        <table className="w-full min-w-[980px] text-left text-xs">
          <caption className="sr-only">版本实例列表，可勾选多个实例批量修改或移入回收站</caption>
          <thead className="bg-slate-50 dark:bg-neutral-900 text-[11px] text-slate-500 dark:text-neutral-400 border-b border-slate-200 dark:border-neutral-800">
            <tr>
              <th scope="col" className="w-10 px-3 py-2.5">
                <input
                  type="checkbox"
                  aria-label="选择当前筛选的全部可用实例"
                  checked={allVisibleSelected}
                  ref={(element) => {
                    if (element) element.indeterminate = someVisibleSelected && !allVisibleSelected;
                  }}
                  disabled={selectableInstances.length === 0}
                  onChange={toggleAllVisible}
                  className="accent-emerald-500 cursor-pointer disabled:cursor-not-allowed"
                />
              </th>
              <th scope="col" className="px-3 py-2.5">实例</th>
              <th scope="col" className="px-3 py-2.5">MC 版本</th>
              <th scope="col" className="px-3 py-2.5">加载器</th>
              <th scope="col" className="px-3 py-2.5">分组</th>
              <th scope="col" className="px-3 py-2.5">状态</th>
              <th scope="col" className="px-3 py-2.5">分配内存</th>
              <th scope="col" className="px-3 py-2.5">Java 要求</th>
              <th scope="col" className="px-3 py-2.5 text-right">操作</th>
            </tr>
          </thead>
          <tbody className="divide-y divide-slate-100 dark:divide-neutral-800/70">
            {filteredInstances.map((inst) => {
              const isCurrent = inst.id === currentInstanceId;
              const selected = batchSelectedIds.has(inst.id);
              const busy = isInstanceBusy(inst);
              const state = inst.installationState;
              const locallyLaunching = inst.id === launchingInstanceId;
              const needsRepair = state === 'damaged' || state === 'incomplete';
              const repairing = repairingIds.has(inst.id);
              const launchLabel = state === 'installed'
                ? (locallyLaunching ? '正在准备启动…' : inst.id === activeLaunchInstanceId ? '运行中' : '启动')
                : state === 'installing'
                  ? '安装中…'
                  : state === 'failed'
                    ? '重试安装'
                    : needsRepair
                      ? (repairing ? '正在修复…' : onRepairCore ? '校验并修复' : '去修复')
                      : '安装';
              const memoryDisplay = resolveMemoryDisplay({
                memoryMode: inst.memoryMode,
                memoryMb: inst.memoryMb,
                globalMemoryMb,
              });
              return (
                <tr
                  key={inst.id}
                  className={`${
                    selected
                      ? 'bg-emerald-500/10'
                      : isCurrent
                        ? 'bg-emerald-500/5'
                        : 'hover:bg-slate-50 dark:hover:bg-neutral-900/80'
                  } transition-colors`}
                >
                  <td className="px-3 py-2.5 align-middle">
                    <input
                      type="checkbox"
                      aria-label={`选择实例 ${inst.name}`}
                      checked={selected}
                      disabled={busy}
                      onChange={() => toggleBatchRow(inst.id)}
                      className="accent-emerald-500 cursor-pointer disabled:cursor-not-allowed disabled:opacity-40"
                    />
                  </td>
                  <td className="px-3 py-2.5">
                    <div className="flex items-center gap-2 min-w-0">
                      <span className="w-7 h-7 rounded-lg bg-slate-100 dark:bg-neutral-800 flex items-center justify-center shrink-0">{inst.icon}</span>
                      <div className="min-w-0">
                        <div className="font-semibold text-slate-900 dark:text-neutral-100 truncate max-w-[220px]" title={inst.name}>{inst.name}</div>
                        <div className="mt-0.5 flex items-center gap-1.5 text-[10px] text-slate-500 dark:text-neutral-400">
                          {inst.isFavorite && <Star className="w-3 h-3 text-amber-500 fill-amber-500" aria-label="已收藏" />}
                          {isCurrent && <span className="text-emerald-700 dark:text-emerald-400 font-semibold">当前选用</span>}
                        </div>
                      </div>
                    </div>
                  </td>
                  <td className="px-3 py-2.5 font-mono text-slate-700 dark:text-neutral-300 whitespace-nowrap">{inst.mcVersion}</td>
                  <td className="px-3 py-2.5 whitespace-nowrap">
                    <span className="font-semibold text-emerald-700 dark:text-emerald-400">{loaderDisplayName(inst.loader)}</span>
                    {inst.loader !== 'vanilla' && inst.loaderVersion && (
                      <span className="ml-1 font-mono text-[10px] text-slate-500 dark:text-neutral-400">{inst.loaderVersion}</span>
                    )}
                  </td>
                  <td className="px-3 py-2.5 whitespace-nowrap text-slate-600 dark:text-neutral-300">{inst.partition}</td>
                  <td className="px-3 py-2.5 whitespace-nowrap">
                    <span className={state === 'failed' || state === 'damaged' || state === 'incomplete' ? 'text-rose-500' : 'text-slate-600 dark:text-neutral-300'}>
                      {inst.id === activeLaunchInstanceId
                        ? '启动/运行中'
                        : locallyLaunching
                          ? '正在准备启动…'
                          : state === 'installing'
                            ? `正在安装 ${Math.round((inst.installationProgress ?? 0) * 100)}%`
                            : state === 'failed'
                              ? '安装失败'
                              : state === 'damaged'
                                ? '核心文件损坏'
                                : state === 'incomplete'
                                  ? '核心文件不完整'
                                  : state === 'installed'
                                    ? '游戏资源已安装'
                                    : '尚未安装'}
                    </span>
                  </td>
                  <td className="px-3 py-2.5 whitespace-nowrap text-slate-600 dark:text-neutral-300">
                    {formatMemoryDisplay(memoryDisplay)}
                    {memoryDisplay.followsGlobal && memoryDisplay.known && <span className="ml-1 text-slate-400">（全局）</span>}
                  </td>
                  <td className="px-3 py-2.5 whitespace-nowrap text-slate-600 dark:text-neutral-300">
                    {formatJavaRequirement(inst.javaVersion)}
                  </td>
                  <td className="px-3 py-2.5">
                    <div className="flex items-center justify-end gap-1.5">
                      <button
                        type="button"
                        onClick={() => onOpenManageInstance(inst)}
                        className="px-2 py-1 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-200 whitespace-nowrap cursor-pointer"
                        title={`管理实例 ${inst.name}`}
                      >
                        管理
                      </button>
                      <button
                        type="button"
                        onClick={() => onOpenFolder(inst.id)}
                        className="p-1.5 rounded-lg hover:bg-slate-100 dark:hover:bg-neutral-800 text-slate-500 dark:text-neutral-400 cursor-pointer"
                        title={`打开实例 ${inst.name} 的文件夹`}
                        aria-label={`打开实例 ${inst.name} 的文件夹`}
                      >
                        <FolderOpen className="w-3.5 h-3.5" />
                      </button>
                      <button
                        type="button"
                        onClick={() => runPrimaryAction(inst)}
                        disabled={state === 'installing' || locallyLaunching || busy || repairing || (state === 'installed' && !!activeLaunchInstanceId && inst.id !== activeLaunchInstanceId)}
                        className="px-2.5 py-1 rounded-lg bg-emerald-500/15 hover:bg-emerald-500 text-emerald-800 dark:text-emerald-300 hover:text-neutral-950 font-bold whitespace-nowrap transition-colors cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
                        title={state === 'installed' && activeLaunchInstanceId && inst.id !== activeLaunchInstanceId ? '已有其他实例正在运行，退出游戏后才能启动' : `${launchLabel}：${inst.name}`}
                      >
                        {launchLabel}
                      </button>
                      {state === 'installing' && (
                        <button
                          type="button"
                          onClick={() => onCancelInstall(inst)}
                          title="取消安装"
                          aria-label={`取消安装 ${inst.name}`}
                          className="px-2.5 py-1 rounded-lg border border-rose-500/30 text-rose-700 dark:text-rose-300 font-bold whitespace-nowrap transition-colors cursor-pointer hover:bg-rose-500/10"
                        >
                          取消
                        </button>
                      )}
                    </div>
                  </td>
                </tr>
              );
            })}
          </tbody>
        </table>
      </div>
    );
  }
};
