/**
 * 启动页壁纸偏好与自定义图片处理。
 *
 * 壁纸属于外观偏好，其中自定义图片是用户本机媒体文件：前端在本地压缩成
 * 体积受控的 JPEG data URL 后写入本机 WebView 的 localStorage，不经过后端、
 * 不上传网络。这样既能在重启后保持选择，也避免把大文件路径或原图复制进设置库。
 */
import type { WallpaperMode, WallpaperTone } from '../types/launcher';

/** 本机壁纸偏好存储键。 */
export const WALLPAPER_STORAGE_KEY = 'ninevoxel.wallpaper.v1';

/** 自定义壁纸原文件体积上限（15 MiB），避免把超大原图读入内存。 */
export const MAX_WALLPAPER_FILE_BYTES = 15 * 1024 * 1024;

/** 压缩后 data URL 的长度上限，远低于 WebView localStorage 常见 5 MiB 配额。 */
export const MAX_WALLPAPER_DATA_URL_LENGTH = 3_200_000;

/** 图片压缩后的最长边（像素）。 */
const MAX_WALLPAPER_EDGE = 1920;

/** 图片压缩质量候选，从高到低尝试直到体积满足上限。 */
const WALLPAPER_QUALITY_CANDIDATES = [0.84, 0.72, 0.62] as const;

/** 判断自定义图片整体明暗的亮度阈值（0–1）。 */
const WALLPAPER_LIGHT_LUMINANCE_THRESHOLD = 0.56;

/** 持久化的壁纸偏好字段，与 LauncherSettings 中四个壁纸字段一一对应。 */
export interface WallpaperPreference {
  wallpaperMode: WallpaperMode;
  customWallpaper: string;
  customWallpaperName: string;
  customWallpaperTone: WallpaperTone;
}

/** 默认壁纸偏好：跟随界面主题自动切换内置暗色 / 亮色主视觉。 */
export const DEFAULT_WALLPAPER_PREFERENCE: WallpaperPreference = {
  wallpaperMode: 'auto',
  customWallpaper: '',
  customWallpaperName: '',
  customWallpaperTone: 'light',
};

/** 自定义图片处理结果。 */
export interface ProcessedWallpaper {
  /** 压缩后的 JPEG data URL。 */
  dataUrl: string;
  /** 根据图片平均亮度推断的明暗倾向。 */
  tone: WallpaperTone;
}

/** 判断值是否为合法壁纸模式。 */
function isWallpaperMode(value: unknown): value is WallpaperMode {
  return value === 'auto' || value === 'dark' || value === 'light' || value === 'custom';
}

/** 把任意持久化原始值收敛为合法壁纸偏好。 */
export function normalizeWallpaperPreference(raw: unknown): WallpaperPreference {
  if (!raw || typeof raw !== 'object') {
    return { ...DEFAULT_WALLPAPER_PREFERENCE };
  }
  const record = raw as Record<string, unknown>;
  const customWallpaper = typeof record.customWallpaper === 'string' &&
    record.customWallpaper.startsWith('data:image/') &&
    record.customWallpaper.length <= MAX_WALLPAPER_DATA_URL_LENGTH
    ? record.customWallpaper
    : '';
  const rawMode = isWallpaperMode(record.wallpaperMode) ? record.wallpaperMode : 'auto';
  // 自定义模式缺少有效图片时回退跟随主题，避免主视觉直接空白。
  const wallpaperMode: WallpaperMode = rawMode === 'custom' && !customWallpaper ? 'auto' : rawMode;
  const customWallpaperName = typeof record.customWallpaperName === 'string'
    ? record.customWallpaperName.trim().slice(0, 120)
    : '';
  return {
    wallpaperMode,
    customWallpaper,
    customWallpaperName: customWallpaper ? customWallpaperName : '',
    customWallpaperTone: record.customWallpaperTone === 'dark' ? 'dark' : 'light',
  };
}

/** 从本机存储读取壁纸偏好；读取失败或数据损坏时回退默认值。 */
export function loadWallpaperPreference(): WallpaperPreference {
  if (typeof window === 'undefined') {
    return { ...DEFAULT_WALLPAPER_PREFERENCE };
  }
  try {
    const raw = window.localStorage.getItem(WALLPAPER_STORAGE_KEY);
    if (!raw) return { ...DEFAULT_WALLPAPER_PREFERENCE };
    return normalizeWallpaperPreference(JSON.parse(raw));
  } catch {
    return { ...DEFAULT_WALLPAPER_PREFERENCE };
  }
}

/**
 * 把壁纸偏好写入本机存储。
 *
 * 配额不足或 WebView 禁用存储时抛出面向用户的中文错误，调用方据此回滚界面状态。
 */
export function saveWallpaperPreference(preference: WallpaperPreference): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(
      WALLPAPER_STORAGE_KEY,
      JSON.stringify(normalizeWallpaperPreference(preference)),
    );
  } catch {
    throw new Error('壁纸设置保存失败，请检查本机存储空间是否充足。');
  }
}

/** 读取图片，返回可按比例绘制到画布的 HTMLImageElement。 */
function loadImage(source: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new window.Image();
    image.onload = () => resolve(image);
    image.onerror = () => reject(new Error('无法读取这张图片，请换一张 PNG、JPG 或 WebP 图片。'));
    image.src = source;
  });
}

/** 计算图片平均亮度，决定主视觉上采用深色还是浅色遮罩与文字。 */
function detectWallpaperTone(image: HTMLImageElement): WallpaperTone {
  const sampleCanvas = document.createElement('canvas');
  sampleCanvas.width = 32;
  sampleCanvas.height = 18;
  const context = sampleCanvas.getContext('2d', { willReadFrequently: true });
  if (!context) return 'light';
  context.drawImage(image, 0, 0, sampleCanvas.width, sampleCanvas.height);
  const pixels = context.getImageData(0, 0, sampleCanvas.width, sampleCanvas.height).data;
  let totalLuminance = 0;
  let count = 0;
  for (let index = 0; index < pixels.length; index += 4) {
    const alpha = pixels[index + 3] / 255;
    if (alpha <= 0.05) continue;
    // sRGB 权重亮度：人眼对绿色最敏感，直接均值会误判黄绿系亮图。
    const luminance =
      (0.2126 * pixels[index] + 0.7152 * pixels[index + 1] + 0.0722 * pixels[index + 2]) / 255;
    totalLuminance += luminance * alpha;
    count += alpha;
  }
  if (count === 0) return 'light';
  return totalLuminance / count < WALLPAPER_LIGHT_LUMINANCE_THRESHOLD ? 'dark' : 'light';
}

/** 按最长边等比缩放图片，返回压缩后的 JPEG data URL 与明暗倾向。 */
export async function processWallpaperFile(file: File): Promise<ProcessedWallpaper> {
  if (!file.type.startsWith('image/')) {
    throw new Error('请选择 PNG、JPG、WebP 等图片文件。');
  }
  if (file.size > MAX_WALLPAPER_FILE_BYTES) {
    throw new Error('图片过大（超过 15 MB），请选择更小的图片。');
  }

  const objectUrl = URL.createObjectURL(file);
  try {
    const image = await loadImage(objectUrl);
    const naturalWidth = image.naturalWidth || image.width;
    const naturalHeight = image.naturalHeight || image.height;
    if (naturalWidth <= 0 || naturalHeight <= 0) {
      throw new Error('图片尺寸无效，请换一张图片。');
    }

    const scale = Math.min(1, MAX_WALLPAPER_EDGE / Math.max(naturalWidth, naturalHeight));
    const width = Math.max(1, Math.round(naturalWidth * scale));
    const height = Math.max(1, Math.round(naturalHeight * scale));
    const canvas = document.createElement('canvas');
    canvas.width = width;
    canvas.height = height;
    const context = canvas.getContext('2d');
    if (!context) {
      throw new Error('当前环境无法处理图片，请更新系统 WebView 后重试。');
    }
    context.imageSmoothingEnabled = true;
    context.imageSmoothingQuality = 'high';
    context.drawImage(image, 0, 0, width, height);

    let dataUrl = '';
    for (const quality of WALLPAPER_QUALITY_CANDIDATES) {
      dataUrl = canvas.toDataURL('image/jpeg', quality);
      if (dataUrl.length <= MAX_WALLPAPER_DATA_URL_LENGTH) break;
    }
    if (!dataUrl.startsWith('data:image/') || dataUrl.length > MAX_WALLPAPER_DATA_URL_LENGTH) {
      throw new Error('图片压缩后仍然过大，请选择尺寸更小的图片。');
    }

    return {
      dataUrl,
      tone: detectWallpaperTone(image),
    };
  } finally {
    URL.revokeObjectURL(objectUrl);
  }
}
