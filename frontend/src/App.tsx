import { errorMessage, toAppError } from './services/errors'
import React, { useState, useEffect, useMemo, useRef } from 'react';
import { TitleBar } from './components/TitleBar';
import { Sidebar } from './components/Sidebar';
import { AppOverlays } from './components/AppOverlays';
import { findView, type NavTab, type ViewRenderProps } from './views/registry';
import { CreateInstanceModal } from './components/CreateInstanceModal';
import { BatchCreateInstancesModal } from './components/BatchCreateInstancesModal';
import { InstanceDetailModal, type InstanceDetailTab } from './components/InstanceDetailModal';
import { JavaRuntimeManagerModal } from './components/JavaRuntimeManagerModal';
import type { JavaRuntimePanelProps } from './components/JavaRuntimePanel';
import { JavaRequiredDialog } from './components/JavaRequiredDialog';
import { InstanceTrashModal } from './components/InstanceTrashModal';
import { DownloadsDrawer } from './components/DownloadsDrawer';
import { ConfirmDialog } from './components/ConfirmDialog';
import {
  Instance,
  Account,
  DownloadTask,
  LauncherSettings
} from './types/launcher';
import type { ContentKind } from './types/content';
import type { AccountView } from './types/account';
import { AlertCircle, CheckCircle2, Coffee } from 'lucide-react';
import { useAppRuntime } from './hooks/useAppRuntime';
import { useLauncherSettings } from './hooks/useLauncherSettings';
import { useJavaRuntimes } from './hooks/useJavaRuntimes';
import { useDownloadTasks } from './hooks/useDownloadTasks';
import { useInstances } from './hooks/useInstances';
import { useInstanceGroups } from './hooks/useInstanceGroups';
import { isLaunchActiveState, useLaunchProcess } from './hooks/useLaunchProcess';
import { instanceService, type InstanceConfig } from './services/instance';
import { resolveWallpaper } from './data/wallpapers';
import { launchInstanceFromMenu } from './services/instanceLaunch';
import { useAccounts } from './hooks/useAccounts';
import { runtimeService } from './services/runtime';
import { openGameLogFolder, pickJavaExecutable, validateJavaPath } from './services/launch';
import { minimizeLauncherWindowIfRequested } from './services/window';

/** 未登录时的展示占位：只用于顶栏/侧栏文案，不参与任何启动逻辑。 */
const GUEST_ACCOUNT: Account = {
  id: '',
  username: '未登录',
  uuid: '',
  type: 'offline',
  skinUrl: '',
  active: true,
  createdDate: ''
};

/**
 * 把账号子系统的 AccountView 映射成旧展示组件使用的 Account 模型。
 *
 * 展示组件（顶栏/侧栏/启动页）目前仍消费 `types/launcher` 的 Account；
 * 真实账号数据来自后端，凭证不在此结构中。等这些组件迁移到
 * `AccountView` 后即可删除本函数。
 *
 * @param view 后端账号摘要；null 表示当前没有账号
 * @returns 展示用账号模型
 */
function toDisplayAccount(view: AccountView | null): Account {
  if (!view) {
    return GUEST_ACCOUNT;
  }
  const type: Account['type'] =
    view.kind === 'microsoft' ? 'microsoft' : view.kind === 'offline' ? 'offline' : 'third_party';
  return {
    id: view.id,
    username: view.displayName || view.profile.name,
    uuid: view.profile.id,
    type,
    authServerName: view.kind === 'yggdrasil' ? view.providerId : undefined,
    authServerUrl: view.kind === 'yggdrasil' ? view.providerId : undefined,
    skinUrl: view.profile.skinUrl ?? '',
    capeUrl: view.profile.capeUrl ?? '',
    active: view.selected,
    createdDate: ''
  };
}

export default function App() {
  // 真实运行时信息：顶栏版本号与侧栏下载源状态都来自这里（读不到时如实显示「—」/「未知」）。
  const appRuntime = useAppRuntime();
  const [currentTab, setCurrentTab] = useState<NavTab>('launch');
  const instancesState = useInstances();
  const groupsState = useInstanceGroups();
  const instances = instancesState.instances;
  // 账号改为真实后端：列表、当前账号、登录流程全部来自 AccountService（凭证不出后端）。
  const accountsState = useAccounts();
  // 设置改为走后端持久化：主题与下载线路会真正写进设置库，其余字段仅本次运行有效。
  const launcherSettings = useLauncherSettings({
    // 保存成功后立刻让顶栏与侧栏重新拉快照，不依赖事件通道是否可用。
    onPersisted: () => { void appRuntime.refreshSnapshot(); },
  });
  const settings = launcherSettings.settings;
  // Java 运行时改为真实探测：列表、选中项与重新探测都来自后端 RuntimeService。
  const javaRuntimesState = useJavaRuntimes();
  const javaRuntimes = javaRuntimesState.runtimes;
  // 真实游戏进程：状态快照是唯一真相源，事件只推动刷新。
  const launchProcess = useLaunchProcess();
  /** 是否处于活动启动流程或游戏运行中；终态（exited/failed/cancelled）与空状态不算运行。 */
  // 必须按白名单活动状态判断：从未启动时后端返回零值快照（state 为空串），
// 若用「非终态即活动」会把空状态误判为运行中，导致运行终端绿点常亮闪烁。
  const launchActive = isLaunchActiveState(launchProcess.status?.state);

  // 主题偏好支持 system：系统配色变化时实时更新，实际深浅色与持久化偏好分开保存。
  const [systemPrefersDark, setSystemPrefersDark] = useState<boolean>(() =>
    typeof window !== 'undefined' && typeof window.matchMedia === 'function'
      ? window.matchMedia('(prefers-color-scheme: dark)').matches
      : true
  );
  const effectiveTheme: 'dark' | 'light' = settings.theme === 'system'
    ? (systemPrefersDark ? 'dark' : 'light')
    : settings.theme;
  // 启动页主视觉：跟随主题时自动使用对应亮暗内置图；用户也可固定内置图或本机自定义图片。
  const resolvedWallpaper = resolveWallpaper(settings, effectiveTheme);

  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return undefined;
    const media = window.matchMedia('(prefers-color-scheme: dark)');
    const syncSystemTheme = () => setSystemPrefersDark(media.matches);
    syncSystemTheme();
    media.addEventListener('change', syncSystemTheme);
    return () => media.removeEventListener('change', syncSystemTheme);
  }, []);

  // Synchronize documentElement class for Tailwind CSS v4 dark variant
  useEffect(() => {
    if (effectiveTheme === 'dark') {
      document.documentElement.classList.add('dark');
    } else {
      document.documentElement.classList.remove('dark');
    }
  }, [effectiveTheme]);

  // 下载任务改为真实数据：列表来自后端 DownloadService，进度由事件驱动刷新。
  const downloadTasksState = useDownloadTasks();
  const downloadTasks = downloadTasksState.tasks;
  // 顶栏徽标按任务中心实际展示的进行中条目计数；安装父任务与其文件下载子任务
  // 是不同记录，分别计入，避免已安装完成的任务仍被误当成下载中。
  const activeTaskCount =
    downloadTasks.filter((task) => !['completed', 'failed', 'cancelled'].includes(task.rawState ?? '')).length
    + instances.filter((item) => item.installationState === 'installing').length
    + (javaRuntimesState.installProgress?.phase === 'downloading' || javaRuntimesState.installProgress?.phase === 'committing' ? 1 : 0);

  const [isMaximized, setIsMaximized] = useState(false);

  // Modals & Drawers
  const [createModalOpen, setCreateModalOpen] = useState(false);
  const [batchCreateOpen, setBatchCreateOpen] = useState(false);
  const [detailInstance, setDetailInstance] = useState<Instance | null>(null);
  /** 打开实例详情时落脚的页签：默认 settings，修复入口传 loaders。 */
  const [detailInitialTab, setDetailInitialTab] = useState<InstanceDetailTab>('settings');
  /** 待确认复制的实例；确认后才真正创建副本并后台安装。 */
  const [pendingDuplicateInstance, setPendingDuplicateInstance] = useState<Instance | null>(null);
  /** 模组工坊当前展示的内容类别；从实例详情页签跳转时同步。 */
  const [hubKind, setHubKind] = useState<ContentKind>('mod');
  /**
   * 模组工坊的目标实例 id：从某个实例详情跳转时显式指定，
   * 不修改全局当前实例；为 null 时沿用当前选中实例。
   */
  const [modsTargetInstanceId, setModsTargetInstanceId] = useState<string | null>(null);
  const [pendingDeleteInstance, setPendingDeleteInstance] = useState<Instance | null>(null);
  /** 等待确认的批量移入回收站实例 ID；空数组表示没有待确认操作。 */
  const [pendingBatchDeleteIds, setPendingBatchDeleteIds] = useState<string[]>([]);
  const [pendingForceStop, setPendingForceStop] = useState(false);
  const [pendingGracefulStop, setPendingGracefulStop] = useState(false);
  // 只有本次界面真正发起并观察到的启动才提示退出，避免应用重启后把
  // 上一次会话的终态快照误当成刚结束的游戏。
  const activeLaunchObservedRef = useRef(false);
  const launchAttemptRef = useRef(false);
  const [locallyPreparingInstanceId, setLocallyPreparingInstanceId] = useState('');
  const [javaManagerOpen, setJavaManagerOpen] = useState(false);
  /** 从缺少 Java 的入口打开 Java 管理时，要自动展开并预选的大版本；null 表示普通打开。 */
  const [javaManagerDownloadMajor, setJavaManagerDownloadMajor] = useState<number | null>(null);
  /** 启动被「缺少 Java」拦下时记录待重试的实例与版本要求。 */
  const [javaRequired, setJavaRequired] = useState<{
    instance: Instance;
    requiredMajor: number;
    reason: string;
  } | null>(null);
  /** 用户补齐 Java 后要自动重试的那次启动；为空表示没有待重试项。 */
  const pendingJavaLaunchRef = useRef<Instance | null>(null);
  /** 自动下载 Java 的实际执行函数（定义在下方，用 ref 避免闭包引用顺序问题）。 */
  const downloadRuntimeRef = useRef<(major: number) => void>(() => {})
  const [trashOpen, setTrashOpen] = useState(false);
  const [downloadsOpen, setDownloadsOpen] = useState(false);

  // Toast notification：区分成功与错误语义，并清理上一次定时器，避免旧定时器提前清掉新提示。
  const [toast, setToast] = useState<{ message: string; tone: 'success' | 'error' } | null>(null);
  const toastTimerRef = useRef<number | null>(null);

  useEffect(() => () => {
    if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
  }, []);

  const showToast = (msg: string, tone: 'success' | 'error' = 'success') => {
    setToast({ message: msg, tone });
    if (toastTimerRef.current !== null) window.clearTimeout(toastTimerRef.current);
    toastTimerRef.current = window.setTimeout(() => {
      toastTimerRef.current = null;
      setToast((prev) => (prev?.message === msg ? null : prev));
    }, 2800);
  };

  /**
   * 让用户手动指定外部 Java 可执行文件。
   *
   * 外部 Java 不会被自动发现（不读 JAVA_HOME、不扫 PATH、不遍历安装根），
   * 这是唯一入口：选择 → 后端三层校验 → 追加为独立运行时。
   *
   * 用户取消对话框属正常路径，静默保持原值，不弹错误。
   */
  const handleChooseJavaPath = async (): Promise<{ ok: boolean; canceled?: boolean; message: string }> => {
    let picked;
    try {
      picked = await pickJavaExecutable();
    } catch (cause) {
      return {
        ok: false,
        message: `无法打开文件选择器：${errorMessage(cause)}`,
      };
    }

    if (picked.canceled) {
      // 取消属于正常路径：用 canceled 显式区分，调用方不能把它当成「已补齐 Java」触发重试。
      return { ok: true, canceled: true, message: '已取消选择，保持原有设置。' };
    }
    if (picked.errorCode) {
      return { ok: false, message: picked.errorMessage || '无法打开文件选择器，请重试' };
    }
    if (!picked.javaPath) {
      return { ok: false, message: '未取得 Java 路径，请重试。' };
    }

    // 校验全部在后端完成：存在性 → 可执行性 → java -version。前端不重复判定。
    const validation = await validateJavaPath(picked.javaPath);
    if (!validation.valid) {
      return {
        ok: false,
        message: validation.errorMessage || '该路径未通过 Java 校验，请确认它指向 java 可执行文件。',
      };
    }

    try {
      await javaRuntimesState.addLocalRuntime(picked.javaPath);
    } catch (cause) {
      return {
        ok: false,
        message: `添加本机 Java 失败：${errorMessage(cause)}`,
      };
    }
    const label =
      validation.majorVersion > 0
        ? `Java ${validation.majorVersion}`
        : validation.javaDisplay || picked.javaDisplay;
    return { ok: true, message: `已添加 ${label}：${picked.javaDisplay || '本机 Java'}。可继续选择其他版本共存。` };
  };

  const handleToggleTheme = async () => {
    const nextTheme = effectiveTheme === 'dark' ? 'light' : 'dark';
    const ok = await launcherSettings.updateSettings({ ...settings, theme: nextTheme });
    if (!ok) {
      showToast('主题切换失败，已恢复原主题', 'error');
      return;
    }
    showToast(nextTheme === 'light' ? '已切换为浅色模式' : '已切换为深色模式');
  };

  const currentInstance = instances.find((i) => i.id === instancesState.selectedId) || instances[0];
  // 选中 id 可能因删除/重载失效；对外一律使用实际回退后的实例 id，避免高亮与内容不一致。
  const currentInstanceId = currentInstance?.id ?? '';
  // 模组工坊优先使用显式目标实例；目标已被删除时回退到当前实例。
  const modsTargetInstance = modsTargetInstanceId
    ? instances.find((i) => i.id === modsTargetInstanceId)
    : undefined;
  const modsInstance = modsTargetInstance ?? currentInstance;
  /** 最近一次启动状态所属实例：控制台标题与日志必须对齐同一实例，不能跟着当前选中实例跑。 */
  const launchInstance = launchProcess.status?.instanceId
    ? instances.find((item) => item.id === launchProcess.status?.instanceId)
    : undefined;
  // 真实账号 → 旧展示模型；没有账号时显示「未登录」占位（不参与启动逻辑）。
  const currentAccount = useMemo(
    () => toDisplayAccount(accountsState.currentAccount),
    [accountsState.currentAccount],
  );

  const reportError = (cause: unknown) => {
    showToast(errorMessage(cause), 'error');
  };

  /**
   * 启动实例。
   *
   * 先做一次 Java 就绪检查：缺 Java 是启动阶段唯一「用户可自行修复且不知道
   * 该装什么」的阻塞点，直接报错会把用户推到 Java 管理器里盲猜大版本。
   *
   * `allowJavaPrompt=false` 用于「用户刚补齐 Java 后的自动重试」：此时如果
   * 仍不满足，应当如实报错，而不是再弹一次同一个对话框形成循环。
   */
  const startInstanceGame = async (instance: Instance, allowJavaPrompt = true) => {
    if (launchAttemptRef.current) return;
    launchAttemptRef.current = true;
    setLocallyPreparingInstanceId(instance.id);
    if (instance.installationState !== 'installed') {
      showToast(
        instance.installationState === 'damaged' || instance.installationState === 'incomplete'
          ? '实例核心文件已损坏或不完整，请先校验修复或重新安装。'
          : '请先在实例列表完成游戏资源安装。',
      );
      setCurrentTab('instances');
      launchAttemptRef.current = false;
      setLocallyPreparingInstanceId('');
      return;
    }
    if (allowJavaPrompt) {
      try {
        const readiness = await instanceService.checkLaunchJava(instance.id);
        if (!readiness.ready) {
          pendingJavaLaunchRef.current = instance;
          setJavaRequired({
            instance,
            requiredMajor: readiness.requiredJavaMajor,
            reason: readiness.message,
          });
          if (launcherSettings.settings.autoDownloadJava && readiness.requiredJavaMajor > 0) {
            showToast(`未找到 Java ${readiness.requiredJavaMajor}，已按设置自动开始下载`)
            downloadRuntimeRef.current(readiness.requiredJavaMajor)
          }
          launchAttemptRef.current = false;
          setLocallyPreparingInstanceId('');
          return;
        }
      } catch {
        // 检查本身失败不阻断启动：真正的启动会给出权威错误，
        // 在这里拦下反而可能把一个能玩的实例变成「打不开」。
      }
    }
    try {
      activeLaunchObservedRef.current = true;
      await launchProcess.start(instance.id, currentAccount.id);
      // launch.closeOnLaunch：游戏进程真正启动成功后最小化启动器主窗口。
      void minimizeLauncherWindowIfRequested(launcherSettings.settings.closeOnLaunch);
      showToast(`正在启动 ${instance.name}。`);
    } catch (cause) {
      reportError(cause);
    } finally {
      launchAttemptRef.current = false;
      setLocallyPreparingInstanceId('');
    }
  };

  /** 关闭「缺少 Java」对话框，放弃本次启动。 */
  const dismissJavaRequired = () => {
    pendingJavaLaunchRef.current = null;
    setJavaRequired(null);
  };

  /** 用户补齐 Java 后自动重试那次被拦下的启动。 */
  const retryPendingJavaLaunch = async () => {
    const pending = pendingJavaLaunchRef.current;
    pendingJavaLaunchRef.current = null;
    setJavaRequired(null);
    if (pending) {
      await startInstanceGame(pending, false);
    }
  };

  /** 对话框内「指定本机 Java」：成功即重试启动，失败把原因留在对话框里。 */
  const handleChooseJavaForLaunch = async (): Promise<{ ok: boolean; canceled?: boolean; message: string }> => {
    const result = await handleChooseJavaPath();
    if (result.ok && !result.canceled) {
      await retryPendingJavaLaunch();
    }
    return result;
  };

  // 下载完成即重试。只在有「待重试启动」时动作：安装可能是用户在 Java 管理器
  // 里主动发起的，那种情况不该突然启动游戏。
  useEffect(() => {
    if (!pendingJavaLaunchRef.current) return;
    if (javaRuntimesState.installProgress?.phase !== 'completed') return;
    void retryPendingJavaLaunch();
  }, [javaRuntimesState.installProgress?.phase]);

  const handleLaunchGame = () => {
    if (currentInstance) void startInstanceGame(currentInstance);
  };

  const handleStopGame = () => {
    setPendingGracefulStop(true);
  };

  const confirmGracefulStop = () => {
    setPendingGracefulStop(false);
    void launchProcess.stop(false)
      .then(() => showToast('已请求停止游戏，最多等待 10 秒；若游戏不响应将强制结束。'))
      .catch(reportError);
  };

  const confirmForceStop = () => {
    setPendingForceStop(false);
    void launchProcess.stop(true)
      .then(() => showToast('已请求强制结束游戏进程。'))
      .catch(reportError);
  };

  const lastLaunchNoticeRef = useRef('');
  useEffect(() => {
    const status = launchProcess.status;
    if (!status || !status.launchId || status.state !== 'exited') return;
    if (!activeLaunchObservedRef.current) return;
    activeLaunchObservedRef.current = false;
    const noticeKey = `${status.launchId}:${status.stateChangedAtMs}`;
    if (lastLaunchNoticeRef.current === noticeKey) return;
    lastLaunchNoticeRef.current = noticeKey;
    if (status.outcome === 'crashed') {
      // 启动失败/异常退出由 useLaunchProcess 同步到常驻错误面板，
      // 这里不再弹 2.8 秒后消失的 Toast。
    } else if (status.outcome === 'stop_timeout_killed' || status.stopResult === 'timeout') {
      showToast('普通停止超时，已强制结束游戏进程；未保存的数据可能丢失。');
    } else if (status.outcome === 'force_killed' || status.stopResult === 'killed') {
      showToast('已强制结束游戏进程，未保存的数据可能丢失。');
    } else if (status.outcome === 'exited_normally') {
      showToast('游戏已退出。');
    } else if (status.outcome === 'stopped_by_user') {
      showToast('游戏已响应停止请求并退出。');
    } else {
      showToast('游戏进程已停止。');
    }
  }, [launchProcess.status]);

  useEffect(() => {
    const status = launchProcess.status;
    if (!status || !status.launchId) return;
    if (status.state !== 'exited' && status.state !== 'failed' && status.state !== 'cancelled') {
      activeLaunchObservedRef.current = true;
    }
  }, [launchProcess.status]);

  const handleSelectInstance = (inst: Instance) => {
    void instancesState.select(inst.id).catch(reportError);
  };

  /**
   * 从版本实例菜单启动：目标不是当前实例时，先持久化切换选中，再启动同一个实例。
   *
   * 选择失败时停止本次启动，避免界面显示选中 A、实际却运行 B。缺少 Java 等
   * 启动前提示发生在选择之后，因此选中仍与用户点击的实例一致。
   */
  const handleLaunchFromInstanceMenu = async (inst: Instance) => {
    try {
      await launchInstanceFromMenu(inst, currentInstanceId, instancesState.select, startInstanceGame);
    } catch (cause) {
      reportError(cause);
    }
  };

  const handleCreateInstance = async (config: InstanceConfig) => {
    const created = await instanceService.create(config);
    // Creation is durable even if starting the download fails; retain a retry entry.
    await instancesState.reload();
    void groupsState.reload();
    try {
      await instanceService.select(created.id);
      await instanceService.install(created.id);
      showToast(`已创建 ${created.name}，开始安装游戏资源。`);
    } catch (cause) {
      reportError(cause);
    }
    await instancesState.reload();
    setCurrentTab('instances');
  };

  const handleDeleteInstance = (id: string) => {
    const target = instances.find((item) => item.id === id);
    if (target) setPendingDeleteInstance(target);
  };

  /** 批量创建后刷新列表；安装由后端两个 worker 在后台依次启动，不阻塞关闭弹窗。 */
  const handleBatchCreateInstances = async (inputs: InstanceConfig[]) => {
    const result = await instanceService.batchCreate(inputs);
    await instancesState.reload();
    void groupsState.reload();
    setBatchCreateOpen(false);
    setCurrentTab('instances');
    const firstFailure = result.items.find((item) => item.status === 'failed' && item.message)?.message;
    const summary = `批量新建：成功 ${result.created} 个，跳过 ${result.skipped} 个，失败 ${result.failed} 个`;
    showToast(firstFailure ? `${summary}（${firstFailure}）` : `${summary}。安装将在后台自动进行。`);
  };

  const confirmDeleteInstance = () => {
    const target = pendingDeleteInstance;
    if (!target) return;
    setPendingDeleteInstance(null);
    void (async () => {
      try {
        await instanceService.remove(target.id);
        if (detailInstance?.id === target.id) setDetailInstance(null);
        if (modsTargetInstanceId === target.id) setModsTargetInstanceId(null);
        await instancesState.reload();
        void groupsState.reload();
        showToast('已移入实例回收站，可随时还原。');
      } catch (cause) { reportError(cause); }
    })();
  };

  const openManageInstance = (inst: Instance) => {
    setDetailInitialTab('settings');
    setDetailInstance(inst);
  };

  /** 打开实例详情的加载器页签，直接展示「校验并修复」与「重新安装」。 */
  const openRepairInstance = (inst: Instance) => {
    setDetailInitialTab('loaders');
    setDetailInstance(inst);
  };

  /** 复制实例不自动改写当前选中项；只创建配置并在后台排队安装，存档与模组目录不复制。 */
  const confirmDuplicateInstance = async (inst: Instance) => {
    const copyConfig: InstanceConfig = {
      ...inst,
      name: `${inst.name.slice(0, 70)} (副本)`,
      isFavorite: false,
    };
    const created = await instanceService.create(copyConfig);
    await instancesState.reload();
    void groupsState.reload();
    try {
      await instanceService.install(created.id);
      showToast(`已创建副本「${created.name}」，开始安装游戏资源。`);
    } catch (cause) {
      reportError(cause);
    }
    await instancesState.reload();
  };

  const requestDuplicateInstance = (inst: Instance) => {
    setPendingDuplicateInstance(inst);
  };

  const handleUpdateInstance = async (updated: Instance) => {
    const persisted = await instanceService.update(updated);
    setDetailInstance(persisted);
    await instancesState.reload();
    void groupsState.reload();
    showToast('实例配置已保存。');
  };

  /** 把批量接口的逐项结果压缩成可读的 toast，保留第一条跳过/失败原因。 */
  const showBatchResult = (label: string, result: Awaited<ReturnType<typeof instanceService.batchUpdate>>) => {
    const succeeded = result.items.filter((item) => item.status === 'succeeded').length;
    const skipped = result.items.filter((item) => item.status === 'skipped').length;
    const failed = result.items.filter((item) => item.status === 'failed').length;
    const reason = result.items.find((item) => item.status !== 'succeeded' && item.message)?.message;
    showToast(`${label}：成功 ${succeeded} 个，跳过 ${skipped} 个，失败 ${failed} 个${reason ? `（${reason}）` : ''}`);
  };

  const handleBatchUpdateInstances = async (
    instanceIds: string[],
    patch: { partition?: string; isFavorite?: boolean },
  ): Promise<boolean> => {
    try {
      const result = await instanceService.batchUpdate(instanceIds, patch);
      await instancesState.reload();
      showBatchResult('批量修改', result);
      return true;
    } catch (cause) {
      reportError(cause);
      return false;
    }
  };

  const requestBatchDeleteInstances = (instanceIds: string[]) => {
    if (instanceIds.length > 0) setPendingBatchDeleteIds(instanceIds);
  };

  const confirmBatchDeleteInstances = () => {
    const ids = pendingBatchDeleteIds;
    setPendingBatchDeleteIds([]);
    if (ids.length === 0) return;
    void (async () => {
      try {
        const result = await instanceService.batchDelete(ids);
        await instancesState.reload();
        void groupsState.reload();
        showBatchResult('移入回收站', result);
      } catch (cause) {
        reportError(cause);
      }
    })();
  };

  const handleDetailInstanceChanged = (updated: Instance) => {
    setDetailInstance(updated);
    void instancesState.reload();
  };

  useEffect(() => {
    setDetailInstance((current) => {
      if (!current) return current;
      const latest = instances.find((item) => item.id === current.id);
      if (!latest) return current;
      if (
        current.loader === latest.loader &&
        current.loaderVersion === latest.loaderVersion &&
        current.versionId === latest.versionId &&
        current.installationState === latest.installationState &&
        current.installationProgress === latest.installationProgress &&
        current.installationError === latest.installationError &&
        current.installTaskId === latest.installTaskId &&
        current.verificationStatus === latest.verificationStatus &&
        current.verificationInProgress === latest.verificationInProgress &&
        current.verificationProblemCount === latest.verificationProblemCount
      ) {
        return current;
      }
      return latest;
    });
  }, [instances]);

  const handleCreateGroup = async (name: string) => {
    await groupsState.createGroup(name);
    showToast(`已创建分组「${name}」。`);
  };

  const handleDeleteGroup = async (name: string, moveTo?: string) => {
    await groupsState.deleteGroup(name, moveTo);
    await instancesState.reload();
    showToast(moveTo ? `已将实例迁移到「${moveTo}」并删除分组「${name}」。` : `已删除分组「${name}」。`);
  };

  const handleRetryInstall = (inst: Instance) => {
    void instanceService.install(inst.id).then(instancesState.reload).catch(reportError);
  };

  /** 卡片/表格上的一键校验修复：只补齐缺失或损坏文件；超出修复能力时引导到详情页重装。 */
  const handleRepairCore = async (inst: Instance) => {
    try {
      const report = await instanceService.repairCore(inst.id);
      await instancesState.reload();
      if (report.needsReinstall) {
        openRepairInstance(inst);
        showToast(`自动修复无法覆盖：${report.reason || '部分核心文件需重新安装'}，请在详情页点击「重新安装」。`);
        return report;
      }
      showToast(`实例「${inst.name}」校验修复完成，本次恢复 ${report.repaired} 个文件。`);
      return report;
    } catch (cause) {
      reportError(cause);
      throw cause;
    }
  };

  const handleCancelInstall = (inst: Instance) => {
    void instanceService.cancelInstall(inst.id)
      .then(() => {
        showToast('已请求取消安装，正在清理并释放资源。');
        return instancesState.reload();
      })
      .catch(reportError);
  };

  const handleOpenFolder = (folderPathOrId: string) => {
    if (folderPathOrId === 'Ninevoxel/javaruntime') {
      void runtimeService.openRuntimeFolder().catch(reportError);
      return;
    }
    if (folderPathOrId === 'Ninevoxel/data') {
      void runtimeService.openDataFolder().catch(reportError);
      return;
    }
    if (folderPathOrId === 'Ninevoxel/logs') {
      void openGameLogFolder().catch(reportError);
      return;
    }
    const inst = instances.find(item => item.id === folderPathOrId || item.folderPath === folderPathOrId);
    if (inst) { void instanceService.openFolder(inst.id).catch(reportError); }
    else { showToast('无法打开该目录。'); }
  };

  const handleTrashChanged = async () => {
    await instancesState.reload();
    void groupsState.reload();
  };

  /** 从实例详情的内容页签跳到模组工坊，并预选对应类别。 */
  const handleOpenContentHub = (kind: ContentKind) => {
    setHubKind(kind);
    // 绑定到发起跳转的实例，而不是全局当前选中实例。
    setModsTargetInstanceId(detailInstance?.id ?? null);
    setDetailInstance(null);
    setCurrentTab('mods');
  };

  /** 直接点击侧栏导航进入模组工坊时清除显式目标，恢复沿用当前选中实例。 */
  const handleSelectTab = (tab: NavTab) => {
    if (tab === 'mods') setModsTargetInstanceId(null);
    setCurrentTab(tab);
  };

  // Manage Java Runtimes：安装走真实下载（Azul Zulu 元数据 + SHA-256 校验），
  // 这里只负责发起与提示，进度由后端 download.task.changed.v1 事件驱动。
  const handleDownloadRuntime = (majorVersion: number) => {
    void (async () => {
      try {
        showToast(`正在准备安装 Java ${majorVersion}…`);
        await runtimeService.installSource({
          majorVersion,
          acceptLicense: true,
        });
        showToast(`Java ${majorVersion} 已就绪`);
        // InstallRuntimeSource 在完成校验、解包及落库后才返回。
        void javaRuntimesState.reload(false);
      } catch (cause) {
        if (toAppError(cause).code === 'RUNTIME_INSTALL_CANCELLED_001') {
          showToast('已取消下载 Java 运行时');
          void javaRuntimesState.reload(false);
          return;
        }
        const message = errorMessage(cause);
        showToast(`下载失败：${message}`, 'error');
      }
    })();
  };
  downloadRuntimeRef.current = handleDownloadRuntime

  /** 打开 Java 管理；传入大版本时自动展开下载面板并预选该版本。 */
  const openJavaManager = (initialMajor: number | null = null) => {
    setJavaManagerDownloadMajor(initialMajor && initialMajor > 0 ? initialMajor : null);
    setJavaManagerOpen(true);
  };

  /** 关闭 Java 管理并清空一次性预选，避免下次从普通入口打开时仍自动展开下载。 */
  const closeJavaManager = () => {
    setJavaManagerOpen(false);
    setJavaManagerDownloadMajor(null);
  };

  /** 请求取消当前 Java 运行时安装；阶段切换与终态由后端进度事件驱动。 */
  const handleCancelRuntimeInstall = (taskId: string) => {
    if (!taskId) return;
    void javaRuntimesState.cancelInstall(taskId).catch(reportError);
  };

  // 卸载启动器自己安装的运行时：后端先删目录再删记录，返回最新列表。
  // 本机探测到的 Java 会被后端明确拒绝（不属于启动器管理）。
  const handleDeleteRuntime = (id: string) => {
    void (async () => {
      try {
        await runtimeService.uninstall(id);
        showToast('已删除该 Java 运行时');
        void javaRuntimesState.reload(false);
      } catch (cause) {
        const message = errorMessage(cause);
        showToast(`删除失败：${message}`, 'error');
      }
    })();
  };

  // 移除手动绑定的本机 Java：只删绑定记录，不触碰用户磁盘上的 Java。
  const handleRemoveLocalRuntime = (id: string) => {
    void (async () => {
      try {
        await javaRuntimesState.removeLocalRuntime(id);
        showToast('已移除本机 Java 绑定');
      } catch (cause) {
        showToast(`移除失败：${errorMessage(cause)}`, 'error');
      }
    })();
  };

  // 任务中心：清理范围是下载、实例安装和 Java 运行时三类已结束记录。
  // 只收起历史显示，不卸载实例、不删除已下载文件，也不影响进行中的任务。
  const handleClearEndedTasks = () => {
    void (async () => {
      try {
        await instanceService.clearEndedInstallationTasks();
        await downloadTasksState.clearCompleted();
        javaRuntimesState.clearEndedInstallRecord();
        await instancesState.reload();
        showToast('已清理已结束的任务记录');
      } catch (cause) {
        reportError(cause);
      }
    })();
  };

  const handlePauseDownloadTask = (id: string) => {
    void downloadTasksState.pause(id).catch(reportError);
  };

  const handleResumeDownloadTask = (id: string) => {
    void downloadTasksState.resume(id).catch(reportError);
  };

  const handleCancelDownloadTask = (id: string) => {
    void downloadTasksState.cancel(id).catch(reportError);
  };

  const javaPanelProps: JavaRuntimePanelProps = {
    runtimes: javaRuntimes,
    onDownloadRuntime: handleDownloadRuntime,
    onDeleteRuntime: handleDeleteRuntime,
    onOpenFolder: handleOpenFolder,
    selectedRuntimeId: javaRuntimesState.selectedRuntimeId,
    onSelectRuntime: javaRuntimesState.selectRuntime,
    onReload: () => javaRuntimesState.reload(true),
    loading: javaRuntimesState.loading,
    error: javaRuntimesState.error,
    warnings: javaRuntimesState.warnings,
    probedAtMs: javaRuntimesState.probedAtMs,
    onChooseJavaPath: handleChooseJavaPath,
    onRemoveLocalRuntime: handleRemoveLocalRuntime,
    installProgress: javaRuntimesState.installProgress,
    onCancelInstall: handleCancelRuntimeInstall,
  };

  /** 当前激活视图由注册表解析；未登记页签不渲染任何内容。 */
  const activeView = findView(currentTab);

  /** 视图渲染上下文：按注册表组件所需 props 分组，新增页签无需修改这里以外的渲染分支。 */
  const launchViewProps: ViewRenderProps['launch'] = currentInstance
    ? {
        currentInstance,
        allInstances: instances,
        currentAccount,
        globalMemoryMb: settings.maxMemoryMb,
        heroImage: resolvedWallpaper.src,
        heroTone: resolvedWallpaper.tone,
        onSelectInstance: handleSelectInstance,
        onLaunchGame: handleLaunchGame,
        onRetryInstall: handleRetryInstall,
        locallyPreparing: locallyPreparingInstanceId === currentInstance.id,
        onStopGame: handleStopGame,
        onForceStopGame: () => setPendingForceStop(true),
        launchState: launchProcess.status?.state ?? '',
        launchInstanceId: launchProcess.status?.instanceId ?? '',
        launchError:
          launchProcess.errorInstanceId && launchProcess.errorInstanceId !== currentInstance.id
            ? null
            : launchProcess.error,
        onDismissLaunchError: launchProcess.dismissError,
        onRepairInstance: openRepairInstance,
        onNavigateTab: (tab) => {
          if (tab === 'console') setCurrentTab('console');
          if (tab === 'instances') setCurrentTab('instances');
          if (tab === 'settings') setCurrentTab('settings');
        },
        onOpenFolder: handleOpenFolder,
      }
    : undefined;

  const viewRenderProps: ViewRenderProps = {
    hasCurrentInstance: !!currentInstance,
    launch: launchViewProps,
    instances: {
      instances,
      currentInstanceId,
      activeLaunchInstanceId: launchActive ? (launchProcess.status?.instanceId ?? '') : '',
      globalMemoryMb: settings.maxMemoryMb,
      onSelectCurrent: handleSelectInstance,
      onLaunchInstance: (inst) => {
        void handleLaunchFromInstanceMenu(inst);
      },
      launchingInstanceId: locallyPreparingInstanceId,
      onOpenManageInstance: openManageInstance,
      onOpenCreateModal: () => setCreateModalOpen(true),
      onOpenBatchCreateModal: () => setBatchCreateOpen(true),
      onOpenTrash: () => setTrashOpen(true),
      onDeleteInstance: handleDeleteInstance,
      onDuplicateInstance: requestDuplicateInstance,
      onRetryInstall: handleRetryInstall,
      onRepairCore: handleRepairCore,
      onCancelInstall: handleCancelInstall,
      onBatchUpdate: handleBatchUpdateInstances,
      onBatchDelete: requestBatchDeleteInstances,
      onOpenFolder: handleOpenFolder,
      groups: groupsState.groups,
      defaultGroup: groupsState.defaultGroup,
      onCreateGroup: handleCreateGroup,
      onDeleteGroup: handleDeleteGroup,
    },
    mods: modsInstance ? { currentInstance: modsInstance, instances, initialKind: hubKind } : undefined,
    console: currentInstance
      ? {
          currentInstance: launchInstance ?? currentInstance,
          launchId: launchProcess.status?.launchId ?? '',
          isRunning: launchActive,
          onOpenLogFolder: () => handleOpenFolder('Ninevoxel/logs'),
        }
      : undefined,
    accounts: { controller: accountsState },
    settings: {
      settings,
      onUpdateSettings: launcherSettings.updateSettings,
      saving: launcherSettings.saving,
      saveError: launcherSettings.saveError,
      lastSavedAt: launcherSettings.lastSavedAt,
      unsupportedFields: launcherSettings.unsupportedFields,
      javaRuntimes,
      javaManager: javaPanelProps,
      onOpenJavaManager: () => openJavaManager(),
      onOpenFolder: handleOpenFolder,
      totalMemoryMb: appRuntime.appInfo?.totalMemoryMb,
      selectedInstanceId: currentInstanceId,
      selectedInstanceName: currentInstance?.name,
      appVersion: appRuntime.appInfo?.appVersion,
    },
  };

  return (
    <div className="w-screen h-screen bg-slate-100 dark:bg-neutral-950 text-slate-900 dark:text-neutral-100 flex flex-col overflow-hidden font-sans transition-colors duration-200">
      {/* Desktop Window Frame TitleBar */}
      <TitleBar
        currentInstance={currentInstance}
        currentAccount={currentAccount}
        downloadTasks={downloadTasks}
        activeTaskCount={activeTaskCount}
        onOpenDownloads={() => setDownloadsOpen(true)}
        onOpenConsole={() => setCurrentTab('console')}
        onOpenJavaManager={() => openJavaManager()}
        onToggleMaximize={() => setIsMaximized(!isMaximized)}
        isMaximized={isMaximized}
        theme={effectiveTheme}
        onToggleTheme={handleToggleTheme}
        appVersion={appRuntime.appInfo?.appVersion}
        globalMemoryMb={settings.maxMemoryMb}
      />

      {/* Main Workspace: Sidebar + Viewport */}
      <div className="flex-1 flex overflow-hidden relative">
        <Sidebar
          currentTab={currentTab}
          onSelectTab={handleSelectTab}
          currentAccount={currentAccount}
          activeInstance={currentInstance}
          consoleRunning={launchActive}
          instanceCount={instances.length}
          sourceMode={appRuntime.snapshot?.downloadSourceMode ?? null}
        />

        {/* Dynamic Main View */}
        <main className="flex-1 flex flex-col overflow-hidden relative bg-slate-100 dark:bg-neutral-950">
          {instancesState.error && <div role="alert" className="px-6 py-3 text-xs text-rose-600 dark:text-rose-400 bg-rose-500/10">实例服务：{instancesState.error}<button onClick={() => { void instancesState.reload(); }} className="ml-3 underline">重试</button></div>}
          {!currentInstance && activeView?.requiresInstance && (
            <div className="flex-1 flex flex-col items-center justify-center gap-4 p-8 text-center">
              <h2 className="font-bold text-lg">{instancesState.loading ? '正在读取实例…' : '创建你的第一个 Minecraft 实例'}</h2>
              <p className="text-sm text-slate-500 dark:text-neutral-400">原版游戏资源会安装到独立目录，实例配置会自动保存。</p>
              <button disabled={instancesState.loading || !!instancesState.error} onClick={() => setCreateModalOpen(true)} className="px-5 py-2 rounded-lg bg-emerald-500 text-neutral-950 text-sm font-bold disabled:opacity-40">新建实例</button>
            </div>
          )}

          {activeView && <activeView.component {...viewRenderProps} />}
        </main>
      </div>

      {/* 弹窗编排下沉到 AppOverlays，App 只负责按当前状态组装各项 props。 */}
      <AppOverlays
        batchCreate={
          batchCreateOpen
            ? {
                onClose: () => setBatchCreateOpen(false),
                onBatchCreate: handleBatchCreateInstances,
                existingInstances: instances,
                groups: groupsState.groups,
                defaultGroup: groupsState.defaultGroup,
                globalMemoryMb: settings.maxMemoryMb,
              }
            : null
        }
        createInstance={
          createModalOpen
            ? {
                onClose: () => setCreateModalOpen(false),
                onCreate: handleCreateInstance,
                groups: groupsState.groups,
                defaultGroup: groupsState.defaultGroup,
                globalMemoryMb: settings.maxMemoryMb,
                onOpenJavaManager: (major) => openJavaManager(major),
              }
            : null
        }
        detail={
          detailInstance
            ? {
                // key 保证切换到另一个实例时组件重新挂载，state 不会沿用上一个实例。
                key: `${detailInstance.id}:${detailInitialTab}`,
                instance: detailInstance,
                initialTab: detailInitialTab,
                onClose: () => setDetailInstance(null),
                onUpdateInstance: handleUpdateInstance,
                onInstanceChanged: handleDetailInstanceChanged,
                onOpenFolder: handleOpenFolder,
                onReinstallInstance: handleRetryInstall,
                javaRuntimes,
                groups: groupsState.groups,
                defaultGroup: groupsState.defaultGroup,
                onOpenContentHub: handleOpenContentHub,
                running: launchActive && launchProcess.status?.instanceId === detailInstance.id,
                totalMemoryMb: appRuntime.appInfo?.totalMemoryMb,
              }
            : null
        }
        duplicateConfirm={
          pendingDuplicateInstance
            ? {
                title: '复制实例配置',
                message: `将以「${pendingDuplicateInstance.name}」的配置创建副本「${pendingDuplicateInstance.name.slice(0, 70)} (副本)」并开始下载安装游戏资源（不复制存档与模组文件）。当前选用的实例不会被切换。是否继续？`,
                confirmLabel: '创建并安装副本',
                onConfirm: () => {
                  const target = pendingDuplicateInstance;
                  setPendingDuplicateInstance(null);
                  void confirmDuplicateInstance(target).catch(reportError);
                },
                onCancel: () => setPendingDuplicateInstance(null),
              }
            : null
        }
        javaManager={{
          isOpen: javaManagerOpen,
          onClose: closeJavaManager,
          initialDownloadMajor: javaManagerDownloadMajor,
          ...javaPanelProps,
        }}
        javaRequired={
          javaRequired
            ? {
                isOpen: true,
                instanceName: javaRequired.instance.name,
                requiredMajor: javaRequired.requiredMajor,
                reason: javaRequired.reason,
                installProgress: javaRuntimesState.installProgress,
                onDownload: handleDownloadRuntime,
                onChooseLocal: handleChooseJavaForLaunch,
                onOpenManager: () => {
                  // 大版本未知时无法预选下载项，只能把用户带到管理器里自己判断。
                  dismissJavaRequired();
                  openJavaManager();
                },
                onCancelDownload: handleCancelRuntimeInstall,
                onClose: dismissJavaRequired,
              }
            : null
        }
        trash={
          trashOpen
            ? {
                isOpen: trashOpen,
                onClose: () => setTrashOpen(false),
                onChanged: handleTrashChanged,
              }
            : null
        }
        deleteConfirm={
          pendingDeleteInstance
            ? {
                title: '移入实例回收站',
                message: `确认把「${pendingDeleteInstance.name}」移入回收站？游戏存档会保留，可随时还原或永久删除。`,
                confirmLabel: '移入回收站',
                danger: true,
                onConfirm: confirmDeleteInstance,
                onCancel: () => setPendingDeleteInstance(null),
              }
            : null
        }
        batchDeleteConfirm={
          pendingBatchDeleteIds.length > 0
            ? {
                title: '批量移入实例回收站',
                message: `确认把选中的 ${pendingBatchDeleteIds.length} 个实例移入回收站？游戏存档会保留，可随时还原或永久删除；正在运行的实例会被跳过。`,
                confirmLabel: '移入回收站',
                danger: true,
                onConfirm: confirmBatchDeleteInstances,
                onCancel: () => setPendingBatchDeleteIds([]),
              }
            : null
        }
        forceStopConfirm={
          pendingForceStop
            ? {
                title: '强制结束游戏',
                message: '强制结束会直接关闭游戏进程，游戏可能来不及保存世界数据或配置。仅在普通停止无响应时使用，确认继续？',
                confirmLabel: '强制结束',
                danger: true,
                onConfirm: confirmForceStop,
                onCancel: () => setPendingForceStop(false),
              }
            : null
        }
        gracefulStopConfirm={
          pendingGracefulStop
            ? {
                title: '请求停止游戏',
                message: 'Minecraft 客户端通常不会响应启动器发出的停止请求。继续后启动器最多等待 10 秒；若游戏未自行退出，将强制关闭并可能丢失未保存的世界数据。要安全退出，请在游戏内使用“保存并退出到标题画面”。',
                confirmLabel: '继续请求（超时后强制关闭）',
                danger: true,
                onConfirm: confirmGracefulStop,
                onCancel: () => setPendingGracefulStop(false),
              }
            : null
        }
        downloads={{
          isOpen: downloadsOpen,
          onClose: () => setDownloadsOpen(false),
          tasks: downloadTasks,
          instances,
          runtimeInstallProgress: javaRuntimesState.installProgress,
          onClearCompleted: handleClearEndedTasks,
          onPauseTask: handlePauseDownloadTask,
          onResumeTask: handleResumeDownloadTask,
          onCancelTask: handleCancelDownloadTask,
          onCancelInstall: handleCancelInstall,
          onCancelRuntimeInstall: handleCancelRuntimeInstall,
          operationError: downloadTasksState.error,
        }}
      />

      {/* Floating Toast Notification */}
      {toast && (
        <div
          role={toast.tone === 'error' ? 'alert' : 'status'}
          aria-live={toast.tone === 'error' ? 'assertive' : 'polite'}
          className={`fixed bottom-6 right-6 z-50 bg-white dark:bg-neutral-900 border text-slate-800 dark:text-neutral-100 px-4 py-2.5 rounded-xl shadow-2xl flex items-center gap-2.5 text-xs animate-in slide-in-from-bottom-3 duration-200 ${
            toast.tone === 'error'
              ? 'border-rose-300 dark:border-rose-700'
              : 'border-slate-200 dark:border-neutral-700/80'
          }`}
        >
          {toast.tone === 'error'
            ? <AlertCircle className="w-4 h-4 text-rose-500 dark:text-rose-400 shrink-0" />
            : <CheckCircle2 className="w-4 h-4 text-emerald-500 dark:text-emerald-400 shrink-0" />}
          <span className="font-medium">{toast.message}</span>
        </div>
      )}
    </div>
  );
}
