/**
 * 启动页壁纸偏好、自定义图片读取与裁剪压缩。
 *
 * 壁纸属于外观偏好，其中自定义图片是用户本机媒体文件：前端在本地读取图片，
 * 由用户在 16:9 取景框中拖拽、缩放选择区域，再压缩成体积受控的 JPEG data URL
 * 写入本机 WebView 的 localStorage，不经过后端、不上传网络。这样既能在重启后
 * 保持选择，也避免把大文件路径或原图复制进设置库。
 */
import type { WallpaperMode, WallpaperTone } from '../types/launcher';

/** 本机壁纸偏好存储键。 */
export const WALLPAPER_STORAGE_KEY = 'ninevoxel.wallpaper.v1';

/** 自定义壁纸原文件体积上限（15 MiB），避免把超大原图读入内存。 */
export const MAX_WALLPAPER_FILE_BYTES = 15 * 1024 * 1024;

/** 压缩后 data URL 的长度上限，远低于 WebView localStorage 常见 5 MiB 配额。 */
export const MAX_WALLPAPER_DATA_URL_LENGTH = 3_200_000;

/** 启动页主视觉固定宽高比 16:9。 */
export const WALLPAPER_ASPECT_RATIO = 16 / 9;

/** 自定义壁纸裁剪后的输出尺寸。 */
export const WALLPAPER_OUTPUT_WIDTH = 1920;
export const WALLPAPER_OUTPUT_HEIGHT = 1080;

/** 裁剪取景框允许的最小 / 最大缩放倍数。 */
export const MIN_WALLPAPER_ZOOM = 1;
export const MAX_WALLPAPER_ZOOM = 3;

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

/** 用户选择的本机图片源，尚未裁剪。 */
export interface WallpaperImageSource {
  /** 原始图片的 data URL，用于裁剪弹窗预览。 */
  previewUrl: string;
  /** 原始宽度 / 高度（像素）。 */
  width: number;
  height: number;
  /** 原始文件名，用于界面展示。 */
  fileName: string;
}

/** 原图像素坐标系中的裁剪区域。 */
export interface WallpaperCropArea {
  x: number;
  y: number;
  width: number;
  height: number;
}

/** 裁剪取景框的布局与输出换算结果。 */
export interface WallpaperCropTransform {
  /** 图片显示宽度 / 高度相对于取景框的比例（>= 1 才能铺满）。 */
  displayWidth: number;
  displayHeight: number;
  /** 修正到合法范围后的图片中心偏移（取景框宽 / 高的比例）。 */
  offsetX: number;
  offsetY: number;
  /** 允许的最大中心偏移。 */
  maxOffsetX: number;
  maxOffsetY: number;
  /** 对应原图像素坐标的裁剪区域。 */
  crop: WallpaperCropArea;
}

/** 自定义图片处理结果。 */
export interface ProcessedWallpaper {
  /** 压缩后的 JPEG data URL。 */
  dataUrl: string;
  /** 根据裁剪后画面平均亮度推断的明暗倾向。 */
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

/** 把数值限制在闭区间 [min, max] 内。 */
function clamp(value: number, min: number, max: number): number {
  return Math.max(min, Math.min(max, value));
}

/**
 * 计算 16:9 取景框的图片布局、合法拖拽范围与对应原图裁剪区域。
 *
 * 偏移量为取景框尺寸的比例：0 表示图片居中；正值表示图片向右 / 向下移动，
 * 因此取景框取到的是更靠左 / 更靠上的区域。
 */
export function computeWallpaperTransform(
  naturalWidth: number,
  naturalHeight: number,
  zoom: number,
  offsetX: number,
  offsetY: number,
): WallpaperCropTransform {
  const width = Math.max(1, naturalWidth);
  const height = Math.max(1, naturalHeight);
  const imageRatio = width / height;
  const isWiderThanFrame = imageRatio > WALLPAPER_ASPECT_RATIO;
  // 最小缩放 1 时图片恰好铺满取景框（cover），更大缩放用于放大选取局部。
  const coverDisplayWidth = isWiderThanFrame ? imageRatio / WALLPAPER_ASPECT_RATIO : 1;
  const coverDisplayHeight = isWiderThanFrame ? 1 : WALLPAPER_ASPECT_RATIO / imageRatio;
  const safeZoom = clamp(Number.isFinite(zoom) ? zoom : 1, MIN_WALLPAPER_ZOOM, MAX_WALLPAPER_ZOOM);
  const displayWidth = coverDisplayWidth * safeZoom;
  const displayHeight = coverDisplayHeight * safeZoom;

  const maxOffsetX = Math.max(0, (displayWidth - 1) / 2);
  const maxOffsetY = Math.max(0, (displayHeight - 1) / 2);
  const clampedOffsetX = clamp(Number.isFinite(offsetX) ? offsetX : 0, -maxOffsetX, maxOffsetX);
  const clampedOffsetY = clamp(Number.isFinite(offsetY) ? offsetY : 0, -maxOffsetY, maxOffsetY);

  const cropWidth = width / displayWidth;
  const cropHeight = height / displayHeight;
  const cropX = clamp(
    width / 2 - cropWidth * (clampedOffsetX + 0.5),
    0,
    Math.max(0, width - cropWidth),
  );
  const cropY = clamp(
    height / 2 - cropHeight * (clampedOffsetY + 0.5),
    0,
    Math.max(0, height - cropHeight),
  );

  return {
    displayWidth,
    displayHeight,
    offsetX: clampedOffsetX,
    offsetY: clampedOffsetY,
    maxOffsetX,
    maxOffsetY,
    crop: {
      x: cropX,
      y: cropY,
      width: cropWidth,
      height: cropHeight,
    },
  };
}

/** 读取 File 为 data URL。 */
function readFileAsDataUrl(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      if (typeof reader.result === 'string') resolve(reader.result);
      else reject(new Error('无法读取这张图片，请换一张 PNG、JPG 或 WebP 图片。'));
    };
    reader.onerror = () => reject(new Error('无法读取这张图片，请确认文件未损坏后重试。'));
    reader.readAsDataURL(file);
  });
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

/**
 * 校验并读取用户选择的图片，取得原始尺寸供裁剪弹窗使用。
 *
 * 此阶段不做缩放或压缩，保留完整原图让用户自行框选区域。
 */
export async function loadWallpaperSource(file: File): Promise<WallpaperImageSource> {
  if (!file.type.startsWith('image/')) {
    throw new Error('请选择 PNG、JPG、WebP 等图片文件。');
  }
  if (file.size > MAX_WALLPAPER_FILE_BYTES) {
    throw new Error('图片过大（超过 15 MB），请选择更小的图片。');
  }
  const previewUrl = await readFileAsDataUrl(file);
  const image = await loadImage(previewUrl);
  const width = image.naturalWidth || image.width;
  const height = image.naturalHeight || image.height;
  if (width <= 0 || height <= 0) {
    throw new Error('图片尺寸无效，请换一张图片。');
  }
  return { previewUrl, width, height, fileName: file.name };
}

/** 计算图片平均亮度，决定主视觉上采用深色还是浅色遮罩与文字。 */
function detectWallpaperTone(source: CanvasImageSource): WallpaperTone {
  const sampleCanvas = document.createElement('canvas');
  sampleCanvas.width = 32;
  sampleCanvas.height = 18;
  const context = sampleCanvas.getContext('2d', { willReadFrequently: true });
  if (!context) return 'light';
  context.drawImage(source, 0, 0, sampleCanvas.width, sampleCanvas.height);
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

/**
 * 按用户框选的区域裁剪并压缩为 16:9 JPEG。
 *
 * 裁剪结果固定输出 1920×1080，按质量候选从高到低压缩，确保 data URL 能写入
 * WebView localStorage；同时根据裁剪后的实际画面推断明暗色调。
 */
export async function cropWallpaperSource(
  source: WallpaperImageSource,
  crop: WallpaperCropArea,
): Promise<ProcessedWallpaper> {
  const image = await loadImage(source.previewUrl);
  const imageWidth = image.naturalWidth || image.width || source.width;
  const imageHeight = image.naturalHeight || image.height || source.height;
  const safeCropWidth = clamp(crop.width, 1, imageWidth);
  const safeCropHeight = clamp(crop.height, 1, imageHeight);
  const safeCropX = clamp(crop.x, 0, Math.max(0, imageWidth - safeCropWidth));
  const safeCropY = clamp(crop.y, 0, Math.max(0, imageHeight - safeCropHeight));

  const canvas = document.createElement('canvas');
  canvas.width = WALLPAPER_OUTPUT_WIDTH;
  canvas.height = WALLPAPER_OUTPUT_HEIGHT;
  const context = canvas.getContext('2d');
  if (!context) {
    throw new Error('当前环境无法处理图片，请更新系统 WebView 后重试。');
  }
  context.imageSmoothingEnabled = true;
  context.imageSmoothingQuality = 'high';
  context.drawImage(
    image,
    safeCropX,
    safeCropY,
    safeCropWidth,
    safeCropHeight,
    0,
    0,
    WALLPAPER_OUTPUT_WIDTH,
    WALLPAPER_OUTPUT_HEIGHT,
  );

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
    tone: detectWallpaperTone(canvas),
  };
}
