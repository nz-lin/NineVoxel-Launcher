/**
 * 启动器设置的状态钩子。
 *
 * 设置服务持久化单一下载源模式（auto / official / bmclapi）与 Java 归档来源。
 * 不支持持久化的字段在 `unsupportedFields` 中列出。
 */
import { errorMessage } from '../services/errors'
import { useCallback, useEffect, useRef, useState } from 'react';
import { INITIAL_SETTINGS } from '../data/defaultSettings';
import type { LauncherSettings } from '../types/launcher';
import {
  SETTINGS_KEY,
  fetchSettingsSnapshot,
  persistTheme,
  updateSettings as updateSettingsRequest,
  updateSingleSetting,
  type SettingsSnapshot,
} from '../services/settings';
import {
  loadWallpaperPreference,
  saveWallpaperPreference,
  type WallpaperPreference,
} from '../services/wallpaper';

/**
 * 只在本会话生效、后端暂无对应设置项的字段。
 *
 * 这些字段属于实例能力（P5-A）或尚未进入阶段的模块。列出来是为了让界面
 * 可以如实提示「此项仅本次运行有效」，而不是让用户以为已经存进设置库。
 */
export const LOCAL_ONLY_FIELDS = [
  'instancesDirectory',
  'javaRuntimeDirectory',
  'accentTheme',
  'enableDiscordRPC',
] as const;

/** 设置钩子的返回结构。 */
export interface LauncherSettingsState {
  /** 当前设置（已合并后端回显）。 */
  settings: LauncherSettings;
  /** 更新设置；会按需写入后端。 */
  updateSettings: (next: LauncherSettings) => Promise<boolean>;
  /** 是否正在写入后端。 */
  saving: boolean;
  /** 写入失败的说明；成功或尚未保存时为 null。 */
  saveError: string | null;
  /** 是否已完成首轮回显（未完成时界面可用初始值，但不应提示「已保存」）。 */
  loaded: boolean;
  /** 仅存在于本地、后端没有对应设置项的字段名。 */
  unsupportedFields: readonly string[];
  /** 最近一次成功写入后端的时间戳；从未成功写入时为 null。 */
  lastSavedAt: number | null;
}

/**
 * 把后端快照里的值合并进启动器设置。
 *
 * @param base 作为基准的本地设置
 * @param snapshot 后端快照
 * @returns 合并后的设置
 */
function mergeSnapshot(base: LauncherSettings, snapshot: SettingsSnapshot): LauncherSettings {
  return {
    ...base,
    // 后端主题支持 light / dark / system；保留 system 偏好值，实际深浅色由 App 按系统偏好解析。
    theme: snapshot.theme === 'light' || snapshot.theme === 'dark' || snapshot.theme === 'system'
      ? snapshot.theme
      : 'system',
    downloadSource: snapshot.downloadSourceMode,
    settingsNavMode: snapshot.settingsNavMode === 'sidebar' ? 'sidebar' : 'tabs',
    // 后端存的是绝对路径；空串表示「未指定」，此时启动器只用自己安装的运行时。
    javaPath: snapshot.launchJavaPath,
    // 兜底：快照字段在「旧后端二进制 + 新前端」或 HMR 混合状态下可能缺失，
    // 非有限值会一路传到界面显示成 `NaN MB`。这里统一回落到默认值。
    maxMemoryMb: Number.isFinite(snapshot.launchMaxMemoryMb)
      ? snapshot.launchMaxMemoryMb
      : INITIAL_SETTINGS.maxMemoryMb,
    minMemoryMb: snapshot.launchMinMemoryMb,
    autoDownloadJava: snapshot.launchAutoDownloadJava,
    jvmPreset: (snapshot.launchJvmPreset as LauncherSettings['jvmPreset']) || 'standard',
    lwjgl2Arm64Mode:
      snapshot.launchLwjgl2Arm64Mode === 'on' || snapshot.launchLwjgl2Arm64Mode === 'off'
        ? snapshot.launchLwjgl2Arm64Mode
        : 'auto',
    fullscreen: snapshot.launchFullscreen,
    resolutionWidth: snapshot.launchResolutionWidth,
    resolutionHeight: snapshot.launchResolutionHeight,
    closeOnLaunch: snapshot.launchCloseOnLaunch,
    skipFileCheck: snapshot.launchSkipFileCheck,
    inGameOverlay: snapshot.launchInGameOverlay,
    inGameOverlayAcknowledged: snapshot.launchInGameOverlayAcknowledged,
    inGameOverlayHotkey: snapshot.launchInGameOverlayHotkey,
  };
}

/**
 * 管理启动器设置并与后端同步。
 *
 * @returns 设置状态与更新函数
 */
/**
 * 设置钩子的可选参数。
 */
export interface UseLauncherSettingsOptions {
  /**
   * 写入成功后触发。
   *
   * 由调用方负责让其它读取方（顶栏、侧栏）重新拉取快照。后端也会广播
   * settings.changed.v1，但那依赖事件通道可用；回调是本地必达的兜底。
   */
  onPersisted?: () => void
}

export function useLauncherSettings(options: UseLauncherSettingsOptions = {}): LauncherSettingsState {
  // 用 ref 保存回调，避免调用方每次渲染传新函数导致 persistChanges 反复重建。
  const onPersistedRef = useRef(options.onPersisted)
  onPersistedRef.current = options.onPersisted
  // 壁纸偏好存放在本机 WebView 存储中（含自定义图片 data URL），首帧即回显避免闪回默认图。
  const [settings, setSettings] = useState<LauncherSettings>(() => ({
    ...INITIAL_SETTINGS,
    ...loadWallpaperPreference(),
  }));
  const [saving, setSaving] = useState(false);
  const [saveError, setSaveError] = useState<string | null>(null);
  const [loaded, setLoaded] = useState(false);
  const [lastSavedAt, setLastSavedAt] = useState<number | null>(null);
  // 记录最后一次写入成功的值，用于判断是否需要再次写盘，避免无意义的重复更新。
  const persistedRef = useRef<{
    theme: string;
    settingsNavMode: string;
    sourceMode: string;
    javaPath: string;
    maxMemoryMb: number;
    minMemoryMb: number;
    autoDownloadJava: boolean;
    jvmPreset: string;
    lwjgl2Arm64Mode: string;
    fullscreen: boolean;
    resolutionWidth: number;
    resolutionHeight: number;
    closeOnLaunch: boolean;
    skipFileCheck: boolean;
    inGameOverlay: boolean;
    inGameOverlayAcknowledged: boolean;
    inGameOverlayHotkey: string;
    wallpaperMode: WallpaperPreference['wallpaperMode'];
    customWallpaper: string;
    customWallpaperName: string;
    customWallpaperTone: WallpaperPreference['customWallpaperTone'];
  } | null>(null);
  // 串行化写入：设置项连续变化时按顺序落盘，避免后发先至覆盖。
  const writeChainRef = useRef<Promise<void>>(Promise.resolve());
  /** 当前已呈现给界面的设置快照，用于写入失败时回滚到上一次状态。 */
  const settingsRef = useRef(settings);
  useEffect(() => {
    settingsRef.current = settings;
  }, [settings]);

  useEffect(() => {
    let cancelled = false;

    void (async () => {
      try {
        const snapshot = await fetchSettingsSnapshot();
        if (cancelled) {
          return;
        }
        setSettings((prev) => mergeSnapshot(prev, snapshot));
        persistedRef.current = {
          theme: snapshot.theme,
          settingsNavMode: snapshot.settingsNavMode,
          sourceMode: snapshot.downloadSourceMode,
          javaPath: snapshot.launchJavaPath,
          maxMemoryMb: snapshot.launchMaxMemoryMb,
          minMemoryMb: snapshot.launchMinMemoryMb,
          autoDownloadJava: snapshot.launchAutoDownloadJava,
          jvmPreset: snapshot.launchJvmPreset,
          lwjgl2Arm64Mode: snapshot.launchLwjgl2Arm64Mode,
          fullscreen: snapshot.launchFullscreen,
          resolutionWidth: snapshot.launchResolutionWidth,
          resolutionHeight: snapshot.launchResolutionHeight,
          closeOnLaunch: snapshot.launchCloseOnLaunch,
          skipFileCheck: snapshot.launchSkipFileCheck,
          inGameOverlay: snapshot.launchInGameOverlay,
          inGameOverlayAcknowledged: snapshot.launchInGameOverlayAcknowledged,
          inGameOverlayHotkey: snapshot.launchInGameOverlayHotkey,
          wallpaperMode: settingsRef.current.wallpaperMode,
          customWallpaper: settingsRef.current.customWallpaper,
          customWallpaperName: settingsRef.current.customWallpaperName,
          customWallpaperTone: settingsRef.current.customWallpaperTone,
        };
      } catch {
        // 读取失败时保留初始值，界面不提示「已保存」；错误由调用方的
        // 其它读取路径（useAppRuntime）统一呈现，这里不重复报错。
      } finally {
        if (!cancelled) {
          setLoaded(true);
        }
      }
    })();

    return () => {
      cancelled = true;
    };
  }, []);

  /**
   * 把与前次不同的字段写入后端。
   *
   * @param next 新设置
   */
  const persistChanges = useCallback(async (next: LauncherSettings): Promise<boolean> => {
    const previous = persistedRef.current;
    const tasks: Array<() => Promise<void>> = [];

    if (previous === null || previous.theme !== next.theme) {
      tasks.push(async () => {
        const ok = await persistTheme(next.theme);
        if (!ok) {
          throw new Error('主题设置保存失败');
        }
      });
    }

    if (previous === null || previous.settingsNavMode !== next.settingsNavMode) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.settingsNavMode, next.settingsNavMode)
      })
    }

    const wantsSource = next.downloadSource;
    if (previous === null || previous.sourceMode !== wantsSource) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.downloadSourceMode, wantsSource);
      });
    }

    // Java 路径：空串是合法值（表示「只用启动器自己安装的运行时」），
    // 因此按原值比较，不把空串当成「未变化」而跳过写入。
    if (previous === null || previous.javaPath !== next.javaPath) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchJavaPath, next.javaPath);
      });
    }

    // 默认分配内存：存储层只校验闭区间，真实上限由界面按物理内存约束。
    if (previous === null || previous.maxMemoryMb !== next.maxMemoryMb) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchMaxMemoryMb, next.maxMemoryMb);
      });
    }

    if (previous === null || previous.minMemoryMb !== next.minMemoryMb) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchMinMemoryMb, next.minMemoryMb)
      })
    }
    if (previous === null || previous.autoDownloadJava !== next.autoDownloadJava) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchAutoDownloadJava, next.autoDownloadJava)
      })
    }
    if (previous === null || previous.jvmPreset !== next.jvmPreset) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchJvmPreset, next.jvmPreset)
      })
    }
    if (previous === null || previous.lwjgl2Arm64Mode !== next.lwjgl2Arm64Mode) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchLwjgl2Arm64Mode, next.lwjgl2Arm64Mode)
      })
    }
    if (previous === null || previous.fullscreen !== next.fullscreen) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchFullscreen, next.fullscreen)
      })
    }
    if (previous === null || previous.resolutionWidth !== next.resolutionWidth) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchResolutionWidth, next.resolutionWidth)
      })
    }
    if (previous === null || previous.resolutionHeight !== next.resolutionHeight) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchResolutionHeight, next.resolutionHeight)
      })
    }
    if (previous === null || previous.closeOnLaunch !== next.closeOnLaunch) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchCloseOnLaunch, next.closeOnLaunch)
      })
    }
    if (previous === null || previous.skipFileCheck !== next.skipFileCheck) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchSkipFileCheck, next.skipFileCheck)
      })
    }
    // 覆盖层开关与确认标记必须在同一次批量更新中落盘：只写入开关而没有确认，
    // 后端仍会拒绝注入；只写入确认而没有开关也会让状态难以解释。
    const overlayEnabledChanged = previous === null || previous.inGameOverlay !== next.inGameOverlay;
    const overlayAckChanged = previous === null || previous.inGameOverlayAcknowledged !== next.inGameOverlayAcknowledged;
    if (overlayEnabledChanged || overlayAckChanged) {
      tasks.push(async () => {
        const changes: Record<string, unknown> = {};
        if (overlayEnabledChanged) {
          changes[SETTINGS_KEY.launchInGameOverlay] = next.inGameOverlay;
        }
        if (overlayAckChanged) {
          changes[SETTINGS_KEY.launchInGameOverlayAcknowledged] = next.inGameOverlayAcknowledged;
        }
        await updateSettingsRequest(changes);
      });
    }
    if (previous === null || previous.inGameOverlayHotkey !== next.inGameOverlayHotkey) {
      tasks.push(async () => {
        await updateSingleSetting(SETTINGS_KEY.launchInGameOverlayHotkey, next.inGameOverlayHotkey)
      })
    }

    // 壁纸偏好保存在本机存储（自定义图片体积可能较大，不适合放进 SQLite 设置表）；
    // 与后端字段一起纳入串行写入链，保证失败时同样可以回滚界面状态。
    if (
      previous === null ||
      previous.wallpaperMode !== next.wallpaperMode ||
      previous.customWallpaper !== next.customWallpaper ||
      previous.customWallpaperName !== next.customWallpaperName ||
      previous.customWallpaperTone !== next.customWallpaperTone
    ) {
      tasks.push(async () => {
        saveWallpaperPreference({
          wallpaperMode: next.wallpaperMode,
          customWallpaper: next.customWallpaper,
          customWallpaperName: next.customWallpaperName,
          customWallpaperTone: next.customWallpaperTone,
        });
      });
    }

    if (tasks.length === 0) {
      return true;
    }

    setSaving(true);
    setSaveError(null);
    let succeeded = false;
    await (writeChainRef.current = writeChainRef.current.then(async () => {
      for (const task of tasks) {
        await task();
      }
      persistedRef.current = {
        theme: next.theme,
        settingsNavMode: next.settingsNavMode,
        sourceMode: wantsSource,
        javaPath: next.javaPath,
        maxMemoryMb: next.maxMemoryMb,
        minMemoryMb: next.minMemoryMb,
        autoDownloadJava: next.autoDownloadJava,
        jvmPreset: next.jvmPreset,
        lwjgl2Arm64Mode: next.lwjgl2Arm64Mode,
        fullscreen: next.fullscreen,
        resolutionWidth: next.resolutionWidth,
        resolutionHeight: next.resolutionHeight,
        closeOnLaunch: next.closeOnLaunch,
        skipFileCheck: next.skipFileCheck,
        inGameOverlay: next.inGameOverlay,
        inGameOverlayAcknowledged: next.inGameOverlayAcknowledged,
        inGameOverlayHotkey: next.inGameOverlayHotkey,
        wallpaperMode: next.wallpaperMode,
        customWallpaper: next.customWallpaper,
        customWallpaperName: next.customWallpaperName,
        customWallpaperTone: next.customWallpaperTone,
      };
      // 写入确实成功才打时间戳；界面据此提示「已自动保存」，
      // 失败时不会走到这里（异常被下面的 catch 接住）。
      setLastSavedAt(Date.now());
      onPersistedRef.current?.();
      succeeded = true;
    }).catch((cause: unknown) => {
      setSaveError(errorMessage(cause));
    }));
    setSaving(false);
    return succeeded;
  }, []);

  /**
   * 更新设置。
   *
   * 只把后端支持的字段写入设置库；其余字段仅在本会话生效，并通过
   * `unsupportedFields` 告知调用方。
   *
   * @param next 新设置
   */
  const updateSettings = useCallback(
    async (next: LauncherSettings): Promise<boolean> => {
      const previous = settingsRef.current;
      settingsRef.current = next;
      setSettings(next);
      const ok = await persistChanges(next);
      if (!ok) {
        // 持久化失败时恢复上一次界面状态，避免界面显示未真正保存的值。
        settingsRef.current = previous;
        setSettings(previous);
      }
      return ok;
    },
    [persistChanges],
  );

  return {
    settings,
    updateSettings,
    saving,
    saveError,
    loaded,
    unsupportedFields: LOCAL_ONLY_FIELDS,
    lastSavedAt,
  };
}
