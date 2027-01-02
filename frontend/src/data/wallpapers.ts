/**
 * 内置启动页主视觉与壁纸解析。
 *
 * 默认提供暗色、亮色两张同一视觉家族的原创体素主视觉；用户可在全局设置中
 * 覆盖为自定义本机图片。这里只负责把持久化偏好解析成最终要渲染的图片与明暗色调，
 * 不直接读写本地存储。
 */
import heroDarkImage from '../assets/images/hero-default.jpg';
import heroLightImage from '../assets/images/hero-light.jpg';
import type { LauncherSettings, WallpaperTone } from '../types/launcher';

/** 内置壁纸地址：暗色夜景与亮色晴空。 */
export const BUILTIN_WALLPAPERS = {
  dark: heroDarkImage,
  light: heroLightImage,
} as const;

/** 解析后的主视觉渲染信息。 */
export interface ResolvedWallpaper {
  /** 实际使用的图片来源：内置明暗或用户自定义。 */
  kind: 'dark' | 'light' | 'custom';
  /** 图片地址；自定义时是压缩后的 data URL。 */
  src: string;
  /** 主视觉明暗倾向，决定遮罩与文字采用深色还是浅色配色。 */
  tone: WallpaperTone;
}

/** 壁纸解析所需的设置字段（避免与后端快照字段耦合）。 */
export type WallpaperSettings = Pick<
  LauncherSettings,
  'wallpaperMode' | 'customWallpaper' | 'customWallpaperTone'
>;

/**
 * 按壁纸偏好与当前实际深浅色主题解析启动页主视觉。
 *
 * - auto：深色主题用暗色主视觉，浅色主题用亮色主视觉；
 * - dark / light：固定使用对应内置主视觉，不受主题影响；
 * - custom：使用已保存的自定义图片；图片为空或偏好异常时回退到 auto。
 *
 * @param settings 壁纸相关设置
 * @param effectiveTheme 当前实际生效的深浅色主题
 */
export function resolveWallpaper(
  settings: WallpaperSettings,
  effectiveTheme: 'dark' | 'light',
): ResolvedWallpaper {
  if (
    settings.wallpaperMode === 'custom' &&
    typeof settings.customWallpaper === 'string' &&
    settings.customWallpaper.startsWith('data:image/')
  ) {
    return {
      kind: 'custom',
      src: settings.customWallpaper,
      tone: settings.customWallpaperTone === 'dark' ? 'dark' : 'light',
    };
  }

  const fixed = settings.wallpaperMode === 'dark' || settings.wallpaperMode === 'light'
    ? settings.wallpaperMode
    : effectiveTheme;
  return {
    kind: fixed,
    src: fixed === 'light' ? heroLightImage : heroDarkImage,
    tone: fixed,
  };
}
