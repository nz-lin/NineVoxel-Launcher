import { errorMessage } from '../services/errors'
import React, { useEffect, useState } from 'react';
import {
  X,
  Package,
  Save,
  Trash2,
  FolderOpen,
  Sliders,
  CheckCircle2,
  Layers,
  ArrowUp,
  ArrowDown,
  RefreshCw,
  Plus,
  AlertTriangle,
  Download,
  Sun,
  Palette,
  FileJson
} from 'lucide-react';
import {
  Instance,
  LoaderType,
  JavaRuntime,
  InstanceGroup
} from '../types/launcher';
import type { ContentItem, ContentKind, InstanceContent } from '../types/content';
import { AppSelect } from './AppSelect';
import { ConfirmDialog } from './ConfirmDialog';
import { instanceService } from '../services/instance';
import { contentService } from '../services/content';
import { useModalEscape } from '../hooks/useModalEscape';
import { ContentToolsPanel } from './ContentToolsPanel';
import { pickJavaExecutable } from '../services/launch';
import { useLoaderAvailability, useLoaderVersions } from '../hooks/useLoaderVersions';
import { useInstanceContent } from '../hooks/useInstanceContent';
import {
  MOD_LOADER_OPTIONS,
  isModLoaderType,
  loaderDisplayName,
  type ModLoaderType
} from '../types/loader';

export type InstanceDetailTab = 'loaders' | 'mods' | 'shaders' | 'resourcepacks' | 'saves' | 'patch' | 'settings';

interface InstanceDetailModalProps {
  /** 当前要管理的实例；组件只在实例存在时挂载，因此这里是必填。 */
  instance: Instance;
  /** 打开时默认展示的页签；“去修复”入口传 loaders 直达校验修复按钮。 */
  initialTab?: InstanceDetailTab;
  onClose: () => void;
  onUpdateInstance: (updated: Instance) => Promise<void>;
  onInstanceChanged: (updated: Instance) => void;
  onOpenFolder: (path: string) => void;
  /** 超出修复能力时的重新安装入口；未传时不展示该按钮。 */
  onReinstallInstance?: (instance: Instance) => void;
  javaRuntimes: JavaRuntime[];
  groups: InstanceGroup[];
  defaultGroup: string;
  /** 跳转到模组工坊并预选内容类别。 */
  onOpenContentHub: (kind: ContentKind) => void;
  /** 该实例是否正在运行或启动中；运行期间所有写入入口必须在前端直接禁用。 */
  running?: boolean;
  /** 物理内存总量（MB），用于给实例自定义内存封顶；未知时不做物理上限约束。 */
  totalMemoryMb?: number;
}

/** 把后端返回的字节数格式化为适合列表展示的紧凑单位。 */
const formatContentBytes = (bytes: number): string => {
  if (!Number.isFinite(bytes) || bytes <= 0) return '—';
  if (bytes >= 1024 * 1024) return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
  if (bytes >= 1024) return `${(bytes / 1024).toFixed(0)} KB`;
  return `${bytes} B`;
};

/**
 * 内容来源与对账状态徽标：区分启动器安装、本地导入、已修改、文件损坏与未识别，
 * 并在存在平台项目信息时展示 projectId / versionId。
 */
const ContentSourceBadges: React.FC<{ item: ContentItem }> = ({ item }) => {
  const origin = item.origin ?? (item.source === 'modrinth' ? 'launcher' : 'imported')
  const originLabel = origin === 'launcher' ? '启动器安装' : origin === 'imported' ? '本地导入' : '未识别'
  const originClass = origin === 'launcher'
    ? 'text-emerald-700 dark:text-emerald-400 bg-emerald-500/10 border-emerald-500/30'
    : origin === 'imported'
      ? 'text-sky-700 dark:text-sky-300 bg-sky-500/10 border-sky-500/30'
      : 'text-slate-600 dark:text-neutral-300 bg-slate-500/10 border-slate-400/30'
  return (
    <>
      <span title={`内容来源：${originLabel}`} className={`text-[10px] font-semibold border px-1.5 py-0.5 rounded ${originClass}`}>
        {originLabel}
      </span>
      {item.status === 'modified' && (
        <span title="文件内容与安装时索引不一致（大小变化）" className="text-[10px] font-semibold text-amber-700 dark:text-amber-400 bg-amber-500/10 border border-amber-500/30 px-1.5 py-0.5 rounded">
          已修改
        </span>
      )}
      {item.status === 'damaged' && (
        <span title="文件哈希与索引不一致或无法读取，建议重新安装" className="text-[10px] font-semibold text-rose-700 dark:text-rose-300 bg-rose-500/10 border border-rose-500/30 px-1.5 py-0.5 rounded">
          文件损坏
        </span>
      )}
      {(item.status === 'unrecognized' || (origin === 'imported' && !item.projectId)) && (
        <span title="尚未通过 Modrinth 哈希接口识别项目；可点击“识别本地内容”" className="text-[10px] font-semibold text-slate-600 dark:text-neutral-300 bg-slate-500/10 border border-slate-400/30 px-1.5 py-0.5 rounded">
          未识别
        </span>
      )}
      {item.projectId && (
        <span title={`projectId: ${item.projectId}${item.versionId ? `\nversionId: ${item.versionId}` : ''}`} className="text-[10px] font-mono text-slate-500 dark:text-neutral-400 bg-slate-100 dark:bg-neutral-800 px-1.5 py-0.5 rounded break-all">
          {item.projectId}{item.versionId ? `@${item.versionId}` : ''}
        </span>
      )}
    </>
  )
}

/**
 * 二选一模式开关。
 *
 * 用两个互斥按钮而不是复选框：模式的语义是「二选一」，
 * 复选框会让人以为可以同时开启。
 */
const ModeToggle: React.FC<{ active: boolean; onClick: () => void; label: string }> = ({
  active,
  onClick,
  label,
}) => (
  <button
    type="button"
    onClick={onClick}
    className={`px-2 py-1 rounded-md text-[11px] transition-colors cursor-pointer ${
      active
        ? 'bg-emerald-600 text-white'
        : 'bg-slate-100 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400 hover:bg-slate-200 dark:hover:bg-neutral-700'
    }`}
  >
    {label}
  </button>
)

export const InstanceDetailModal: React.FC<InstanceDetailModalProps> = ({
  instance,
  initialTab = 'settings',
  onClose,
  onUpdateInstance,
  onInstanceChanged,
  onOpenFolder,
  onReinstallInstance,
  javaRuntimes,
  groups,
  defaultGroup,
  onOpenContentHub,
  running = false,
  totalMemoryMb
}) => {
  const [activeTab, setActiveTab] = useState<InstanceDetailTab>(initialTab);

  const [name, setName] = useState(instance.name);
  const [description, setDescription] = useState(instance.description);
  const [favorite, setFavorite] = useState(instance.isFavorite);
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);


  // Instance State
  const [currentLoader, setCurrentLoader] = useState<LoaderType>(instance.loader);
  const [loaderVersion, setLoaderVersion] = useState(instance.loaderVersion);
  /** 实例本地内容（模组/光影/资源包）由后端扫描，不使用演示数据。 */
  const {
    data: contentData,
    loading: contentLoading,
    error: contentError,
    reload: reloadContent,
    replace: replaceContent,
  } = useInstanceContent(instance.id);
  const [contentActionPending, setContentActionPending] = useState<string | null>(null);
  const [contentActionError, setContentActionError] = useState<string | null>(null);
  /** 等待二次确认的删除目标；确认后由后端移入实例内回收目录。 */
  const [pendingRemoveContent, setPendingRemoveContent] = useState<{
    kind: ContentKind;
    fileName: string;
    name: string;
  } | null>(null);
  /** 由后端快照派生的三类列表；加载中或失败时保持空数组避免界面崩溃。 */
  const modsList = contentData?.mods ?? [];
  const shaderList = contentData?.shaders ?? [];
  const resourcePackList = contentData?.resourcePacks ?? [];
  /** 内存来源：默认跟随全局，与后端「模式为空即跟随全局」保持一致。 */
  const [memoryMode, setMemoryMode] = useState<'global' | 'custom'>(instance.memoryMode ?? 'global');
  const [memoryMb, setMemoryMb] = useState(instance.memoryMb || 4096);
  const [memoryDraft, setMemoryDraft] = useState(String(instance.memoryMb || 4096));
  /** JVM 参数来源：默认跟随全局。 */
  const [jvmMode, setJvmMode] = useState<'global' | 'custom'>(instance.jvmMode ?? 'global');
  const [jvmArgs, setJvmArgs] = useState(instance.jvmArgs);
  /** Java 来源：已有运行时或路径的旧实例自动归入对应模式，避免升级后丢配置。 */
  const [javaMode, setJavaMode] = useState<'global' | 'managed' | 'custom'>(
    instance.javaMode
      ?? (instance.customJavaRuntimeId ? 'managed' : instance.customJavaPath ? 'custom' : 'global'),
  );
  const [selectedJavaPath, setSelectedJavaPath] = useState(instance.customJavaPath || '');
  const [selectedJavaRuntimeId, setSelectedJavaRuntimeId] = useState(instance.customJavaRuntimeId || '');
  /** 旧版 LWJGL2 ARM 原生适配：跟随全局 / 强制开启 / 关闭。 */
  const [lwjgl2Arm64Mode, setLwjgl2Arm64Mode] = useState<'global' | 'on' | 'off'>(
    instance.lwjgl2Arm64Mode === 'on' || instance.lwjgl2Arm64Mode === 'off' ? instance.lwjgl2Arm64Mode : 'global',
  );
  /** 版本声明覆盖：只作用于实例当前版本，不进共享核心。 */
  const [patchContent, setPatchContent] = useState('');
  const [patchExists, setPatchExists] = useState(false);
  const [patchVersionId, setPatchVersionId] = useState(instance.versionId || instance.mcVersion);
  const [patchBusy, setPatchBusy] = useState(false);
  const [patchLoaded, setPatchLoaded] = useState(false);
  const [patchMessage, setPatchMessage] = useState<string | null>(null);
  /** 选择本地 java 可执行文件的进行状态与错误提示。 */
  const [javaPickBusy, setJavaPickBusy] = useState(false);
  const [javaPickError, setJavaPickError] = useState<string | null>(null);
  const [partitionName, setPartitionName] = useState(instance.partition || defaultGroup);

  // Mod Search & Filter
  const [modSearch, setModSearch] = useState('');
  const [modFilter, setModFilter] = useState<'all' | 'enabled' | 'disabled'>('all');

  // Loaders upgrade / switch state
  const [loaderActionBusy, setLoaderActionBusy] = useState(false);
  const [loaderActionError, setLoaderActionError] = useState<string | null>(null);
  /** 核心资源校验与修复的进行状态与结果提示。 */
  const [repairBusy, setRepairBusy] = useState(false);
  const [repairMessage, setRepairMessage] = useState<string | null>(null);
  const [loaderInstallOpen, setLoaderInstallOpen] = useState(false);
  const [newLoaderType, setNewLoaderType] = useState<ModLoaderType>('fabric');
  const [newLoaderVer, setNewLoaderVer] = useState('');
  const currentModLoader: ModLoaderType | '' = isModLoaderType(currentLoader) ? currentLoader : '';
  const catalogLoader: ModLoaderType | '' = loaderInstallOpen
    ? newLoaderType
    : activeTab === 'loaders'
      ? currentModLoader
      : '';
  const loaderCatalog = useLoaderVersions(catalogLoader, instance.mcVersion);
  /** 仅加载器页签按实例的 Minecraft 版本过滤可安装的加载器；其他页签不额外请求。 */
  const loaderAvailability = useLoaderAvailability(activeTab === 'loaders' ? instance.mcVersion : '');
  const newLoaderStatus = loaderAvailability.statuses[newLoaderType];
  /** 加载器版本目录查询失败；能力已知不可用由快照直接处理。 */
  const installError = loaderCatalog.error;
  const currentCatalog = !loaderInstallOpen &&
    loaderCatalog.data?.loader === currentModLoader &&
    loaderCatalog.data?.minecraftVersion === instance.mcVersion
    ? loaderCatalog.data
    : null;
  const installCatalog = loaderInstallOpen &&
    loaderCatalog.data?.loader === newLoaderType &&
    loaderCatalog.data?.minecraftVersion === instance.mcVersion
    ? loaderCatalog.data
    : null;
  const installVersions = installCatalog?.versions ?? [];
  /** 只有已确认可用且所选版本仍在当前目录中的加载器才允许提交安装。 */
  const installReady = newLoaderStatus.status !== 'unsupported'
    && newLoaderStatus.status !== 'idle'
    && installCatalog !== null
    && newLoaderVer !== ''
    && installCatalog.versions.some((item) => item.version === newLoaderVer);
  const isInstalling = instance.installationState === 'installing';
  const isLoaderBusy = loaderActionBusy || isInstalling;

  // 换加载器子面板打开时 Esc 只收起子面板；下拉框与确认框由更高优先级接管。
  useModalEscape(!saving, () => {
    if (loaderInstallOpen) {
      if (!isLoaderBusy) setLoaderInstallOpen(false);
      return;
    }
    onClose();
  });

  const [notification, setNotification] = useState<string | null>(null);
  const [confirmUninstallOpen, setConfirmUninstallOpen] = useState(false);

  const showNotify = (msg: string) => {
    setNotification(msg);
    setTimeout(() => setNotification(null), 2500);
  };

  useEffect(() => {
    setCurrentLoader(instance.loader);
    setLoaderVersion(instance.loaderVersion);
  }, [instance.loader, instance.loaderVersion]);

  useEffect(() => {
    const value = instance.memoryMb || 4096;
    setMemoryMb(value);
    setMemoryDraft(String(value));
  }, [instance.id, instance.memoryMb]);

  useEffect(() => {
    if (!loaderInstallOpen) return;
    setNewLoaderType(isModLoaderType(instance.loader) ? instance.loader : 'fabric');
    setNewLoaderVer('');
    setLoaderActionError(null);
  }, [loaderInstallOpen]);

  useEffect(() => {
    if (!loaderInstallOpen || !installCatalog) return;
    if (installCatalog.versions.some((item) => item.version === newLoaderVer)) return;
    setNewLoaderVer(installCatalog.recommended || installCatalog.versions[0]?.version || '');
  }, [installCatalog, loaderInstallOpen, newLoaderVer]);

  useEffect(() => {
    // 打开的安装面板若预选了当前加载器，而该加载器在此游戏版本不可用，则改选第一个确认可用的加载器。
    // 当前加载器的展示与卸载入口始终保留，避免旧数据/异常实例无法修复。
    if (!loaderInstallOpen) return;
    if (loaderAvailability.statuses[newLoaderType].status !== 'unsupported') return;
    const fallback = MOD_LOADER_OPTIONS.find((option) => loaderAvailability.statuses[option.value].status === 'available');
    if (!fallback) return;
    setNewLoaderType(fallback.value);
    setNewLoaderVer('');
  }, [loaderAvailability.statuses, loaderInstallOpen, newLoaderType]);

  // --- Loader Operations ---
  const changeLoader = async (kind: ModLoaderType, version: string, successMessage: string) => {
    if (isLoaderBusy) return;
    setLoaderActionBusy(true);
    setLoaderActionError(null);
    try {
      const updated = await instanceService.updateLoader(instance.id, kind, version);
      setCurrentLoader(updated.loader);
      setLoaderVersion(updated.loaderVersion);
      onInstanceChanged(updated);
      setLoaderInstallOpen(false);
      showNotify(successMessage);
    } catch (cause) {
      setLoaderActionError(errorMessage(cause));
    } finally {
      setLoaderActionBusy(false);
    }
  };

  const handleUpdateLoader = (targetVersion: string) => {
    if (!isModLoaderType(currentLoader) || !targetVersion) return;
    void changeLoader(currentLoader, targetVersion, `已开始将 ${loaderDisplayName(currentLoader)} 更新至 v${targetVersion}`);
  };

  const handleInstallLoader = () => {
    if (!installReady || !installCatalog || !newLoaderVer) return;
    void changeLoader(newLoaderType, newLoaderVer, `已开始安装 ${loaderDisplayName(newLoaderType)} v${newLoaderVer}`);
  };

  const handleUninstallLoader = () => {
    if (isLoaderBusy) return;
    setConfirmUninstallOpen(true);
  };

  const confirmUninstallLoader = () => {
    setConfirmUninstallOpen(false);
    void (async () => {
      setLoaderActionBusy(true);
      setLoaderActionError(null);
      try {
        const updated = await instanceService.uninstallLoader(instance.id);
        setCurrentLoader(updated.loader);
        setLoaderVersion(updated.loaderVersion);
        onInstanceChanged(updated);
        showNotify('已卸载加载器，实例已切换为原版纯净模式');
      } catch (cause) {
        setLoaderActionError(errorMessage(cause));
      } finally {
        setLoaderActionBusy(false);
      }
    })();
  };

  /**
   * 校验并修复核心资源。
   *
   * 先校验再修复：修复本身也会校验，但先跑一次能让用户知道「到底坏没坏」，
   * 而不是点一次修复等半天才发现本来就没问题。
   */
  const handleVerifyAndRepair = () => {
    if (repairBusy) return;
    void (async () => {
      setRepairBusy(true);
      setRepairMessage(null);
      try {
        const check = await instanceService.verifyCore(instance.id);
        if (!check.hasManifest) {
          setRepairMessage('该版本缺少安装记录，无法校验，请重新安装。');
          return;
        }
        if (check.complete) {
          setRepairMessage(`已校验 ${check.checked} 个文件，全部完整。`);
          return;
        }
        const report = await instanceService.repairCore(instance.id);
        if (report.needsReinstall) {
          setRepairMessage(report.reason || '部分文件无法自动修复，请重新安装。');
          return;
        }
        setRepairMessage(`已修复 ${report.repaired} 个文件，共校验 ${report.checked} 个。`);
      } catch (cause) {
        setRepairMessage(errorMessage(cause));
      } finally {
        setRepairBusy(false);
      }
    })();
  };

  /** 加载版本覆盖：只在首次进入页签时请求，避免每次渲染都读盘。 */
  const loadVersionPatch = () => {
    if (patchLoaded || patchBusy) return;
    setPatchBusy(true);
    void (async () => {
      try {
        const document = await instanceService.readVersionPatch(instance.id);
        setPatchVersionId(document.versionId || instance.versionId || instance.mcVersion);
        setPatchExists(document.exists);
        setPatchContent(document.content || '');
        setPatchLoaded(true);
      } catch (cause) {
        setPatchMessage(errorMessage(cause));
      } finally {
        setPatchBusy(false);
      }
    })();
  };

  /** 新建覆盖：预填 id，只让用户补需要修改的字段。 */
  const handleCreatePatch = () => {
    setPatchContent(JSON.stringify({ id: patchVersionId }, null, 2));
    setPatchMessage(null);
  };

  const handleSavePatch = () => {
    if (patchBusy) return;
    setPatchBusy(true);
    setPatchMessage(null);
    void (async () => {
      try {
        const document = await instanceService.saveVersionPatch(instance.id, patchContent);
        setPatchExists(document.exists);
        setPatchContent(document.content || patchContent);
        showNotify('版本覆盖已保存，下次启动生效。');
      } catch (cause) {
        // 校验失败原因由后端给出（中文），必须原样展示：
        // 「哪里不合法」是用户改对补丁的唯一线索。
        setPatchMessage(errorMessage(cause));
      } finally {
        setPatchBusy(false);
      }
    })();
  };

  const handleDeletePatch = () => {
    if (patchBusy) return;
    setPatchBusy(true);
    setPatchMessage(null);
    void (async () => {
      try {
        await instanceService.deleteVersionPatch(instance.id);
        setPatchExists(false);
        setPatchContent('');
        showNotify('已删除版本覆盖，恢复核心声明。');
      } catch (cause) {
        setPatchMessage(errorMessage(cause));
      } finally {
        setPatchBusy(false);
      }
    })();
  };

  const handleRetryLoaderInstall = () => {
    if (isLoaderBusy) return;
    void (async () => {
      setLoaderActionBusy(true);
      setLoaderActionError(null);
      try {
        const updated = await instanceService.install(instance.id);
        onInstanceChanged(updated);
        showNotify('已重新开始安装加载器。');
      } catch (cause) {
        setLoaderActionError(errorMessage(cause));
      } finally {
        setLoaderActionBusy(false);
      }
    })();
  };

  // 进入「版本覆盖」页签时按需读取：读取是 IO，不该在弹窗打开时就发生。
  useEffect(() => {
    if (activeTab === 'patch') {
      loadVersionPatch();
    }
  }, [activeTab]);

  // --- Instance Content Operations（真实读写实例目录与配置） ---
  const contentFailureMessage = (cause: unknown) => errorMessage(cause);

  /** 用后端返回的最新快照更新页面，并清除上一次内容操作错误。 */
  const applyContentSnapshot = (updated: InstanceContent) => {
    replaceContent(updated);
    setContentActionError(null);
  };

  /** 切换模组 .disabled 后缀、资源包 options.txt 条目或 Iris 当前光影。 */
  const handleToggleContent = async (kind: ContentKind, item: ContentItem) => {
    if (contentActionPending) return;
    setContentActionPending(`${kind}:${item.fileName}`);
    setContentActionError(null);
    try {
      const updated = await contentService.setContentEnabled({
        instanceId: instance.id,
        kind,
        fileName: item.fileName,
        enabled: !item.enabled,
      });
      applyContentSnapshot(updated);
      showNotify(`${item.name} 已${item.enabled ? '停用' : '启用'}`);
    } catch (cause) {
      setContentActionError(`无法切换 ${item.name} 的状态：${contentFailureMessage(cause)}`);
    } finally {
      setContentActionPending(null);
    }
  };

  /** 批量启停模组；逐项调用后端，任何一步失败后重新读取磁盘真实状态。 */
  const handleSetAllMods = async (enabled: boolean) => {
    if (contentActionPending) return;
    const targets = modsList.filter((item) => item.enabled !== enabled);
    if (targets.length === 0) {
      showNotify(enabled ? '所有模组均已启用' : '所有模组均已停用');
      return;
    }
    setContentActionPending('mods-bulk');
    setContentActionError(null);
    try {
      let latest: InstanceContent | null = null;
      for (const item of targets) {
        latest = await contentService.setContentEnabled({
          instanceId: instance.id,
          kind: 'mod',
          fileName: item.fileName,
          enabled,
        });
      }
      if (latest) applyContentSnapshot(latest);
      showNotify(enabled ? `已启用 ${targets.length} 个模组` : `已停用 ${targets.length} 个模组`);
    } catch (cause) {
      setContentActionError(`批量${enabled ? '启用' : '停用'}模组失败：${contentFailureMessage(cause)}`);
      await reloadContent();
    } finally {
      setContentActionPending(null);
    }
  };

  /** 提高/降低已启用资源包在 options.txt 中的优先级。 */
  const handleMoveResourcePack = async (item: ContentItem, direction: 'up' | 'down') => {
    if (contentActionPending) return;
    setContentActionPending(`move:${item.fileName}`);
    setContentActionError(null);
    try {
      applyContentSnapshot(await contentService.moveResourcePack({
        instanceId: instance.id,
        fileName: item.fileName,
        direction,
      }));
    } catch (cause) {
      setContentActionError(`无法调整 ${item.name} 的优先级：${contentFailureMessage(cause)}`);
    } finally {
      setContentActionPending(null);
    }
  };

  const requestRemoveContent = (kind: ContentKind, item: ContentItem) => {
    if (contentActionPending) return;
    setPendingRemoveContent({ kind, fileName: item.fileName, name: item.name });
  };

  const confirmRemoveContent = () => {
    const target = pendingRemoveContent;
    setPendingRemoveContent(null);
    if (!target || contentActionPending) return;
    setContentActionPending(`remove:${target.fileName}`);
    setContentActionError(null);
    void (async () => {
      try {
        const updated = await contentService.removeContent({
          instanceId: instance.id,
          kind: target.kind,
          fileName: target.fileName,
        });
        applyContentSnapshot(updated);
        showNotify(`已将 ${target.name} 移入实例内容回收目录`);
      } catch (cause) {
        setContentActionError(`无法移除 ${target.name}：${contentFailureMessage(cause)}`);
      } finally {
        setContentActionPending(null);
      }
    })();
  };

  /**
   * 打开系统文件对话框选择 java 可执行文件。
   *
   * 用户取消时保持原值：`canceled` 为 true 说明什么都没选，
   * 清空已有配置只会让用户困惑。
   */
  const handlePickJavaPath = () => {
    if (javaPickBusy) return;
    void (async () => {
      setJavaPickBusy(true);
      setJavaPickError(null);
      try {
        const result = await pickJavaExecutable();
        if (result.canceled) {
          return;
        }
        if (result.errorCode) {
          setJavaPickError(result.errorMessage || '无法使用该文件作为 Java');
          return;
        }
        setSelectedJavaPath(result.javaPath);
      } catch (cause) {
        setJavaPickError(errorMessage(cause));
      } finally {
        setJavaPickBusy(false);
      }
    })();
  };

  // --- Save / Persist All Changes ---
  /** 实例自定义内存上限：物理内存已知时向下取整到 GB，未知时保留宽松上限。 */
  const memoryUpperMb = totalMemoryMb && totalMemoryMb > 0
    ? Math.max(2048, Math.floor(totalMemoryMb / 1024) * 1024)
    : 1048576;
  const memorySliderMax = Math.max(2048, Math.min(memoryUpperMb, Math.max(65536, memoryMb)));

  const handleSaveAll = async () => {
    if (saving || running) return;
    const parsedMemory = Number(memoryDraft);
    if (memoryMode === 'custom' && (!Number.isInteger(parsedMemory) || parsedMemory < 512 || parsedMemory > memoryUpperMb)) {
      setSaveError(`请输入 512–${memoryUpperMb} MB 之间的整数。`);
      return;
    }
    if (javaMode === 'custom' && !selectedJavaPath.trim()) {
      setSaveError('选择“指定路径”时，请先选择 Java 可执行文件。');
      return;
    }
    if (javaMode === 'managed' && !selectedJavaRuntimeId.trim()) {
      setSaveError('选择“运行时”时，请先选择一个 Java 运行时。');
      return;
    }
    setSaving(true);
    setSaveError(null);
    try {
      await onUpdateInstance({
        ...instance,
        name,
        description,
        isFavorite: favorite,
        partition: partitionName,
        memoryMode,
        memoryMb: memoryMode === 'custom' ? parsedMemory : memoryMb,
        jvmMode,
        jvmArgs,
        javaMode,
        customJavaPath: javaMode === 'custom' ? selectedJavaPath : '',
        customJavaRuntimeId: javaMode === 'managed' ? selectedJavaRuntimeId : '',
        lwjgl2Arm64Mode,
      });
      onClose();
    } catch (cause) {
      setSaveError(errorMessage(cause));
      setSaving(false);
    }
  };

  const filteredMods = modsList.filter(m => {
    const needle = modSearch.trim().toLowerCase();
    const matchesSearch = !needle ||
      m.name.toLowerCase().includes(needle) ||
      m.fileName.toLowerCase().includes(needle) ||
      (m.author ?? '').toLowerCase().includes(needle);
    if (modFilter === 'enabled') return matchesSearch && m.enabled;
    if (modFilter === 'disabled') return matchesSearch && !m.enabled;
    return matchesSearch;
  });
  /** 资源包列表中已启用项排在前面；排序按钮只在已启用区间内移动。 */
  const enabledPackCount = resourcePackList.filter((pack) => pack.enabled).length;
  const contentTabs = new Set(['mods', 'shaders', 'resourcepacks']);
  const contentBusy = contentActionPending !== null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-200">
      <div className="w-full max-w-4xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700/80 rounded-2xl shadow-2xl flex flex-col max-h-[88vh] overflow-hidden" role="dialog" aria-modal="true" aria-label={`实例详情：${instance.name}`}>
        {/* Header */}
        <div className="px-6 py-4 border-b border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/70">
          <div className="flex items-center gap-3">
            <span className="text-3xl p-1.5 bg-slate-100 dark:bg-neutral-800 rounded-xl border border-slate-200 dark:border-neutral-700">{instance.icon}</span>
            <div>
              <div className="flex items-center gap-2">
                <h2 className="text-base font-bold text-slate-900 dark:text-neutral-100">{instance.name}</h2>
                <span className="text-[10px] font-mono uppercase bg-emerald-500/20 text-emerald-800 dark:text-emerald-300 px-2 py-0.5 rounded font-bold">
                  {loaderDisplayName(currentLoader)}{currentLoader !== 'vanilla' && loaderVersion ? ` ${loaderVersion}` : ''}
                </span>
                <span className="text-[10px] bg-slate-200 dark:bg-neutral-800 text-slate-700 dark:text-neutral-400 px-2 py-0.5 rounded font-medium">
                  分组: {partitionName}
                </span>
              </div>
              <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1 font-mono flex items-center gap-2">
                <span>实例文件夹：{instance.folderPath}</span>
                <span className="text-emerald-600 dark:text-emerald-400 font-sans font-medium">· 互不影响</span>
              </p>
            </div>
          </div>

          <div className="flex items-center gap-2">
            <button
              onClick={() => onOpenFolder(instance.id)}
              className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-xs text-slate-700 dark:text-neutral-300 flex items-center gap-1.5 transition-colors cursor-pointer"
            >
              <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
              <span>打开实例文件夹</span>
            </button>
            <button
              onClick={onClose}
              className="p-1.5 rounded-lg text-slate-400 dark:text-neutral-400 hover:text-slate-800 dark:hover:text-white hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer"
            >
              <X className="w-4 h-4" />
            </button>
          </div>
        </div>

        {/* Tab Navigation */}
        <div className="flex items-center gap-1 px-6 border-b border-slate-200 dark:border-neutral-800 bg-slate-100/60 dark:bg-neutral-950/40 text-xs font-medium overflow-x-auto">
          {[
            { id: 'loaders' as const, label: `加载器 (${currentLoader === 'vanilla' ? '原版' : currentLoader.toUpperCase()})`, icon: Layers },
            { id: 'mods' as const, label: `模组管理 (${modsList.length})`, icon: Package },
            { id: 'shaders' as const, label: `光影包 (${shaderList.length})`, icon: Sun },
            { id: 'resourcepacks' as const, label: `资源材质包 (${resourcePackList.length})`, icon: Palette },
            { id: 'patch' as const, label: '版本覆盖', icon: FileJson },
            { id: 'settings' as const, label: '实例独立设置与 Java', icon: Sliders },
          ].map((tab) => {
            const Icon = tab.icon;
            const isActive = activeTab === tab.id;
            return (
              <button
                key={tab.id}
                type="button"
                title={
                  tab.id === 'settings' ? '修改持久化实例配置'
                    : tab.id === 'loaders' ? '安装、更新或卸载模组加载器'
                      : tab.id === 'mods' ? '查看、启停或移除实例 mods/ 中的真实模组文件'
                        : tab.id === 'shaders' ? '管理实例 shaderpacks/ 中的光影包与 Iris 当前启用项'
                          : tab.id === 'resourcepacks' ? '管理实例 resourcepacks/ 中的资源包与优先级'
                            : '用实例级 JSON 覆盖版本声明'
                }
                onClick={() => setActiveTab(tab.id)}
                className={`py-3 px-3.5 border-b-2 flex items-center gap-2 transition-all cursor-pointer whitespace-nowrap ${
                  isActive
                    ? 'border-emerald-500 text-emerald-600 dark:text-emerald-400 font-bold'
                    : 'border-transparent text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-200'
                }`}
              >
                <Icon className={`w-3.5 h-3.5 ${isActive ? 'text-emerald-600 dark:text-emerald-400' : 'text-slate-400 dark:text-neutral-500'}`} />
                <span>{tab.label}</span>
              </button>
            );
          })}
        </div>

        {/* Tab Body：运行中整体禁用其中的按钮与输入控件，避免点击后才被后端拒绝 */}
        <div className="p-6 flex-1 overflow-y-auto">
          <fieldset disabled={running} className="contents">
          {running && (
            <div role="alert" className="mb-4 flex items-start gap-2 p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-800 dark:text-amber-300">
              <AlertTriangle className="w-4 h-4 shrink-0" />
              <span>实例正在运行，退出游戏后才能修改内容。</span>
            </div>
          )}
          {contentTabs.has(activeTab) && contentError && (
            <div role="alert" className="mb-4 flex items-center justify-between gap-3 p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300">
              <span className="flex items-start gap-2"><AlertTriangle className="w-4 h-4 shrink-0" /><span>读取实例内容失败：{contentError}</span></span>
              <button type="button" onClick={() => { void reloadContent(); }} className="underline font-bold shrink-0 cursor-pointer">重试</button>
            </div>
          )}
          {contentTabs.has(activeTab) && contentActionError && (
            <div role="alert" className="mb-4 flex items-center justify-between gap-3 p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300">
              <span className="flex items-start gap-2"><AlertTriangle className="w-4 h-4 shrink-0" /><span>{contentActionError}</span></span>
              <button type="button" onClick={() => setContentActionError(null)} className="underline font-bold shrink-0 cursor-pointer">关闭</button>
            </div>
          )}
          {contentTabs.has(activeTab) && contentLoading && !contentData && (
            <div className="mb-4 flex items-center gap-2 text-xs text-slate-500 dark:text-neutral-400">
              <RefreshCw className="w-3.5 h-3.5 animate-spin" />
              <span>正在读取实例目录…</span>
            </div>
          )}

          {contentTabs.has(activeTab) && (
            <div className="mb-4">
              <ContentToolsPanel
                instanceId={instance.id}
                onContentUpdated={applyContentSnapshot}
                onRefresh={() => { void reloadContent(); }}
              />
            </div>
          )}

          {/* TAB 1: LOADERS MANAGEMENT (Install, Uninstall, Update) */}
          {activeTab === 'loaders' && (
            <div className="space-y-5">
              {/* 核心资源校验与修复：文件损坏时不必重装整个版本 */}
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2">
                <div className="flex items-center justify-between gap-3">
                  <div className="space-y-0.5">
                    <p className="text-xs font-semibold text-slate-700 dark:text-neutral-300">核心资源校验</p>
                    <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                      逐文件校验并补齐缺失或损坏的依赖库、资源与原生库；不会改动存档与模组。
                    </p>
                  </div>
                  <div className="flex shrink-0 items-center gap-1.5">
                    <button
                      type="button"
                      onClick={handleVerifyAndRepair}
                      disabled={repairBusy || running}
                      className="px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-60 disabled:cursor-not-allowed text-white text-xs transition-colors cursor-pointer"
                    >
                      {repairBusy ? '处理中…' : '校验并修复'}
                    </button>
                    {onReinstallInstance && (
                      <button
                        type="button"
                        onClick={() => onReinstallInstance(instance)}
                        disabled={repairBusy || running || isInstalling}
                        title="无法通过校验修复恢复时重新下载安装游戏核心；存档与模组不会被删除"
                        className="px-2.5 py-1.5 rounded-lg border border-slate-300 dark:border-neutral-700 text-slate-700 dark:text-neutral-200 hover:bg-slate-200 dark:hover:bg-neutral-800 disabled:opacity-50 disabled:cursor-not-allowed text-xs transition-colors cursor-pointer"
                      >
                        重新安装
                      </button>
                    )}
                  </div>
                </div>
                {repairMessage && (
                  <p className="text-[11px] text-slate-600 dark:text-neutral-400">{repairMessage}</p>
                )}
              </div>

              {loaderActionError && (
                <div role="alert" className="flex items-start gap-2 p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300">
                  <AlertTriangle className="w-4 h-4 shrink-0" />
                  <span>{loaderActionError}</span>
                </div>
              )}
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-4">
                <div className="flex items-start justify-between gap-4">
                  <div>
                    <span className="text-[11px] text-slate-500 dark:text-neutral-500 block uppercase tracking-wider font-semibold">
                      当前已安装的核心模组加载器
                    </span>
                    <div className="flex items-center gap-2.5 mt-1">
                      <span className="text-lg font-bold text-slate-900 dark:text-neutral-100">
                        {currentLoader === 'vanilla' ? '原版纯净核心 (Vanilla)' : `${currentLoader.toUpperCase()} 加载器`}
                      </span>
                      {currentLoader !== 'vanilla' && (
                        <span className="text-xs font-mono bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 px-2 py-0.5 rounded font-bold">
                          v{loaderVersion || '—'}
                        </span>
                      )}
                    </div>
                    <p className="text-xs text-slate-600 dark:text-neutral-400 mt-1">
                      更换或卸载加载器不会影响其他实例。
                    </p>
                  </div>

                  <div className="flex items-center gap-2">
                    <button
                      onClick={() => setLoaderInstallOpen(true)}
                      disabled={isLoaderBusy}
                      className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-all cursor-pointer shadow-sm disabled:opacity-40 disabled:cursor-not-allowed"
                    >
                      <Layers className="w-3.5 h-3.5" />
                      <span>更换/安装新加载器</span>
                    </button>

                    {currentLoader !== 'vanilla' && (
                      <button
                        onClick={handleUninstallLoader}
                        disabled={isLoaderBusy}
                        className="px-3 py-1.5 rounded-lg bg-red-500/15 hover:bg-red-500 text-red-600 dark:text-red-300 hover:text-white font-semibold text-xs transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                      >
                        卸载加载器 (回退原版)
                      </button>
                    )}
                  </div>
                </div>

                {isInstalling && (
                  <div className="p-3 rounded-lg bg-emerald-500/10 border border-emerald-500/30 text-xs space-y-2" role="status">
                    <div className="flex items-center gap-2 text-emerald-800 dark:text-emerald-300 font-semibold">
                      <RefreshCw className="w-4 h-4 animate-spin" />
                      <span>正在安装 {loaderDisplayName(currentLoader)}，已完成 {Math.round((instance.installationProgress ?? 0) * 100)}%</span>
                    </div>
                    <progress aria-label="加载器安装进度" className="w-full h-1.5 accent-emerald-500" max={1} value={instance.installationProgress ?? 0} />
                    <p className="text-slate-500 dark:text-neutral-400">请勿关闭启动器。下载与安装进度也会显示在下载中心。</p>
                  </div>
                )}

                {instance.installationState === 'failed' && (
                  <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 flex items-center justify-between gap-3 text-xs">
                    <div className="flex items-start gap-2 text-rose-700 dark:text-rose-300">
                      <AlertTriangle className="w-4 h-4 shrink-0" />
                      <span>加载器安装失败：{instance.installationError || '请重试'}</span>
                    </div>
                    <button onClick={handleRetryLoaderInstall} disabled={isLoaderBusy} className="px-3 py-1 rounded bg-rose-500 hover:bg-rose-400 text-white font-bold text-xs cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed">
                      重试安装
                    </button>
                  </div>
                )}

                {instance.verificationInProgress && (
                  <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-800 dark:text-amber-300" role="status">
                    正在后台校验核心完整性… 可继续浏览实例列表，校验完成前不会误报为已安装。
                  </div>
                )}

                {(instance.verificationStatus === 'damaged' || instance.verificationStatus === 'incomplete') && !instance.verificationInProgress && (
                  <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300" role="alert">
                    核心核验发现{(instance.verificationProblemCount ?? 0) > 0 ? ` ${instance.verificationProblemCount} 个异常文件` : '异常文件'}（{instance.verificationStatus === 'incomplete' ? '不完整' : '已损坏'}）。请执行「校验并修复」，无法恢复时重新安装。
                  </div>
                )}

                {!isInstalling && currentLoader !== 'vanilla' && currentCatalog?.recommended && currentCatalog.recommended !== loaderVersion && (
                  <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 flex items-center justify-between text-xs">
                    <div className="flex items-center gap-2 text-amber-800 dark:text-amber-300">
                      <AlertTriangle className="w-4 h-4 shrink-0 text-amber-500" />
                      <span>{loaderDisplayName(currentLoader)} 官方推荐稳定版为 <strong>v{currentCatalog.recommended}</strong></span>
                    </div>
                    <button
                      onClick={() => handleUpdateLoader(currentCatalog.recommended)}
                      disabled={isLoaderBusy}
                      className="px-3 py-1 rounded bg-amber-500 hover:bg-amber-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 cursor-pointer shadow-sm disabled:opacity-40 disabled:cursor-not-allowed"
                    >
                      <Download className="w-3 h-3" />
                      <span>切换到推荐版本</span>
                    </button>
                  </div>
                )}

                {currentModLoader && loaderAvailability.statuses[currentModLoader].status === 'unsupported' && (
                  <div role="alert" className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 text-xs text-amber-800 dark:text-amber-300 space-y-1">
                    <p className="font-semibold flex items-center gap-2">
                      <AlertTriangle className="w-4 h-4 shrink-0 text-amber-500" />
                      当前加载器在该 Minecraft 版本下不可用
                    </p>
                    <p>
                      构建期能力快照确认 {loaderDisplayName(currentLoader)} 不支持 Minecraft {instance.mcVersion}，当前实例可能来自旧数据或异常安装。
                      可通过「更换/安装新加载器」重新安装受支持的加载器，或卸载后回退原版。
                    </p>
                  </div>
                )}
              </div>

              {currentLoader !== 'vanilla' && !loaderInstallOpen && loaderCatalog.error && (
                <div className="p-3 rounded-lg bg-amber-500/10 border border-amber-500/30 flex items-center justify-between gap-3 text-xs text-amber-800 dark:text-amber-300">
                  <span>无法读取 {loaderDisplayName(currentLoader)} 官方版本：{loaderCatalog.error}</span>
                  <button type="button" onClick={() => { void loaderCatalog.reload(); }} className="underline font-semibold shrink-0 cursor-pointer">重试</button>
                </div>
              )}

              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/40 border border-slate-200 dark:border-neutral-800 text-xs text-slate-600 dark:text-neutral-400 space-y-2">
                <p className="font-semibold text-slate-800 dark:text-neutral-200">关于加载器版本</p>
                <p>版本列表来自 Fabric、Quilt、Forge 与 NeoForge 官方元数据。安装与更新会真实下载依赖；Forge/NeoForge 还会执行官方安装器。</p>
                <p>Fabric/Quilt 的加载器版本独立于游戏版本，官方目录会为当前 Minecraft 版本生成对应 profile；Forge/NeoForge 的候选版本则按游戏版本筛选。</p>
                <p>新加载器安装成功前不会删除旧版本目录；卸载加载器会移除加载器专属版本文件，并把 .jar 模组重命名停用，不会删除存档。</p>
              </div>
            </div>
          )}

          {/* TAB 2: MODS MANAGEMENT（真实扫描实例 mods/ 目录） */}
          {activeTab === 'mods' && (
            <div className="space-y-4">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3 text-xs">
                <div className="flex items-center gap-2 flex-wrap">
                  <input
                    type="text"
                    value={modSearch}
                    onChange={(e) => setModSearch(e.target.value)}
                    placeholder="过滤模组名称、文件名或作者..."
                    aria-label="过滤模组"
                    className="px-3 py-1.5 bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 rounded-lg text-xs text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500 w-56"
                  />
                  <div className="flex items-center gap-1 bg-slate-100 dark:bg-neutral-950 p-0.5 rounded-lg border border-slate-200 dark:border-neutral-800">
                    <button
                      type="button"
                      onClick={() => setModFilter('all')}
                      className={`px-2 py-1 rounded text-[11px] cursor-pointer transition-colors ${modFilter === 'all' ? 'bg-white dark:bg-neutral-800 text-slate-900 dark:text-white font-bold shadow-xs' : 'text-slate-500 dark:text-neutral-400'}`}
                    >
                      全部 ({modsList.length})
                    </button>
                    <button
                      type="button"
                      onClick={() => setModFilter('enabled')}
                      className={`px-2 py-1 rounded text-[11px] cursor-pointer transition-colors ${modFilter === 'enabled' ? 'bg-white dark:bg-neutral-800 text-slate-900 dark:text-white font-bold shadow-xs' : 'text-slate-500 dark:text-neutral-400'}`}
                    >
                      已启用 ({modsList.filter(m => m.enabled).length})
                    </button>
                    <button
                      type="button"
                      onClick={() => setModFilter('disabled')}
                      className={`px-2 py-1 rounded text-[11px] cursor-pointer transition-colors ${modFilter === 'disabled' ? 'bg-white dark:bg-neutral-800 text-slate-900 dark:text-white font-bold shadow-xs' : 'text-slate-500 dark:text-neutral-400'}`}
                    >
                      已停用 ({modsList.filter(m => !m.enabled).length})
                    </button>
                  </div>
                </div>

                <div className="flex items-center gap-2 flex-wrap">
                  <button
                    type="button"
                    onClick={() => { void handleSetAllMods(true); }}
                    disabled={contentBusy || modsList.length === 0}
                    className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 disabled:opacity-40 disabled:cursor-not-allowed text-slate-700 dark:text-neutral-300 transition-colors cursor-pointer"
                  >
                    全部启用
                  </button>
                  <button
                    type="button"
                    onClick={() => { void handleSetAllMods(false); }}
                    disabled={contentBusy || modsList.length === 0}
                    className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 disabled:opacity-40 disabled:cursor-not-allowed text-slate-700 dark:text-neutral-300 transition-colors cursor-pointer"
                  >
                    全部停用
                  </button>
                  <button
                    type="button"
                    onClick={() => onOpenContentHub('mod')}
                    className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold flex items-center gap-1 transition-all cursor-pointer shadow-sm"
                  >
                    <Plus className="w-3.5 h-3.5" />
                    <span>去模组工坊获取</span>
                  </button>
                </div>
              </div>

              {contentActionPending === 'mods-bulk' && (
                <div className="flex items-center gap-2 text-[11px] text-slate-500 dark:text-neutral-400">
                  <RefreshCw className="w-3.5 h-3.5 animate-spin" />
                  <span>正在批量更新模组状态…</span>
                </div>
              )}

              {modsList.length === 0 && !contentLoading ? (
                <div className="text-center py-12 px-4">
                  <div className="w-12 h-12 rounded-2xl bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 flex items-center justify-center text-xl mx-auto mb-3">🧩</div>
                  <p className="text-xs font-semibold text-slate-600 dark:text-neutral-300">当前实例的 mods/ 目录还没有模组</p>
                  <p className="text-[11px] text-slate-500 dark:text-neutral-500 mt-1 max-w-md mx-auto leading-relaxed">
                    可前往模组工坊从 Modrinth 一键安装（自动解析必需依赖并校验 SHA-512），也可以手动把 .jar 放入实例目录后回来查看。
                  </p>
                  <button
                    type="button"
                    onClick={() => onOpenContentHub('mod')}
                    className="mt-4 px-4 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs cursor-pointer"
                  >
                    打开模组工坊
                  </button>
                </div>
              ) : filteredMods.length === 0 && !contentLoading ? (
                <div className="text-center py-12 text-xs text-slate-400 dark:text-neutral-600">
                  未找到匹配的模组文件
                </div>
              ) : (
                <div className="space-y-2">
                  {filteredMods.map((mod) => {
                    const pending = contentActionPending === `mod:${mod.fileName}`;
                    return (
                      <div
                        key={mod.id}
                        className={`p-3 rounded-xl border flex items-center justify-between gap-3 transition-colors ${
                          mod.enabled
                            ? 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-800'
                            : 'bg-slate-100/50 dark:bg-neutral-950/20 border-slate-200/60 dark:border-neutral-800/40 opacity-60'
                        }`}
                      >
                        <div className="flex items-start gap-3 min-w-0">
                          <span className="text-xl shrink-0 mt-0.5" aria-hidden="true">🧩</span>
                          <div className="min-w-0">
                            <div className="flex items-center gap-2 flex-wrap">
                              <span className="text-xs font-bold text-slate-900 dark:text-neutral-200 break-all">{mod.name}</span>
                              <span className="text-[10px] font-mono text-slate-600 dark:text-neutral-400 bg-slate-200 dark:bg-neutral-800 px-1.5 py-0.5 rounded">
                                {mod.version ? `v${mod.version}` : '版本未知'}
                              </span>
                              {mod.source === 'modrinth' && (
                                <span className="text-[10px] font-semibold text-emerald-700 dark:text-emerald-400 bg-emerald-500/10 border border-emerald-500/30 px-1.5 py-0.5 rounded">
                                  Modrinth
                                </span>
                              )}
                              <ContentSourceBadges item={mod} />
                              {pending && (
                                <span className="text-[10px] text-slate-500 dark:text-neutral-400 flex items-center gap-1">
                                  <RefreshCw className="w-3 h-3 animate-spin" /> 处理中…
                                </span>
                              )}
                            </div>
                            {mod.description && (
                              <p className="text-[11px] text-slate-600 dark:text-neutral-400 mt-1 line-clamp-2 leading-relaxed">{mod.description}</p>
                            )}
                            <div className="text-[11px] text-slate-500 dark:text-neutral-500 font-mono truncate mt-0.5">
                              {mod.fileName} · {formatContentBytes(mod.sizeBytes)}{mod.author ? ` · 作者 ${mod.author}` : ''}
                            </div>
                          </div>
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          <button
                            type="button"
                            onClick={() => { void handleToggleContent('mod', mod); }}
                            disabled={contentBusy}
                            className={`text-xs px-2.5 py-1 rounded-md font-medium transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 ${
                              mod.enabled
                                ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30 hover:bg-emerald-500/25'
                                : 'bg-slate-200 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400 border border-slate-300 dark:border-neutral-700 hover:bg-slate-300 dark:hover:bg-neutral-700'
                            }`}
                          >
                            {mod.enabled ? '已启用' : '已停用'}
                          </button>
                          <button
                            type="button"
                            onClick={() => requestRemoveContent('mod', mod)}
                            disabled={contentBusy}
                            className="p-1.5 text-slate-400 dark:text-neutral-500 hover:text-red-500 dark:hover:text-red-400 rounded hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                            title="移入实例内容回收目录"
                            aria-label={`移除模组 ${mod.name}`}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* TAB 3: SHADERPACKS（真实目录 + Iris 当前启用项） */}
          {activeTab === 'shaders' && (
            <div className="space-y-4">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs">
                <div>
                  <span className="text-slate-700 dark:text-neutral-200 font-semibold">专属光影目录: </span>
                  <code className="text-emerald-600 dark:text-emerald-400 font-mono break-all">{instance.folderPath}/shaderpacks/</code>
                </div>
                <button
                  type="button"
                  onClick={() => onOpenContentHub('shader')}
                  className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1 transition-all cursor-pointer shadow-sm shrink-0 self-start sm:self-auto"
                >
                  <Plus className="w-3.5 h-3.5" />
                  <span>去工坊获取光影包</span>
                </button>
              </div>

              <div className="p-2.5 rounded-lg bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 text-[11px] text-slate-600 dark:text-neutral-400 leading-relaxed">
                启用状态写入实例的 <code className="font-mono">config/iris.properties</code>（Iris 同一时间只生效一个光影包）；需要 Iris 或 OptiFine 加载器在游戏内渲染。压缩包缺少 <code className="font-mono">shaders/</code> 目录时会标记为结构无效，仍可删除。
              </div>

              {shaderList.length === 0 && !contentLoading ? (
                <div className="text-center py-12 px-4">
                  <div className="w-12 h-12 rounded-2xl bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 flex items-center justify-center text-xl mx-auto mb-3">🌅</div>
                  <p className="text-xs font-semibold text-slate-600 dark:text-neutral-300">还没有光影包</p>
                  <p className="text-[11px] text-slate-500 dark:text-neutral-500 mt-1">可从模组工坊从 Modrinth 安装，或把光影 .zip 放入 shaderpacks/ 后刷新。</p>
                </div>
              ) : shaderList.length > 0 && (
                <div className="space-y-2.5">
                  {shaderList.map((shader) => {
                    const pending = contentActionPending === `shader:${shader.fileName}`;
                    const invalid = shader.valid !== true;
                    return (
                      <div
                        key={shader.id}
                        className={`p-3.5 rounded-xl border flex items-center justify-between gap-4 transition-all ${
                          shader.enabled
                            ? 'bg-emerald-500/5 dark:bg-neutral-950/80 border-emerald-500/50 ring-1 ring-emerald-500/20'
                            : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-800'
                        }`}
                      >
                        <div className="min-w-0">
                          <div className="flex items-center gap-2 flex-wrap">
                            <span className="text-xs font-bold text-slate-900 dark:text-neutral-200 break-all">{shader.name}</span>
                            {shader.enabled && (
                              <span className="text-[10px] font-bold text-emerald-600 dark:text-emerald-400 bg-emerald-500/10 px-1.5 py-0.5 rounded">
                                当前生效
                              </span>
                            )}
                            {invalid && (
                              <span className="text-[10px] font-semibold text-amber-700 dark:text-amber-400 bg-amber-500/10 border border-amber-500/30 px-1.5 py-0.5 rounded">
                                结构无效
                              </span>
                            )}
                            {shader.source === 'modrinth' && (
                              <span className="text-[10px] font-semibold text-sky-700 dark:text-sky-300 bg-sky-500/10 border border-sky-500/30 px-1.5 py-0.5 rounded">
                                Modrinth{shader.version ? ` · v${shader.version}` : ''}
                              </span>
                            )}
                            <ContentSourceBadges item={shader} />
                          </div>
                          <p className="text-[11px] text-slate-600 dark:text-neutral-400 mt-1">{shader.description || '本地光影包'}</p>
                          <div className="text-[10px] text-slate-400 dark:text-neutral-500 font-mono mt-0.5">
                            {shader.fileName} · {formatContentBytes(shader.sizeBytes)}{pending ? ' · 处理中…' : ''}
                          </div>
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          <button
                            type="button"
                            onClick={() => { void handleToggleContent('shader', shader); }}
                            disabled={contentBusy || (invalid && !shader.enabled)}
                            title={invalid && !shader.enabled ? '光影包结构无效，无法启用' : undefined}
                            className={`text-xs px-3 py-1 rounded font-medium transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-40 ${
                              shader.enabled
                                ? 'bg-emerald-500 text-neutral-950 font-bold'
                                : 'bg-slate-200 dark:bg-neutral-800 hover:bg-slate-300 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300'
                            }`}
                          >
                            {shader.enabled ? '已启用' : '启用'}
                          </button>
                          <button
                            type="button"
                            onClick={() => requestRemoveContent('shader', shader)}
                            disabled={contentBusy}
                            className="p-1.5 text-slate-400 dark:text-neutral-500 hover:text-red-500 dark:hover:text-red-400 rounded hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                            title="移入实例内容回收目录"
                            aria-label={`移除光影包 ${shader.name}`}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* TAB 4: RESOURCEPACKS（真实读写 options.txt 的启用与优先级） */}
          {activeTab === 'resourcepacks' && (
            <div className="space-y-4">
              <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-2 text-xs">
                <div>
                  <span className="text-slate-700 dark:text-neutral-200 font-semibold">专属资源包目录: </span>
                  <code className="text-emerald-600 dark:text-emerald-400 font-mono break-all">{instance.folderPath}/resourcepacks/</code>
                </div>
                <button
                  type="button"
                  onClick={() => onOpenContentHub('resourcepack')}
                  className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1 transition-all cursor-pointer shadow-sm shrink-0 self-start sm:self-auto"
                >
                  <Plus className="w-3.5 h-3.5" />
                  <span>去工坊获取资源包</span>
                </button>
              </div>

              <div className="p-2.5 rounded-lg bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 text-[11px] text-slate-600 dark:text-neutral-400 leading-relaxed">
                启用状态与顺序写入实例的 <code className="font-mono">options.txt</code> 中 <code className="font-mono">resourcePacks</code> 列表。列表顶部优先级最高，会优先覆盖下层资源；只有已启用的资源包可以调整顺序。
              </div>

              {resourcePackList.length === 0 && !contentLoading ? (
                <div className="text-center py-12 px-4">
                  <div className="w-12 h-12 rounded-2xl bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 flex items-center justify-center text-xl mx-auto mb-3">🎨</div>
                  <p className="text-xs font-semibold text-slate-600 dark:text-neutral-300">还没有资源包</p>
                  <p className="text-[11px] text-slate-500 dark:text-neutral-500 mt-1">可从模组工坊从 Modrinth 安装，或把资源包 .zip / 文件夹放入 resourcepacks/。</p>
                </div>
              ) : resourcePackList.length > 0 && (
                <div className="space-y-2">
                  {resourcePackList.map((pack, idx) => {
                    const pending = contentActionPending === `resourcepack:${pack.fileName}`;
                    const moving = contentActionPending === `move:${pack.fileName}`;
                    const isEnabled = pack.enabled;
                    return (
                      <div
                        key={pack.id}
                        className={`p-3 rounded-xl border flex items-center justify-between gap-3 ${
                          isEnabled
                            ? 'bg-white dark:bg-neutral-950/80 border-slate-200 dark:border-neutral-700 shadow-xs'
                            : 'bg-slate-100/50 dark:bg-neutral-950/30 border-slate-200/60 dark:border-neutral-800/40 opacity-65'
                        }`}
                      >
                        <div className="flex items-center gap-3 min-w-0">
                          <div className="flex flex-col items-center gap-1 shrink-0">
                            <button
                              type="button"
                              onClick={() => { void handleMoveResourcePack(pack, 'up'); }}
                              disabled={contentBusy || !isEnabled || idx === 0}
                              className="p-1 hover:text-slate-900 dark:hover:text-white disabled:opacity-20 disabled:cursor-not-allowed text-slate-400 dark:text-neutral-400 cursor-pointer"
                              title={!isEnabled ? '先启用后才能调整优先级' : idx === 0 ? '已经处于最高优先级' : '提高优先级'}
                              aria-label={`提高 ${pack.name} 的优先级`}
                            >
                              <ArrowUp className="w-3.5 h-3.5" />
                            </button>
                            <button
                              type="button"
                              onClick={() => { void handleMoveResourcePack(pack, 'down'); }}
                              disabled={contentBusy || !isEnabled || idx === enabledPackCount - 1}
                              className="p-1 hover:text-slate-900 dark:hover:text-white disabled:opacity-20 disabled:cursor-not-allowed text-slate-400 dark:text-neutral-400 cursor-pointer"
                              title={!isEnabled ? '先启用后才能调整优先级' : idx === enabledPackCount - 1 ? '已经处于最低优先级' : '降低优先级'}
                              aria-label={`降低 ${pack.name} 的优先级`}
                            >
                              <ArrowDown className="w-3.5 h-3.5" />
                            </button>
                          </div>

                          <span className="text-2xl shrink-0" aria-hidden="true">🎨</span>

                          <div className="min-w-0">
                            <div className="flex items-center gap-2 flex-wrap">
                              <span className="text-xs font-bold text-slate-900 dark:text-neutral-200 break-all">{pack.name}</span>
                              {isEnabled ? (
                                <span className="text-[10px] font-mono bg-emerald-500/10 text-emerald-700 dark:text-emerald-400 border border-emerald-500/30 px-1.5 py-0.5 rounded">
                                  优先级 #{pack.priority}
                                </span>
                              ) : (
                                <span className="text-[10px] font-mono bg-slate-100 dark:bg-neutral-800 text-slate-500 dark:text-neutral-500 px-1.5 py-0.5 rounded">
                                  已停用
                                </span>
                              )}
                              {pack.source === 'modrinth' && (
                                <span className="text-[10px] font-semibold text-emerald-700 dark:text-emerald-400 bg-emerald-500/10 border border-emerald-500/30 px-1.5 py-0.5 rounded">
                                  Modrinth{pack.version ? ` · v${pack.version}` : ''}
                                </span>
                              )}
                              <ContentSourceBadges item={pack} />
                              {(pending || moving) && (
                                <span className="text-[10px] text-slate-500 dark:text-neutral-400 flex items-center gap-1">
                                  <RefreshCw className="w-3 h-3 animate-spin" /> 处理中…
                                </span>
                              )}
                            </div>
                            <p className="text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5">{pack.description || '本地资源包'}</p>
                            <div className="text-[10px] text-slate-400 dark:text-neutral-500 font-mono mt-0.5 truncate">
                              {pack.fileName} · {formatContentBytes(pack.sizeBytes)}
                            </div>
                          </div>
                        </div>

                        <div className="flex items-center gap-2 shrink-0">
                          <button
                            type="button"
                            onClick={() => { void handleToggleContent('resourcepack', pack); }}
                            disabled={contentBusy}
                            className={`text-xs px-3 py-1 rounded font-medium transition-colors cursor-pointer disabled:cursor-not-allowed disabled:opacity-50 ${
                              isEnabled
                                ? 'bg-emerald-500/15 text-emerald-700 dark:text-emerald-300 border border-emerald-500/30'
                                : 'bg-slate-200 dark:bg-neutral-800 text-slate-600 dark:text-neutral-400'
                            }`}
                          >
                            {isEnabled ? '已启用' : '已停用'}
                          </button>
                          <button
                            type="button"
                            onClick={() => requestRemoveContent('resourcepack', pack)}
                            disabled={contentBusy}
                            className="p-1.5 text-slate-400 dark:text-neutral-500 hover:text-red-500 dark:hover:text-red-400 rounded hover:bg-slate-100 dark:hover:bg-neutral-800 transition-colors cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed"
                            title="移入实例内容回收目录"
                            aria-label={`移除资源包 ${pack.name}`}
                          >
                            <Trash2 className="w-3.5 h-3.5" />
                          </button>
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>
          )}

          {/* TAB 5: INSTANCE SETTINGS & JAVA RUNTIME */}
          {activeTab === 'patch' && (
            <div className="space-y-5">
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-1.5">
                <p className="text-xs font-semibold text-slate-700 dark:text-neutral-300">版本声明覆盖</p>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  覆盖只影响启动参数解析（主类、依赖库、参数等），不会重装或修复文件；
                  依赖库与资源仍从共享核心读取。保存前会先校验，改错不会写入。
                </p>
                <p className="text-[11px] text-slate-500 dark:text-neutral-500">
                  当前版本：<span className="font-mono">{patchVersionId || '未安装'}</span>
                  {patchExists ? '（已有覆盖）' : '（无覆盖）'}
                </p>
              </div>

              {patchMessage && (
                <div role="alert" className="flex items-start gap-2 p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300">
                  <AlertTriangle className="w-4 h-4 shrink-0" />
                  <span>{patchMessage}</span>
                </div>
              )}

              {patchBusy && !patchLoaded ? (
                <p className="text-xs text-slate-500">正在读取…</p>
              ) : patchExists || patchContent ? (
                <>
                  <textarea
                    value={patchContent}
                    onChange={(e) => setPatchContent(e.target.value)}
                    spellCheck={false}
                    className="w-full h-64 px-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 font-mono text-[11px] leading-relaxed"
                    placeholder={`{\n  "id": "${patchVersionId}"\n}`}
                  />
                  <div className="flex items-center gap-2">
                    <button
                      type="button"
                      onClick={handleSavePatch}
                      disabled={patchBusy}
                      className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-60 text-white text-xs font-semibold transition-colors cursor-pointer"
                    >
                      {patchBusy ? '处理中…' : '保存覆盖'}
                    </button>
                    {patchExists && (
                      <button
                        type="button"
                        onClick={handleDeletePatch}
                        disabled={patchBusy}
                        className="px-3 py-1.5 rounded-lg bg-slate-200 hover:bg-slate-300 dark:bg-neutral-800 dark:hover:bg-neutral-700 disabled:opacity-60 text-slate-700 dark:text-neutral-200 text-xs transition-colors cursor-pointer"
                      >
                        删除覆盖，恢复核心声明
                      </button>
                    )}
                  </div>
                </>
              ) : (
                <button
                  type="button"
                  onClick={handleCreatePatch}
                  className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors cursor-pointer"
                >
                  创建覆盖
                </button>
              )}
            </div>
          )}

          {activeTab === 'settings' && (
            <div className="space-y-5">
              <p className="text-xs text-slate-500 dark:text-neutral-400">这里保存实例名称、分组、Java、内存与 JVM 等独立配置；加载器、模组、光影包与资源包请使用上方对应页签管理。</p>
              <label className="block text-xs space-y-2"><span>实例名称</span><input required maxLength={80} value={name} onChange={e => setName(e.target.value)} className="w-full px-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800" /></label>
              <label className="block text-xs space-y-2"><span>说明</span><textarea maxLength={4096} value={description} onChange={e => setDescription(e.target.value)} className="w-full px-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800" /></label>
              <label className="flex gap-2 text-xs items-center"><input type="checkbox" checked={favorite} onChange={e => setFavorite(e.target.checked)} />收藏此实例</label>
              {/* Partition / Grouping */}
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2">
                <label className="text-xs font-semibold text-slate-800 dark:text-neutral-200 block">
                  实例分组
                </label>
                <AppSelect
                  value={partitionName}
                  onChange={setPartitionName}
                  options={groups.map((group) => ({
                    value: group.name,
                    label: group.name,
                    hint: group.isDefault ? '默认分组' : `${group.instanceCount} 个实例`,
                  }))}
                  ariaLabel="实例分组"
                  placeholder={defaultGroup || '选择分组'}
                />
                <p className="text-[11px] text-slate-500 dark:text-neutral-500">
                  分组在版本实例页的「分组管理」中创建和删除。
                </p>
              </div>

              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2">
                <div className="flex items-center justify-between gap-3">
                  <label className="text-xs font-semibold text-slate-800 dark:text-neutral-200">
                    实例专属 Java
                  </label>
                  <div className="flex items-center gap-1.5">
                    <ModeToggle
                      active={javaMode === 'global'}
                      onClick={() => setJavaMode('global')}
                      label="跟随全局"
                    />
                    <ModeToggle
                      active={javaMode === 'managed'}
                      onClick={() => setJavaMode('managed')}
                      label="运行时"
                    />
                    <ModeToggle
                      active={javaMode === 'custom'}
                      onClick={() => setJavaMode('custom')}
                      label="指定路径"
                    />
                  </div>
                </div>

                {javaMode === 'global' && (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                    按版本要求的 Java 版本自动匹配运行时；没有匹配项时使用设置页选择的 Java。
                  </p>
                )}

                {javaMode === 'managed' && (
                  <AppSelect
                    value={selectedJavaRuntimeId}
                    onChange={setSelectedJavaRuntimeId}
                    options={javaRuntimes
                      .filter((runtime) => runtime.status === 'ready')
                      .map((runtime) => ({
                        value: runtime.id,
                        label: `${runtime.vendor} ${runtime.majorVersion}`,
                        hint: `${runtime.versionString} · ${runtime.architecture}`,
                      }))}
                    ariaLabel="实例专属 Java 运行时"
                    placeholder="选择 Java 运行时"
                  />
                )}

                {javaMode === 'custom' && (
                  <>
                    <div className="flex items-center gap-2">
                      <input
                        readOnly
                        value={selectedJavaPath ? '已选择 java 可执行文件' : ''}
                        placeholder="尚未选择 java 可执行文件"
                        className="flex-1 px-3 py-2 rounded-lg bg-white dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 text-xs text-slate-700 dark:text-neutral-300"
                      />
                      <button
                        type="button"
                        onClick={handlePickJavaPath}
                        disabled={javaPickBusy}
                        className="shrink-0 px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 disabled:opacity-60 text-xs text-slate-700 dark:text-neutral-300 cursor-pointer"
                      >
                        {javaPickBusy ? '选择中…' : '选择…'}
                      </button>
                    </div>
                    <p className="text-[11px] text-slate-500 dark:text-neutral-500">
                      只记录所选文件的位置，启动时会自动使用该 Java。
                      {javaPickError && <span className="text-rose-500"> {javaPickError}</span>}
                    </p>
                  </>
                )}
              </div>

              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2">
                <div className="flex items-center justify-between gap-3">
                  <label className="text-xs font-semibold text-slate-800 dark:text-neutral-200">
                    旧版 LWJGL2 ARM 适配
                  </label>
                  <div className="flex items-center gap-1.5">
                    <ModeToggle
                      active={lwjgl2Arm64Mode === 'global'}
                      onClick={() => setLwjgl2Arm64Mode('global')}
                      label="跟随全局"
                    />
                    <ModeToggle
                      active={lwjgl2Arm64Mode === 'on'}
                      onClick={() => setLwjgl2Arm64Mode('on')}
                      label="强制开启"
                    />
                    <ModeToggle
                      active={lwjgl2Arm64Mode === 'off'}
                      onClick={() => setLwjgl2Arm64Mode('off')}
                      label="关闭"
                    />
                  </div>
                </div>
                <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                  仅对 1.12.2 及更早的 LWJGL2 生效；适配库放在独立目录，不修改实例 core。若实例运行库由其他方案接管可在此关闭。
                </p>
              </div>

              {/* Dedicated RAM Allocation */}
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-3">
                <div className="flex items-center justify-between gap-3">
                  <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300">
                    内存分配
                  </label>
                  <div className="flex items-center gap-1.5">
                    <ModeToggle
                      active={memoryMode === 'global'}
                      onClick={() => setMemoryMode('global')}
                      label="跟随全局"
                    />
                    <ModeToggle
                      active={memoryMode === 'custom'}
                      onClick={() => setMemoryMode('custom')}
                      label="自定义"
                    />
                  </div>
                </div>
                {memoryMode === 'global' ? (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                    使用全局设置中的最大内存。切换为自定义可为该实例单独分配。
                  </p>
                ) : (
                  <>
                    <div className="flex items-center justify-between">
                      <span className="text-[11px] text-slate-500 dark:text-neutral-400">此实例专属内存</span>
                      <div className="flex items-center gap-2">
                        <input
                          type="number"
                          aria-label="实例最大内存（MB）"
                          min={512}
                          max={memoryUpperMb}
                          step={1}
                          value={memoryDraft}
                          onChange={(event) => {
                            const raw = event.currentTarget.value;
                            setMemoryDraft(raw);
                            const value = Number(raw);
                            if (Number.isInteger(value) && value >= 512 && value <= memoryUpperMb) setMemoryMb(value);
                          }}
                          className="w-28 px-2 py-1 rounded-lg bg-white dark:bg-neutral-900 border border-slate-300 dark:border-neutral-700 font-mono text-xs text-slate-800 dark:text-neutral-200"
                        />
                        <span className="font-mono text-[11px] text-slate-500 dark:text-neutral-400">MB ({(memoryMb / 1024).toFixed(1)} GB)</span>
                      </div>
                    </div>
                    <input
                      type="range"
                      aria-label="调整实例内存"
                      min="512"
                      max={memorySliderMax}
                      step={1}
                      value={Math.min(memoryMb, memorySliderMax)}
                      onChange={(e) => {
                        setMemoryDraft(e.currentTarget.value);
                        setMemoryMb(Number(e.currentTarget.value));
                      }}
                      className="w-full accent-emerald-500 cursor-pointer"
                    />
                  </>
                )}
              </div>

              {/* Custom JVM Args */}
              <div className="p-4 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 space-y-2">
                <div className="flex items-center justify-between gap-3">
                  <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300">
                    JVM 启动参数
                  </label>
                  <div className="flex items-center gap-1.5">
                    <ModeToggle
                      active={jvmMode === 'global'}
                      onClick={() => setJvmMode('global')}
                      label="跟随全局"
                    />
                    <ModeToggle
                      active={jvmMode === 'custom'}
                      onClick={() => setJvmMode('custom')}
                      label="自定义"
                    />
                  </div>
                </div>
                {jvmMode === 'global' ? (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400">
                    不添加额外的 JVM 参数，使用设置页配置的全局 JVM 预设；切换为自定义可为该实例追加参数。
                  </p>
                ) : (
                  <textarea
                    value={jvmArgs}
                    onChange={(e) => setJvmArgs(e.target.value)}
                    rows={2}
                    placeholder="留空表示不加任何额外参数"
                    className="w-full p-2.5 bg-white dark:bg-neutral-950 border border-slate-300 dark:border-neutral-800 rounded-lg text-xs font-mono text-slate-800 dark:text-neutral-200 focus:outline-none focus:border-emerald-500"
                  />
                )}
              </div>
            </div>
          )}
        </fieldset>
        </div>

        {/* Footer */}
        <div className="px-6 py-4 border-t border-slate-200 dark:border-neutral-800 flex items-center justify-between bg-slate-50 dark:bg-neutral-950/70">
          <div className="text-xs">
            {saveError && <p role="alert" className="text-rose-500">{saveError}</p>}
            {notification && (
              <span className="text-emerald-600 dark:text-emerald-400 flex items-center gap-1 font-medium animate-in fade-in">
                <CheckCircle2 className="w-3.5 h-3.5" /> {notification}
              </span>
            )}
          </div>

          <div className="flex items-center gap-2">
            <button
              onClick={onClose}
              className="px-4 py-2 rounded-lg text-xs font-medium text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white cursor-pointer transition-colors"
            >
              取消
            </button>
            <button
              onClick={handleSaveAll}
              disabled={saving || running || !name.trim()}
              title={running ? '实例正在运行，退出游戏后才能保存修改' : undefined}
              className="px-5 py-2 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 shadow-md shadow-emerald-500/20 active:scale-98 transition-all cursor-pointer disabled:opacity-50 disabled:cursor-not-allowed"
            >
              <Save className="w-3.5 h-3.5" />
              <span>{running ? '实例运行中' : saving ? '保存中…' : '保存实例所有修改'}</span>
            </button>
          </div>
        </div>
      </div>

      {/* Sub-modal: Install new loader */}
      {loaderInstallOpen && (
        <div className="fixed inset-0 z-60 flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm animate-in fade-in duration-150">
          <div className="w-full max-w-md bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl p-6 space-y-4">
            <div className="flex items-center justify-between pb-3 border-b border-slate-200 dark:border-neutral-800">
              <h3 className="text-sm font-bold text-slate-900 dark:text-neutral-100 flex items-center gap-2">
                <Layers className="w-4 h-4 text-emerald-500 dark:text-emerald-400" />
                <span>安装 / 更换模组加载器</span>
              </h3>
              <button onClick={() => setLoaderInstallOpen(false)} disabled={isLoaderBusy} className="text-slate-400 hover:text-slate-700 dark:text-neutral-400 dark:hover:text-white cursor-pointer disabled:opacity-40 disabled:cursor-not-allowed">
                <X className="w-4 h-4" />
              </button>
            </div>

            <div className="space-y-3">
              <div>
                <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300 block mb-1.5">
                  选择加载器类型
                </label>
                <div className="grid grid-cols-2 gap-2">
                  {MOD_LOADER_OPTIONS
                    .filter((option) => loaderAvailability.statuses[option.value].status !== 'unsupported')
                    .map((option) => {
                      return (
                        <button
                          key={option.value}
                          type="button"
                          aria-pressed={newLoaderType === option.value}
                          disabled={isLoaderBusy}
                          onClick={() => { setNewLoaderType(option.value); setNewLoaderVer(''); }}
                          className={`p-2.5 rounded-lg text-xs font-bold text-left transition-all cursor-pointer ${
                            newLoaderType === option.value
                              ? 'bg-emerald-500/20 border border-emerald-500 dark:border-emerald-400 text-emerald-700 dark:text-emerald-300'
                              : 'bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 text-slate-700 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-white'
                          } disabled:opacity-40 disabled:cursor-not-allowed`}
                        >
                          {option.label}
                        </button>
                      );
                    })}
                </div>
                {!loaderAvailability.known && (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400 mt-1.5">
                    该 Minecraft 版本尚未包含在构建时的能力快照中；可先选择加载器，再读取官方可用版本。
                  </p>
                )}
                {MOD_LOADER_OPTIONS.some((option) => loaderAvailability.statuses[option.value].status === 'unsupported') && (
                  <p className="text-[11px] text-slate-500 dark:text-neutral-400 mt-1.5">
                    仅显示该 Minecraft 版本有可用构建的加载器；未列出的加载器暂不支持 Minecraft {instance.mcVersion}。
                    {currentModLoader && loaderAvailability.statuses[currentModLoader].status === 'unsupported'
                      ? ` 当前加载器 ${loaderDisplayName(currentLoader)} 不受支持，可卸载后回退原版。`
                      : ''}
                  </p>
                )}
                {MOD_LOADER_OPTIONS.every((option) => loaderAvailability.statuses[option.value].status === 'unsupported') && (
                  <p className="text-[11px] text-amber-700 dark:text-amber-300 mt-1.5">该 Minecraft 版本暂无受支持的模组加载器；关闭此面板后可卸载当前加载器回退原版。</p>
                )}
              </div>

              <div>
                <label className="text-xs font-semibold text-slate-700 dark:text-neutral-300 block mb-1.5">
                  版本选择
                </label>
                {loaderCatalog.loading ? (
                  <div className="flex items-center gap-2 px-3 py-2 text-xs text-slate-500 dark:text-neutral-400">
                    <RefreshCw className="w-3.5 h-3.5 animate-spin" />
                    <span>正在读取 {loaderDisplayName(newLoaderType)} 官方版本…</span>
                  </div>
                ) : installError ? (
                  <div className="p-3 rounded-lg bg-rose-500/10 border border-rose-500/30 text-xs text-rose-700 dark:text-rose-300 space-y-2">
                    <p>{installError}</p>
                    <button type="button" onClick={() => { void loaderCatalog.reload(); }} className="underline font-semibold cursor-pointer">重新读取</button>
                  </div>
                ) : (
                  <AppSelect
                    value={newLoaderVer}
                    onChange={setNewLoaderVer}
                    options={installVersions.map((item) => ({
                      value: item.version,
                      label: item.version,
                      hint: item.recommended ? '官方推荐' : item.stable ? '稳定版' : '预览版',
                    }))}
                    placeholder={installVersions.length > 0 ? '请选择加载器版本' : '该 Minecraft 版本暂无可用版本'}
                    disabled={isLoaderBusy || installVersions.length === 0}
                    ariaLabel="加载器版本"
                  />
                )}
              </div>

              <div className="p-3 rounded-lg bg-slate-100 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-800 text-[11px] text-slate-600 dark:text-neutral-400">
                将基于 Minecraft {instance.mcVersion} 的官方元数据真实下载并安装。Forge/NeoForge 需要可用的 Java 来运行官方安装器；新版本成功前不会删除当前加载器。
              </div>

              <button
                type="button"
                onClick={handleInstallLoader}
                disabled={isLoaderBusy || !installReady}
                className="w-full py-2.5 rounded-xl bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs transition-all cursor-pointer shadow-md disabled:opacity-40 disabled:cursor-not-allowed"
              >
                {loaderActionBusy ? '正在提交安装…' : `安装 ${loaderDisplayName(newLoaderType)}${newLoaderVer ? ` v${newLoaderVer}` : ''}`}
              </button>
            </div>
          </div>
        </div>
      )}

      {pendingRemoveContent && (
        <ConfirmDialog
          title="移除实例内容"
          message={`确认将${pendingRemoveContent.kind === 'mod' ? '模组' : pendingRemoveContent.kind === 'shader' ? '光影包' : '资源包'}「${pendingRemoveContent.name}」移入实例内容回收目录吗？文件不会立即永久删除，但游戏将不再加载它。`}
          confirmLabel="移入回收目录"
          danger
          onConfirm={confirmRemoveContent}
          onCancel={() => setPendingRemoveContent(null)}
        />
      )}

      {confirmUninstallOpen && (
        <ConfirmDialog
          title="卸载模组加载器"
          message="确认卸载当前模组加载器并回退为原版 (Vanilla) 吗？已有 .jar 模组将被停用，但不会被删除。"
          confirmLabel="卸载"
          danger
          onConfirm={confirmUninstallLoader}
          onCancel={() => setConfirmUninstallOpen(false)}
        />
      )}
    </div>
  );
};
