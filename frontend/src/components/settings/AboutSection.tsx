import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertCircle,
  ExternalLink,
  FileText,
  Info,
  Package,
  RefreshCw,
  X,
} from 'lucide-react';
import { fetchLegalOverview } from '../../services/legal';
import { openExternalUrl } from '../../services/window';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../../hooks/useModalEscape';
import type { LegalComponent, LegalDocument, LegalOverview } from '../../types/legal';

/**
 * 「关于与许可」设置子菜单：
 * - 第一张卡片展示应用名、真实版本号、版权行，并提供项目 LICENSE 与第三方声明入口；
 * - 第二张卡片按 Go / 前端 / Java 分组展示第三方组件、版本、许可标识与逐文件许可查看；
 * - 底部说明区给出非官方声明与 Microsoft Edge WebView2 引导程序说明；
 * - 任意许可入口都在应用内弹窗展示全文，支持 Esc 与点击遮罩关闭。
 *
 * 组件只在设置页签切到「关于与许可」时由 SettingsView 挂载，因此 mount 即拉取一次快照；
 * 许可数据全部来自后端嵌入文件，前端不写死任何组件或许可文本。
 */

/** 组件分组的固定展示顺序；未登记的分组按首次出现顺序追加在后面。 */
const GROUP_ORDER = ['go', 'frontend', 'java'] as const;

/** 分组标识到中文标题的映射；后端新增分组时回退展示原始 group 值。 */
const GROUP_LABELS: Record<string, string> = {
  go: 'Go 模块',
  frontend: '前端运行时',
  java: 'Java Agent',
};

/** 项目 MIT 许可文档的固定路径（与后端 LegalDocument.Path 对齐）。 */
const PROJECT_LICENSE_PATH = 'LICENSE';

/** 第三方声明文档的固定路径。 */
const NOTICES_PATH = 'THIRD_PARTY_NOTICES.md';

/** 项目许可入口按钮文案；弹窗标题仍以后端文档 title 为准。 */
const PROJECT_LICENSE_LABEL = 'NineVoxel Launcher 许可（MIT）';

/** 第三方声明入口按钮文案。 */
const NOTICES_LABEL = '第三方声明';

/** WebView2 分发说明官方链接，与 THIRD_PARTY_NOTICES.md 中引用保持一致。 */
const WEBVIEW2_DISTRIBUTION_URL =
  'https://learn.microsoft.com/microsoft-edge/webview2/concepts/distribution';

export interface AboutSectionProps {
  /** 当前启动器版本号；缺失时版本位置显示 v—，不写死假版本。 */
  appVersion?: string;
}

/** 分组后的组件列表，供第二张卡片顺序渲染。 */
interface ComponentGroup {
  /** 分组原始标识。 */
  group: string;
  /** 分组中文标题。 */
  label: string;
  /** 该分组下的组件（保持后端清单顺序）。 */
  items: LegalComponent[];
}

/**
 * 取文件路径的最后一段作为短标签。
 *
 * @param filePath 许可文件相对路径
 * @returns 文件名（含扩展名）；路径为空时回退空字符串
 */
function baseName(filePath: string): string {
  const segments = filePath.split('/');
  return segments[segments.length - 1] ?? filePath;
}

/**
 * 计算组件某个许可文件的按钮标签。
 *
 * 优先去掉 `licenses/<group>/<组件名>/` 前缀、保留组件目录内的相对路径，
 * 以区分 Wails v3 这类多个子目录下同名 LICENSE 的情况（如
 * internal/go-common-file-dialog/LICENSE）；前缀不匹配时退回文件名。
 *
 * @param component 所属组件
 * @param filePath 许可文件相对路径
 * @returns 按钮上展示的可读短标签
 */
function licenseFileLabel(component: LegalComponent, filePath: string): string {
  const prefix = `licenses/${component.group}/${component.name}/`;
  if (filePath.startsWith(prefix) && filePath.length > prefix.length) {
    return filePath.slice(prefix.length);
  }
  return baseName(filePath);
}

/**
 * 按固定分组顺序归组组件；未知分组追加在已知分组之后。
 *
 * @param components 后端返回的扁平组件清单
 * @returns 有序分组数组
 */
function groupComponents(components: LegalComponent[]): ComponentGroup[] {
  const buckets = new Map<string, LegalComponent[]>();
  for (const component of components) {
    const list = buckets.get(component.group);
    if (list) {
      list.push(component);
    } else {
      buckets.set(component.group, [component]);
    }
  }
  const knownKeys = GROUP_ORDER.filter((key) => buckets.has(key));
  const extraKeys = [...buckets.keys()].filter(
    (key) => !(GROUP_ORDER as readonly string[]).includes(key),
  );
  return [...knownKeys, ...extraKeys].map((group) => ({
    group,
    label: GROUP_LABELS[group] ?? group,
    items: buckets.get(group) ?? [],
  }));
}

/** 许可全文弹窗：头部标题与相对路径，正文等宽字体内部滚动，Esc/遮罩关闭。 */
interface LicenseDocumentModalProps {
  /** 当前打开的许可文档。 */
  document: LegalDocument;
  /** 关闭弹窗回调。 */
  onClose: () => void;
}

const LicenseDocumentModal: React.FC<LicenseDocumentModalProps> = ({ document, onClose }) => {
  const closeButtonRef = useRef<HTMLButtonElement>(null);

  // 打开时把焦点落到关闭按钮，方便键盘用户立即退出；Esc 由父组件统一注册。
  useEffect(() => {
    closeButtonRef.current?.focus();
  }, []);

  return (
    <div
      className="fixed inset-0 z-[60] flex items-center justify-center p-4 bg-black/60 dark:bg-black/75 backdrop-blur-sm"
      onClick={(event) => {
        // 只有直接点击遮罩本身才关闭，点击弹窗内部（含正文选择）不关闭。
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div
        role="dialog"
        aria-modal="true"
        aria-label={document.title}
        className="w-full max-w-3xl max-h-[80vh] flex flex-col overflow-hidden rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 shadow-2xl"
      >
        <div className="flex items-start justify-between gap-4 px-5 py-4 border-b border-slate-200 dark:border-neutral-700">
          <div className="min-w-0">
            <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 break-words">
              {document.title}
            </h3>
            <p className="mt-1 text-[11px] font-mono text-slate-400 dark:text-neutral-500 break-all">
              {document.path}
            </p>
          </div>
          <button
            ref={closeButtonRef}
            type="button"
            onClick={onClose}
            aria-label="关闭许可全文"
            className="shrink-0 p-1.5 rounded-lg text-slate-400 hover:text-slate-800 dark:hover:text-white hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
          >
            <X className="w-4 h-4" aria-hidden="true" />
          </button>
        </div>
        <div className="flex-1 overflow-y-auto px-5 py-4">
          <pre className="whitespace-pre-wrap break-words font-mono text-xs leading-relaxed text-slate-700 dark:text-neutral-300">
            {document.content}
          </pre>
        </div>
      </div>
    </div>
  );
};

/** 单个第三方组件行：名称、版本、许可标识、补充说明与许可文件入口。 */
interface ComponentRowProps {
  /** 组件数据。 */
  component: LegalComponent;
  /** 按 path 索引的许可文档，用于过滤掉后端未提供全文的文件。 */
  documentsByPath: Map<string, LegalDocument>;
  /** 打开指定路径许可文档的回调。 */
  onOpenDocument: (path: string) => void;
}

const ComponentRow: React.FC<ComponentRowProps> = ({
  component,
  documentsByPath,
  onOpenDocument,
}) => {
  /** 仅渲染能在 documents 中找到全文的许可文件，避免点开空白弹窗。 */
  const availableFiles = component.licenseFiles.filter((path) => documentsByPath.has(path));
  /** 多个许可文件时逐个给出可读按钮；单个文件只显示一个「查看许可」按钮。 */
  const multipleFiles = availableFiles.length > 1;
  /** 组件声明了文件但后端没有对应文档时，给出禁用入口而不是静默消失。 */
  const missingFiles = component.licenseFiles.length > 0 && availableFiles.length === 0;

  return (
    <li className="p-3 rounded-xl border border-slate-200 dark:border-neutral-700 bg-slate-50/70 dark:bg-neutral-950/50">
      <div className="flex flex-col gap-2.5 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0 flex-1">
          <p className="text-xs font-semibold text-slate-900 dark:text-neutral-100 break-all">
            {component.name}
          </p>
          <div className="mt-1.5 flex flex-wrap items-center gap-x-2 gap-y-1">
            {component.version && (
              <span className="font-mono text-[11px] text-slate-500 dark:text-neutral-400">
                {component.version}
              </span>
            )}
            <span className="inline-flex items-center rounded-full border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 px-1.5 py-px font-mono text-[10px] leading-4 text-slate-600 dark:text-neutral-300">
              {component.license || '许可未标注'}
            </span>
          </div>
          {component.note && (
            <p className="mt-1.5 text-[11px] leading-relaxed text-slate-500 dark:text-neutral-400">
              {component.note}
            </p>
          )}
        </div>

        <div className="flex flex-wrap gap-1.5 sm:justify-end shrink-0">
          {multipleFiles &&
            availableFiles.map((path) => (
              <button
                key={path}
                type="button"
                onClick={() => onOpenDocument(path)}
                aria-label={`查看 ${component.name} 的许可文件：${licenseFileLabel(component, path)}`}
                className="inline-flex items-center gap-1 rounded-lg border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 px-2 py-1 text-[11px] font-medium text-slate-600 dark:text-neutral-300 hover:border-emerald-400/60 hover:text-emerald-700 dark:hover:text-emerald-300 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
              >
                <FileText className="w-3 h-3 shrink-0" aria-hidden="true" />
                <span className="max-w-[200px] truncate">{licenseFileLabel(component, path)}</span>
              </button>
            ))}

          {!multipleFiles && availableFiles.length === 1 && (
            <button
              type="button"
              onClick={() => onOpenDocument(availableFiles[0] as string)}
              aria-label={`查看 ${component.name} 的许可文件`}
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 px-2 py-1 text-[11px] font-medium text-slate-600 dark:text-neutral-300 hover:border-emerald-400/60 hover:text-emerald-700 dark:hover:text-emerald-300 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
            >
              <FileText className="w-3.5 h-3.5" aria-hidden="true" />
              查看许可
            </button>
          )}

          {missingFiles && (
            <button
              type="button"
              disabled
              title="许可全文尚未随程序提供"
              className="inline-flex items-center gap-1 rounded-lg border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 px-2 py-1 text-[11px] font-medium text-slate-400 dark:text-neutral-500 cursor-not-allowed"
            >
              <FileText className="w-3.5 h-3.5" aria-hidden="true" />
              许可文本暂不可用
            </button>
          )}
        </div>
      </div>
    </li>
  );
};

/** 「关于与许可」页签主体。 */
export const AboutSection: React.FC<AboutSectionProps> = ({ appVersion }) => {
  const [overview, setOverview] = useState<LegalOverview | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadFailed, setLoadFailed] = useState(false);
  /** 当前打开的许可文档路径；null 表示弹窗关闭。 */
  const [activePath, setActivePath] = useState<string | null>(null);

  /** 请求序号：只接受最后一次请求的结果，避免重试与旧请求乱序覆盖。 */
  const requestSeqRef = useRef(0);
  /** 组件卸载后不再写状态。 */
  const mountedRef = useRef(true);

  /** 拉取许可快照；首次挂载与点击重试共用。 */
  const loadOverview = useCallback(async () => {
    const seq = ++requestSeqRef.current;
    setLoading(true);
    setLoadFailed(false);
    try {
      const data = await fetchLegalOverview();
      if (!mountedRef.current || seq !== requestSeqRef.current) return;
      setOverview(data);
    } catch {
      // service 已把底层异常归一化为 AppError；界面只展示友好说明，不直接渲染错误细节。
      if (!mountedRef.current || seq !== requestSeqRef.current) return;
      setLoadFailed(true);
    } finally {
      if (mountedRef.current && seq === requestSeqRef.current) {
        setLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadOverview();
    return () => {
      mountedRef.current = false;
    };
  }, [loadOverview]);

  /** 按 path 索引文档，供按钮可用性判断与弹窗查找。 */
  const documentsByPath = useMemo(() => {
    const map = new Map<string, LegalDocument>();
    for (const document of overview?.documents ?? []) {
      map.set(document.path, document);
    }
    return map;
  }, [overview]);

  /** 组件按固定分组归组；加载成功前为空数组。 */
  const groups = useMemo(() => groupComponents(overview?.components ?? []), [overview]);

  /** 当前弹窗文档；路径在文档表中缺失时视为无弹窗。 */
  const activeDocument = activePath ? documentsByPath.get(activePath) ?? null : null;

  /** 版本号只来自运行时信息，缺失时如实显示占位符。 */
  const versionText = appVersion ? `v${appVersion}` : 'v—';

  /** 打开指定路径文档；文档不存在时忽略（入口按钮已按可用性禁用）。 */
  const openDocument = useCallback(
    (path: string) => {
      if (documentsByPath.has(path)) setActivePath(path);
    },
    [documentsByPath],
  );

  /** 关闭许可弹窗。 */
  const closeDocument = useCallback(() => setActivePath(null), []);

  // 许可弹窗打开期间注册 Esc 层（modal=50）；关闭后自动从层级栈移除。
  useModalEscape(activeDocument !== null, closeDocument, ESCAPE_LAYER_PRIORITY.modal);

  /** 项目级入口是否可用：快照加载成功且对应文档存在。 */
  const projectLicenseReady = documentsByPath.has(PROJECT_LICENSE_PATH);
  const noticesReady = documentsByPath.has(NOTICES_PATH);

  return (
    <>
      {/* 第一张卡片：应用信息与项目级许可入口（版本号不依赖许可服务，始终展示）。 */}
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-start gap-3">
          <div className="w-10 h-10 rounded-xl bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 flex items-center justify-center shrink-0">
            <Info className="w-5 h-5" aria-hidden="true" />
          </div>
          <div className="min-w-0">
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">
              关于 NineVoxel Launcher
            </h2>
            <p className="mt-1 text-xs leading-relaxed text-slate-500 dark:text-neutral-400">
              面向 Minecraft Java 版的跨平台启动器，提供独立实例隔离、下载源切换、Java
              运行时管理与游戏内覆盖等能力。
            </p>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <div className="rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 px-3.5 py-3">
            <p className="text-[11px] text-slate-400 dark:text-neutral-500">当前版本</p>
            <p className="mt-0.5 text-sm font-bold font-mono text-slate-900 dark:text-neutral-100">
              {versionText}
            </p>
          </div>
          <div className="rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 px-3.5 py-3">
            <p className="text-[11px] text-slate-400 dark:text-neutral-500">版权</p>
            <p className="mt-0.5 text-xs font-semibold text-slate-700 dark:text-neutral-300">
              Copyright (c) 2026 NineVoxel
            </p>
          </div>
        </div>

        <div className="flex flex-wrap gap-2">
          <button
            type="button"
            disabled={!projectLicenseReady}
            onClick={() => openDocument(PROJECT_LICENSE_PATH)}
            className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 disabled:opacity-50 disabled:cursor-not-allowed px-3 py-2 text-xs font-bold text-neutral-950 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
          >
            <FileText className="w-3.5 h-3.5" aria-hidden="true" />
            {PROJECT_LICENSE_LABEL}
          </button>
          <button
            type="button"
            disabled={!noticesReady}
            onClick={() => openDocument(NOTICES_PATH)}
            className="inline-flex items-center gap-1.5 rounded-lg border border-slate-200 dark:border-neutral-700 bg-white dark:bg-neutral-900 hover:border-emerald-400/60 hover:text-emerald-700 dark:hover:text-emerald-300 disabled:opacity-50 disabled:cursor-not-allowed px-3 py-2 text-xs font-semibold text-slate-700 dark:text-neutral-300 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
          >
            <FileText className="w-3.5 h-3.5" aria-hidden="true" />
            {NOTICES_LABEL}
          </button>
        </div>
      </div>

      {/* 第二张卡片：第三方组件与许可，加载/失败/成功三态只作用于本卡片内容。 */}
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Package className="w-5 h-5 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">
              第三方组件与许可
            </h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">
              随启动器分发的开源组件及其许可文本，可逐份查看全文
            </p>
          </div>
        </div>

        {loading && (
          <div className="flex items-center gap-2.5 rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 px-4 py-6 text-xs text-slate-500 dark:text-neutral-400">
            <RefreshCw className="w-4 h-4 animate-spin" aria-hidden="true" />
            正在加载第三方组件与许可信息…
          </div>
        )}

        {!loading && loadFailed && (
          <div
            role="alert"
            className="flex flex-col items-start gap-3 rounded-xl border border-rose-200 dark:border-rose-900/60 bg-rose-50/70 dark:bg-rose-500/5 px-4 py-5"
          >
            <div className="flex items-center gap-2 text-xs font-medium text-rose-600 dark:text-rose-400">
              <AlertCircle className="w-4 h-4 shrink-0" aria-hidden="true" />
              许可信息暂时无法加载，请稍后重试。
            </div>
            <button
              type="button"
              onClick={() => void loadOverview()}
              className="inline-flex items-center gap-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 px-3 py-1.5 text-xs font-bold text-neutral-950 transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
            >
              <RefreshCw className="w-3.5 h-3.5" aria-hidden="true" />
              重试
            </button>
          </div>
        )}

        {!loading && !loadFailed && groups.length === 0 && (
          <div className="rounded-xl bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 px-4 py-6 text-xs text-slate-500 dark:text-neutral-400">
            暂未获取到第三方组件清单。
          </div>
        )}

        {!loading && !loadFailed && groups.length > 0 && (
          <div className="space-y-5">
            {groups.map((group) => (
              <section key={group.group}>
                <h3 className="mb-2 flex items-center gap-2 text-xs font-bold text-slate-900 dark:text-neutral-100">
                  <Package className="w-3.5 h-3.5 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
                  <span>{group.label}</span>
                  <span className="font-normal text-slate-400 dark:text-neutral-500">
                    （{group.items.length}）
                  </span>
                </h3>
                <ul className="space-y-2">
                  {group.items.map((component) => (
                    <ComponentRow
                      key={component.id}
                      component={component}
                      documentsByPath={documentsByPath}
                      onOpenDocument={openDocument}
                    />
                  ))}
                </ul>
              </section>
            ))}
          </div>
        )}
      </div>

      {/* 第三张卡片：非官方声明与 WebView2 引导程序说明（静态内容，不依赖许可快照）。 */}
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-3 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Info className="w-5 h-5 text-emerald-600 dark:text-emerald-400" aria-hidden="true" />
          <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">说明</h2>
        </div>
        <div className="space-y-2.5 text-xs leading-relaxed text-slate-500 dark:text-neutral-400">
          <p>
            NineVoxel Launcher 是社区开发的非官方第三方启动器，与 Mojang Studios、Microsoft
            或 Minecraft 官方没有关联，也未获得其背书或授权。
          </p>
          <p>
            Windows 安装包内含 Microsoft Edge WebView2 Runtime 引导程序（
            <span className="font-mono">MicrosoftEdgeWebview2Setup.exe</span>
            ），仅在系统缺少 WebView2 运行时时由安装程序调用；该引导程序为微软专有软件，按
            Microsoft WebView2 许可条款使用，不列入开源许可清单。
          </p>
          <p className="flex flex-wrap items-center gap-x-1.5 gap-y-1">
            <span>官方分发说明：</span>
            <a
              href={WEBVIEW2_DISTRIBUTION_URL}
              onClick={(event) => {
                // 与项目其他外链一致：交给系统浏览器打开，避免应用内 WebView 拦截导航。
                event.preventDefault();
                void openExternalUrl(WEBVIEW2_DISTRIBUTION_URL);
              }}
              className="inline-flex items-center gap-1 font-semibold text-emerald-700 dark:text-emerald-400 hover:underline focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 rounded"
            >
              Microsoft WebView2 分发说明
              <ExternalLink className="w-3 h-3" aria-hidden="true" />
            </a>
            <span className="font-mono text-[11px] text-slate-400 dark:text-neutral-500 break-all">
              {WEBVIEW2_DISTRIBUTION_URL}
            </span>
          </p>
        </div>
      </div>

      {activeDocument && (
        <LicenseDocumentModal document={activeDocument} onClose={closeDocument} />
      )}
    </>
  );
};
