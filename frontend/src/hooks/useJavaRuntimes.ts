/**
 * Java 运行时数据钩子。
 *
 * 把后端 `RuntimeService` 的真实探测结果接到设计稿的界面上：
 * - `list()` 只读缓存、不联网（命中 5 分钟探测缓存时不重新探测）；
 * - `detect(true)` 会重新探测已绑定与已安装的 Java。
 *
 * 后端 DTO 有意不下发绝对路径与安装体积，因此这两个字段在映射后为空，
 * 界面必须显示「—」而不是编造内容。
 */
import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useRef, useState } from 'react';
import { runtimeService, subscribeRuntimeInstallProgress } from '../services/runtime';
import type { JavaRuntime } from '../types/launcher';
import type {
  RuntimeInstallProgress,
  RuntimeProbeWarning,
  RuntimeSummary,
} from '../types/runtime';

/** 发行商标识到可读名称的映射。 */
const VENDOR_LABELS: Record<string, string> = {
  oracle: 'Oracle JDK',
  adoptium: 'Eclipse Temurin',
  microsoft: 'Microsoft OpenJDK',
  zulu: 'Azul Zulu',
  openjdk: 'OpenJDK',
  other: '未知发行商',
  unknown: '未知发行商',
};

/** 架构标识到展示文本的映射。 */
const ARCH_LABELS: Record<string, string> = {
  x64: 'x64',
  x86: 'x86',
  aarch64: 'arm64',
  unknown: '未知架构',
};

/**
 * 把后端的运行时摘要映射成界面使用的结构。
 *
 * @param item 后端探测结果中的单条运行时
 * @returns 界面可直接渲染的运行时
 */
function toDesignRuntime(item: RuntimeSummary): JavaRuntime {
  return {
    id: item.runtimeId,
    majorVersion: item.majorVersion,
    vendor: VENDOR_LABELS[item.vendor] ?? item.vendor,
    versionString: item.fullVersion || '未知版本',
    architecture: ARCH_LABELS[item.arch] ?? item.arch,
    // 后端不下发路径与体积，这里留空，由界面显示「—」。
    folderPath: undefined,
    binaryPath: undefined,
    sizeMb: undefined,
    isDownloadedByLauncher: item.source === 'downloaded',
    // 不兼容的运行时仍列出，但标记为 error 以便界面提示。
    status: item.compatible ? 'ready' : 'error',
    incompatibleReason: item.compatible ? undefined : item.compatibleReason,
  };
}

/** Java 运行时钩子的返回值。 */
export interface JavaRuntimesState {
  /** 探测到的指定路径运行时。 */
  runtimes: JavaRuntime[];
  /** 当前选中的运行时标识；空串表示尚未选择。 */
  selectedRuntimeId: string;
  /** 是否正在探测或读取。 */
  loading: boolean;
  /** 错误文案；为空表示无错误。 */
  error: string | null;
  /** 最近一次探测时间（毫秒时间戳）；0 表示未探测。 */
  probedAtMs: number;
  /** 探测过程中的非致命告警。 */
  warnings: RuntimeProbeWarning[];
  /** 重新读取（refresh 为 true 时绕过缓存重新扫盘）；返回本次是否完整成功。 */
  reload: (refresh?: boolean) => Promise<boolean>;
  /** 选择要使用的运行时。 */
  selectRuntime: (runtimeId: string) => Promise<void>;
  /** 追加一个本机 Java 绑定；不会替换其他已绑定版本。 */
  addLocalRuntime: (javaPath: string) => Promise<void>;
  /** 移除一个本机 Java 绑定；不删除磁盘文件。 */
  removeLocalRuntime: (runtimeId: string) => Promise<void>;
  /** 正在进行的安装进度；null 表示当前没有安装任务。 */
  installProgress: RuntimeInstallProgress | null;
  /**
   * 取消进行中的 Java 运行时安装。
   *
   * 只把取消请求交给后端；进度阶段由 `download.task.changed.v1` 的
   * `cancelled` 事件驱动，不在这里本地伪造取消成功。失败时抛出 AppError，
   * 由调用方决定如何提示。
   */
  cancelInstall: (taskId: string) => Promise<void>;
  /** 收起任务中心已结束的运行时安装显示；进行中的安装不受影响。 */
  clearEndedInstallRecord: () => void;
}

/**
 * 管理 Java 运行时列表与选中状态。
 *
 * @returns 运行时列表、选中项、加载与错误状态，以及重新读取和选择的方法
 */
export function useJavaRuntimes(): JavaRuntimesState {
  const [runtimes, setRuntimes] = useState<JavaRuntime[]>([]);
  const [selectedRuntimeId, setSelectedRuntimeId] = useState('');
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);
  const [probedAtMs, setProbedAtMs] = useState(0);
  const [warnings, setWarnings] = useState<RuntimeProbeWarning[]>([]);
  const [installProgress, setInstallProgress] = useState<RuntimeInstallProgress | null>(null);

  // 卸载后不再回写状态，避免 React 严格模式下旧请求覆盖新结果。
  const cancelledRef = useRef(false);
  // 终止态提示（completed / cancelled）的自动清除定时器；卸载或新任务开始时清掉。
  const autoClearTimerRef = useRef<number | null>(null);

  /** 清除尚未触发的安装进度自动清除定时器。 */
  const clearInstallAutoClear = useCallback(() => {
    if (autoClearTimerRef.current !== null) {
      window.clearTimeout(autoClearTimerRef.current);
      autoClearTimerRef.current = null;
    }
  }, []);

  /** 4 秒后把终态安装进度恢复为空闲，让用户能看见结果又不长期挂着进度条。 */
  const scheduleInstallAutoClear = useCallback(() => {
    clearInstallAutoClear();
    autoClearTimerRef.current = window.setTimeout(() => {
      autoClearTimerRef.current = null;
      if (!cancelledRef.current) setInstallProgress(null);
    }, 4000);
  }, [clearInstallAutoClear]);

  /**
   * 读取运行时列表。
   *
   * @param refresh 为 true 时先绕过缓存重新探测，再读完整列表
   */
  const reload = useCallback(async (refresh = false): Promise<boolean> => {
    setLoading(true);
    setError(null);
    let probeErrorMessage: string | null = null;
    let probeWarnings: RuntimeProbeWarning[] = [];
    try {
      if (refresh) {
        // 先刷新探测缓存。探测失败不影响列表：list() 仍能返回已安装项，
        // 但必须把探测失败作为错误反馈给调用方，不能假报成功。
        try {
          const probe = await runtimeService.detect(true);
          if (cancelledRef.current) return false;
          setProbedAtMs(probe.probedAtMs);
          // detect 只探测本机候选，其 warnings 只取候选级失败原因；
          // 空态聚合提示由下方合并后的 list.warnings 统一给出。
          probeWarnings = probe.warnings.filter(
            (item) => item.code !== 'RUNTIME_NOT_FOUND_001',
          );
        } catch (cause) {
          probeErrorMessage = errorMessage(cause);
        }
      }

      // 列表一律走 list()：detect 只返回「探测到的本机 Java」，**不含启动器
      // 自己安装的运行时**。此前 refresh 分支直接拿 detect 的结果覆盖列表，
      // 导致安装完成后（或点「重新探测」）已安装项全部消失，只剩手动指定的那个。
      const list = await runtimeService.list();
      if (cancelledRef.current) return false;
      setRuntimes(list.items.map(toDesignRuntime));
      setSelectedRuntimeId(list.selectedRuntimeId);
      if (!refresh) {
        // 首次进入只读缓存，探测时间未知，记录的是本次读取的时刻。
        setProbedAtMs(Date.now());
        setWarnings(list.warnings ?? []);
      } else {
        setWarnings([...probeWarnings, ...(list.warnings ?? [])]);
        if (probeErrorMessage) {
          setError(`重新探测 Java 失败：${probeErrorMessage}`);
        }
      }
      return probeErrorMessage === null;
    } catch (cause) {
      if (cancelledRef.current) return false;
      const message = errorMessage(cause);
      setError(message);
      return false;
    } finally {
      if (!cancelledRef.current) setLoading(false);
    }
  }, []);

  /**
   * 选择运行时并同步后端返回的最新列表。
   *
   * @param runtimeId 要选中的运行时标识
   */
  const selectRuntime = useCallback(async (runtimeId: string) => {
    setError(null);
    try {
      const list = await runtimeService.select({ runtimeId });
      if (cancelledRef.current) return;
      setRuntimes(list.items.map(toDesignRuntime));
      setSelectedRuntimeId(list.selectedRuntimeId);
      setWarnings(list.warnings ?? []);
    } catch (cause) {
      if (cancelledRef.current) return;
      const message = errorMessage(cause);
      setError(message);
    }
  }, []);

  /**
   * 追加本机 Java 绑定并同步最新列表。
   *
   * @param javaPath 用户选中的 java 可执行文件路径
   */
  const addLocalRuntime = useCallback(async (javaPath: string) => {
    setError(null);
    try {
      const list = await runtimeService.registerLocal(javaPath);
      if (cancelledRef.current) return;
      setRuntimes(list.items.map(toDesignRuntime));
      setSelectedRuntimeId(list.selectedRuntimeId);
      setWarnings(list.warnings ?? []);
    } catch (cause) {
      if (cancelledRef.current) return;
      const message = errorMessage(cause);
      setError(message);
      throw cause;
    }
  }, []);

  /**
   * 移除本机 Java 绑定并同步最新列表。
   *
   * @param runtimeId 要移除绑定的运行时标识
   */
  const removeLocalRuntime = useCallback(async (runtimeId: string) => {
    setError(null);
    try {
      const list = await runtimeService.unregisterLocal(runtimeId);
      if (cancelledRef.current) return;
      setRuntimes(list.items.map(toDesignRuntime));
      setSelectedRuntimeId(list.selectedRuntimeId);
      setWarnings(list.warnings ?? []);
    } catch (cause) {
      if (cancelledRef.current) return;
      const message = errorMessage(cause);
      setError(message);
      throw cause;
    }
  }, []);

  /**
   * 取消进行中的 Java 安装。
   *
   * 不修改 `installProgress`：取消是否成功以后端事件为准。错误原样抛出，
   * runtimeService 已统一转换为 AppError。
   *
   * @param taskId 安装进度事件关联键（`runtime-install-<runtimeId>`）
   */
  const cancelInstall = useCallback(async (taskId: string) => {
    await runtimeService.cancelInstall(taskId);
  }, []);

  const clearEndedInstallRecord = useCallback(() => {
    clearInstallAutoClear();
    setInstallProgress((current) => {
      if (current === null || current.phase === 'downloading' || current.phase === 'committing' || current.phase === 'idle') {
        return current;
      }
      return null;
    });
  }, [clearInstallAutoClear]);

  useEffect(() => {
    cancelledRef.current = false;
    void reload(false);
    return () => {
      cancelledRef.current = true;
    };
  }, [reload]);

  // 订阅安装进度：后端复用 download.task.changed.v1 推进度，taskId 形如
  // runtime-install-<runtimeId>。此前没有任何组件订阅这个通道，所以下载
  // 过程中界面一片空白；终态时刷新列表，让新装的运行时立刻出现。
  useEffect(() => {
    const unsubscribe = subscribeRuntimeInstallProgress((progress) => {
      if (cancelledRef.current) return;
      setInstallProgress(progress);
      if (progress.phase === 'completed') {
        void reload(false);
        // 「安装完成」留 4 秒让用户看见，然后回到常态，避免进度条一直挂着。
        scheduleInstallAutoClear();
      } else if (progress.phase === 'cancelled') {
        // 用户取消是终态：刷新列表，并保留几秒可读的已取消状态；
        // 不在这里把阶段伪造成 failed 或 completed。
        void reload(false);
        scheduleInstallAutoClear();
      } else if (progress.phase === 'failed') {
        // 失败态保留在界面上，让用户能看到错误码并决定是否重试。
        clearInstallAutoClear();
        void reload(false);
      } else {
        // 新的下载/提交阶段开始：清掉上一轮终态残留的自动清除任务。
        clearInstallAutoClear();
      }
    });
    return () => {
      unsubscribe();
      clearInstallAutoClear();
    };
  }, [clearInstallAutoClear, reload, scheduleInstallAutoClear]);

  return {
    runtimes,
    selectedRuntimeId,
    loading,
    error,
    probedAtMs,
    warnings,
    reload,
    selectRuntime,
    addLocalRuntime,
    removeLocalRuntime,
    installProgress,
    cancelInstall,
    clearEndedInstallRecord,
  };
}
