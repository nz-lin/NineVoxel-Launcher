import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { AlertTriangle, CalendarDays, Check, Loader2, RefreshCw, Search, Tag, X } from 'lucide-react';
import { useVersions, type VersionTypeFilter } from '../hooks/useVersions';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../hooks/useModalEscape';
import { listAllVersions } from '../services/version';
import { errorMessage } from '../services/errors';
import { runtimeService } from '../services/runtime';
import type { VersionSummary, VersionType } from '../types/version';

interface VersionSelectorModalProps {
  selectedVersion: string;
  onSelect: (version: string) => void;
  onClose: () => void;
  /** 缺少所需 Java 时前往 Java 管理下载；当前版本会先写回新建实例表单。 */
  onOpenJavaManager?: (major: number) => void;
}

type SelectorTab = 'all' | 'release' | 'snapshot';

const TAB_FILTERS: Record<SelectorTab, VersionTypeFilter> = {
  all: 'release,snapshot,old_beta,old_alpha',
  release: 'release',
  snapshot: 'snapshot',
};

const TABS: Array<{ id: SelectorTab; label: string }> = [
  { id: 'all', label: '全部' },
  { id: 'release', label: '正式版' },
  { id: 'snapshot', label: '快照' },
];

const TYPE_LABELS: Record<VersionType, string> = {
  release: '正式版',
  snapshot: '快照',
  old_beta: '古老 Beta',
  old_alpha: '古老 Alpha',
};

function formatReleaseDate(raw: string): string {
  if (!raw) return '—';
  const date = new Date(raw);
  if (Number.isNaN(date.getTime())) return '—';
  const pad = (value: number) => String(value).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
}

/**
 * 已在当前构建中实际回归验证可启动的 Minecraft 版本。
 *
 * 版本列表为避免逐版本解析版本 JSON，后端不会在列表中计算 compat 四层判定，
 * 未收录的版本仍显示「暂无法判断兼容性」；这里仅标记做过完整启动与覆盖层回归的版本。
 */
const TESTED_COMPATIBLE_VERSIONS = new Set([
  '1.0', '1.1', '1.2.1', '1.2.2', '1.2.3', '1.2.4', '1.2.5', '1.3.1', '1.3.2',
  '1.4.2', '1.4.4', '1.4.5', '1.4.6', '1.4.7', '1.5.1', '1.5.2', '1.6.1', '1.6.2', '1.6.4',
  '1.7.10', '1.12.2', '1.16.5', '1.20.1', '26.3', '26.4', '26.4.1',
]);

function describeCompat(item: VersionSummary): { text: string; ok: boolean } {
  if (TESTED_COMPATIBLE_VERSIONS.has(item.id)) {
    return { text: '已测试可启动', ok: true };
  }
  const compat = item.compat;
  if (!compat || compat.evaluated !== true) {
    if (item.loaderSupport?.known && item.loaderSupport.blocked?.forge === 'forge_legacy_unsupported') {
      return { text: '未支持 Forge 安装', ok: false };
    }
    return { text: '暂无法判断兼容性', ok: false };
  }
  if (compat.launchSupported) return { text: '可启动', ok: true };
  if (compat.installSupported) return { text: '可安装（不可启动）', ok: false };
  if (compat.metadataSupported) return { text: '版本信息不完整', ok: false };
  return { text: '不支持', ok: false };
}

export const VersionSelectorModal: React.FC<VersionSelectorModalProps> = ({
  selectedVersion,
  onSelect,
  onClose,
  onOpenJavaManager,
}) => {
  const catalog = useVersions(200, 'release');
  const [tab, setTab] = useState<SelectorTab>('release');
  const [search, setSearch] = useState('');
  const [pending, setPending] = useState(selectedVersion);
  const [checkingJava, setCheckingJava] = useState(false);
  const [javaNotice, setJavaNotice] = useState<{
    version: string;
    major: number;
    compatibleInstalled: boolean;
    requirementUnknown: boolean;
  } | null>(null);
  /** 当前类型的完整版本目录：搜索时自动拉全量，避免只在首屏 200 条里漏搜老版本。 */
  const [fullCatalog, setFullCatalog] = useState<{ filter: VersionTypeFilter; items: VersionSummary[] } | null>(null);
  const [loadingAll, setLoadingAll] = useState(false);
  const [loadAllError, setLoadAllError] = useState<string | null>(null);
  const fullRequestSeqRef = useRef(0);

  // 作为子选择弹窗优先级高于外层新建弹窗；内部 Java 提示框打开时先关提示框。
  useModalEscape(true, () => {
    if (javaNotice) {
      setJavaNotice(null);
      return;
    }
    onClose();
  }, ESCAPE_LAYER_PRIORITY.subModal);

  const loadFullCatalog = useCallback(async (filter: VersionTypeFilter) => {
    const seq = ++fullRequestSeqRef.current;
    setLoadingAll(true);
    setLoadAllError(null);
    try {
      const items = await listAllVersions(filter);
      if (fullRequestSeqRef.current === seq) setFullCatalog({ filter, items });
    } catch (cause) {
      if (fullRequestSeqRef.current === seq) setLoadAllError(errorMessage(cause));
    } finally {
      if (fullRequestSeqRef.current === seq) setLoadingAll(false);
    }
  }, []);

  const isSearching = search.trim().length > 0;
  const hasFullCatalog = fullCatalog !== null && fullCatalog.filter === catalog.typeFilter;
  const sourceItems = hasFullCatalog && fullCatalog ? fullCatalog.items : catalog.items;
  const hasMoreToLoad = !hasFullCatalog && (catalog.total ?? sourceItems.length) > sourceItems.length;

  useEffect(() => {
    if (!isSearching || hasFullCatalog) return undefined;
    const timer = window.setTimeout(() => {
      void loadFullCatalog(catalog.typeFilter);
    }, 220);
    return () => window.clearTimeout(timer);
  }, [isSearching, hasFullCatalog, catalog.typeFilter, loadFullCatalog]);

  const filtered = useMemo(() => {
    const keyword = search.trim().toLowerCase();
    if (!keyword) return sourceItems;
    return sourceItems.filter((item) => item.id.toLowerCase().includes(keyword));
  }, [sourceItems, search]);

  const switchTab = (next: SelectorTab) => {
    fullRequestSeqRef.current += 1;
    setLoadingAll(false);
    setLoadAllError(null);
    setTab(next);
    catalog.setTypeFilter(TAB_FILTERS[next]);
  };

  const inspectJavaThenSelect = async () => {
    if (!pending || checkingJava) return;
    setCheckingJava(true);
    setJavaNotice(null);
    let notice: typeof javaNotice = null;
    try {
      const requirement = await runtimeService.resolveRequirement(pending);
      if (requirement.major > 0) {
        let compatibleInstalled = false;
        try {
          const runtimes = await runtimeService.list();
          compatibleInstalled = runtimes.items.some((item) => item.compatible && item.majorVersion === requirement.major);
        } catch {
          // Java 列表读取失败不应阻止用户选择版本；提示仍会说明所需大版本。
        }
        // 已有兼容 Java 时直接选中，不再弹确认框挡一步。只有明确缺少对应大版本
        // 才提示安装/指定入口；元数据读取失败（无法确认要求）同样不拦截选择。
        if (!compatibleInstalled) {
          notice = {
            version: pending,
            major: requirement.major,
            compatibleInstalled: false,
            requirementUnknown: false,
          };
        }
      }
    } catch {
      // 元数据/网络暂不可用时不伪造 Java 需求，也不弹框拦截选择。
    } finally {
      setCheckingJava(false);
    }
    if (notice) {
      setJavaNotice(notice);
      return;
    }
    onSelect(pending);
    onClose();
  };

  /** 前往 Java 管理：保留已选版本与新建实例草稿，再由上层打开并预选下载项。 */
  const openJavaManagerForMissing = () => {
    const selected = javaNotice?.version || pending;
    if (!selected) return;
    onSelect(selected);
    if (javaNotice?.major && javaNotice.major > 0) {
      onOpenJavaManager?.(javaNotice.major);
    }
    onClose();
  };

  return (
    <div className="fixed inset-0 z-[60] flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
      <div className="w-full max-w-2xl max-h-[85vh] bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl flex flex-col overflow-hidden">
        <div className="px-5 py-4 border-b border-slate-200 dark:border-neutral-700 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/60">
          <div>
            <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100">选择 Minecraft 版本</h3>
            <p className="mt-0.5 text-xs text-slate-500 dark:text-neutral-400">
              数据来自官方版本列表
            </p>
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="关闭版本选择器"
            className="p-1.5 rounded-lg text-slate-400 hover:text-slate-800 dark:hover:text-white hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <div className="px-5 py-3 border-b border-slate-200 dark:border-neutral-700 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-1.5">
              {TABS.map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={() => switchTab(item.id)}
                  className={`px-3 py-1.5 rounded-lg text-xs font-medium border transition-colors cursor-pointer ${
                    tab === item.id
                      ? 'bg-emerald-500/10 border-emerald-500/40 text-emerald-700 dark:text-emerald-400 font-bold'
                      : 'border-slate-200 dark:border-neutral-700 text-slate-600 dark:text-neutral-400 hover:bg-slate-100 dark:hover:bg-neutral-800'
                  }`}
                >
                  {item.label}
                </button>
              ))}
            </div>
            <button
              type="button"
              onClick={() => {
                setFullCatalog(null);
                catalog.reload({ forceRefresh: true });
                if (isSearching) void loadFullCatalog(catalog.typeFilter);
              }}
              disabled={catalog.loading}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg text-xs font-medium border border-slate-200 dark:border-neutral-700 text-slate-700 dark:text-neutral-300 hover:bg-slate-100 dark:hover:bg-neutral-800 disabled:opacity-50 transition-colors cursor-pointer"
            >
              {catalog.loading ? <Loader2 className="w-3.5 h-3.5 animate-spin" /> : <RefreshCw className="w-3.5 h-3.5" />}
              刷新列表
            </button>
          </div>

          <div className="relative">
            <Search className="w-4 h-4 text-slate-400 dark:text-neutral-400 absolute left-3 top-1/2 -translate-y-1/2" />
            <input
              value={search}
              onChange={(event) => setSearch(event.target.value)}
              placeholder="搜索版本号，例如 1.21.4 或 25w02a"
              className="w-full pl-9 pr-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-600 text-xs text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500"
            />
          </div>
          {catalog.stale && catalog.items.length > 0 && (
            <p className="text-xs text-amber-600 dark:text-amber-400">当前显示的是缓存版本列表，安装仍需联网获取缺失文件。</p>
          )}
        </div>

        <div className="flex-1 overflow-y-auto min-h-[240px]">
          {catalog.errorCode ? (
            <div className="p-5">
              <div className="rounded-xl border border-rose-500/30 bg-rose-500/5 p-4 text-xs">
                <div className="flex items-center gap-2 font-semibold text-rose-600 dark:text-rose-400">
                  <AlertTriangle className="w-4 h-4" />
                  读取版本列表失败（{catalog.errorCode}）
                </div>
                <p className="mt-1.5 text-slate-600 dark:text-neutral-400">{catalog.errorMessage}</p>
              </div>
            </div>
          ) : catalog.loading && catalog.items.length === 0 ? (
            <div className="p-5 space-y-2">
              {Array.from({ length: 6 }).map((_, index) => (
                <div key={index} className="h-10 rounded-lg bg-slate-100 dark:bg-neutral-800/60 animate-pulse" />
              ))}
            </div>
          ) : filtered.length === 0 ? (
            <div className="p-10 text-center text-xs text-slate-500 dark:text-neutral-400">
              {loadingAll
                ? '正在加载全部版本…'
                : loadAllError
                  ? '加载全部版本失败，请点击下方重试。'
                  : isSearching
                    ? `没有找到匹配「${search.trim()}」的版本。`
                    : '当前分类下没有版本。'}
            </div>
          ) : (
            <ul className="divide-y divide-slate-100 dark:divide-neutral-800">
              {filtered.map((item) => {
                const active = pending === item.id;
                const compat = describeCompat(item);
                return (
                  <li key={item.id}>
                    <button
                      type="button"
                      onClick={() => setPending(item.id)}
                      className={`w-full px-5 py-3 text-left flex items-center gap-3 transition-colors cursor-pointer ${
                        active ? 'bg-emerald-500/10' : 'hover:bg-slate-50 dark:hover:bg-neutral-800/40'
                      }`}
                    >
                      <span className={`w-4 h-4 rounded-full border flex items-center justify-center shrink-0 ${
                        active ? 'border-emerald-500 bg-emerald-500 text-neutral-950' : 'border-slate-300 dark:border-neutral-600'
                      }`}>
                        {active && <Check className="w-3 h-3" />}
                      </span>
                      <span className="font-mono text-sm font-semibold text-slate-900 dark:text-neutral-100 min-w-0 truncate">
                        {item.id}
                      </span>
                      <span className="inline-flex items-center gap-1 text-xs text-slate-600 dark:text-neutral-400">
                        <Tag className="w-3 h-3" />
                        {TYPE_LABELS[item.type] ?? item.type}
                      </span>
                      <span className="inline-flex items-center gap-1 text-xs text-slate-500 dark:text-neutral-400">
                        <CalendarDays className="w-3 h-3" />
                        {formatReleaseDate(item.releaseTime)}
                      </span>
                      <span
                        title={item.loaderSupport?.blocked?.forge === 'forge_legacy_unsupported'
                          ? '该版本仍可安装原版，暂不支持 Forge 安装'
                          : undefined}
                        className={`ml-auto text-[11px] px-2 py-0.5 rounded-md border shrink-0 ${
                          compat.ok
                            ? 'border-emerald-500/40 text-emerald-700 dark:text-emerald-400 bg-emerald-500/10'
                            : 'border-slate-200 dark:border-neutral-700 text-slate-500 dark:text-neutral-400'
                      }`}>
                        {compat.text}
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          )}
        </div>

        <div className="px-5 py-2 border-t border-slate-100 dark:border-neutral-800 bg-slate-50/70 dark:bg-neutral-950/40 flex items-center justify-between gap-2 text-xs text-slate-500 dark:text-neutral-400">
          <span>
            {loadingAll
              ? '正在加载完整版本列表…'
              : isSearching
                ? (hasFullCatalog ? `已检索全部 ${sourceItems.length} 个版本，匹配 ${filtered.length} 个` : '正在加载全部版本…')
                : hasFullCatalog
                  ? `共 ${sourceItems.length} 个版本`
                  : `已显示 ${sourceItems.length} / ${catalog.total ?? sourceItems.length} 个版本`}
          </span>
          {loadAllError && !loadingAll ? (
            <button type="button" onClick={() => void loadFullCatalog(catalog.typeFilter)} className="text-rose-600 dark:text-rose-400 font-semibold hover:underline cursor-pointer">
              加载失败，点击重试
            </button>
          ) : !isSearching && !hasFullCatalog && !loadingAll ? (
            <button type="button" onClick={() => void loadFullCatalog(catalog.typeFilter)} className="px-2.5 py-1 rounded-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 text-slate-700 dark:text-neutral-200 font-semibold hover:border-emerald-500/50 cursor-pointer">
              加载全部
            </button>
          ) : null}
        </div>

        <div className="px-5 py-3 border-t border-slate-200 dark:border-neutral-700 bg-slate-50 dark:bg-neutral-950/60 flex items-center justify-between gap-3">
          <span className="text-xs text-slate-500 dark:text-neutral-400 font-mono">
            {pending ? `已选择：${pending}` : '尚未选择版本'}
          </span>
          <div className="flex items-center gap-2">
            <button
              type="button"
              onClick={onClose}
              className="px-3 py-1.5 rounded-lg text-xs font-semibold text-slate-700 dark:text-neutral-300 hover:bg-slate-200 dark:hover:bg-neutral-800 transition-colors cursor-pointer"
            >
              取消
            </button>
            <button
              type="button"
              disabled={!pending || checkingJava}
              onClick={() => void inspectJavaThenSelect()}
              className="px-4 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
            >
              {checkingJava ? '正在检查 Java 要求…' : '使用此版本'}
            </button>
          </div>
        </div>
      </div>
      {javaNotice && (
        <div className="fixed inset-0 z-[70] flex items-center justify-center p-4 bg-black/55" role="presentation">
          <section
            role="alertdialog"
            aria-modal="true"
            aria-labelledby="version-java-requirement-title"
            className="w-full max-w-md rounded-2xl border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 p-5 shadow-2xl"
          >
            <h4 id="version-java-requirement-title" className="text-sm font-bold text-slate-900 dark:text-neutral-100">
              {javaNotice.requirementUnknown ? '暂时无法确认 Java 要求' : `Minecraft ${javaNotice.version} 需要 Java ${javaNotice.major}`}
            </h4>
            <p className="mt-2 text-xs leading-relaxed text-slate-600 dark:text-neutral-400">
              {javaNotice.requirementUnknown
                ? '暂时无法读取该版本信息。你可以继续选择；开始安装前请确认网络可用。'
                : javaNotice.compatibleInstalled
                  ? `已找到兼容的 Java ${javaNotice.major}。选择该版本后可以继续创建实例。`
                  : `当前没有检测到 Java ${javaNotice.major}。请前往 Java 管理下载对应版本；安装完成后回到这里，再次选择该版本即可继续。`}
            </p>
            <div className="mt-5 flex justify-end gap-2">
              <button type="button" onClick={() => setJavaNotice(null)} className="px-3 py-2 rounded-lg text-xs font-semibold text-slate-700 dark:text-neutral-300 hover:bg-slate-100 dark:hover:bg-neutral-800">
                返回选择
              </button>
              <button type="button" onClick={openJavaManagerForMissing} className="px-4 py-2 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs">
                前往 Java 管理下载
              </button>
            </div>
          </section>
        </div>
      )}
    </div>
  );
};
