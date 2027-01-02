/**
 * 启动器默认设置。
 *
 * 这些值只作为首次启动和读取后端快照前的本地基准；真实设置以后端持久化结果为准。
 */
import type { LauncherSettings } from '../types/launcher';

export const INITIAL_SETTINGS: LauncherSettings = {
  settingsNavMode: 'tabs',
  downloadSource: 'official',
  // 空串表示「未指定外部 Java」：启动器只用自己下载安装的运行时。
  // 这里不能放假路径——探测路径来自设置快照，假路径会显示成一个不存在的 Java。
  javaPath: '',
  maxMemoryMb: 8192,
  minMemoryMb: 2048,
  autoDownloadJava: true,
  instancesDirectory: 'Ninevoxel/instances/',
  javaRuntimeDirectory: 'Ninevoxel/javaruntime/',
  theme: 'dark',
  accentTheme: 'emerald',
  fullscreen: false,
  resolutionWidth: 1920,
  resolutionHeight: 1080,
  jvmPreset: 'aikar',
  lwjgl2Arm64Mode: 'auto',
  enableDiscordRPC: true,
  closeOnLaunch: false,
  skipFileCheck: false,
  inGameOverlay: false,
  inGameOverlayAcknowledged: false,
  inGameOverlayHotkey: 'Shift+Tab',
  wallpaperMode: 'auto',
  customWallpaper: '',
  customWallpaperName: '',
  customWallpaperTone: 'light'
};
