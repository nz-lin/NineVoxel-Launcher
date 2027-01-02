import React, { useRef, useState } from 'react';
import {
  Palette,
  Check,
  Moon,
  Sun,
  Monitor,
  LayoutDashboard,
  PanelLeft,
  Image as ImageIcon,
  Upload,
  Trash2,
  Loader2,
} from 'lucide-react';
import type { SettingsSectionBaseProps } from './types';
import type { WallpaperMode } from '../../types/launcher';
import { BUILTIN_WALLPAPERS } from '../../data/wallpapers';
import { processWallpaperFile } from '../../services/wallpaper';

/** 壁纸模式单选项。 */
interface WallpaperOption {
  id: Exclude<WallpaperMode, 'custom'>;
  label: string;
  title: string;
  desc: string;
}

const WALLPAPER_OPTIONS: readonly WallpaperOption[] = [
  {
    id: 'auto',
    label: '跟随主题',
    title: '跟随主题（推荐）',
    desc: '深色主题用夜空主视觉，浅色主题用晴空主视觉',
  },
  {
    id: 'dark',
    label: '暗色主视觉',
    title: '暗色主视觉',
    desc: '深蓝夜空与祖母绿浮岛，适合暗色界面',
  },
  {
    id: 'light',
    label: '亮色主视觉',
    title: '亮色主视觉',
    desc: '浅天晴空与薄荷绿浮岛，适合亮色界面',
  },
];

/** 「界面外观」子菜单：主题、启动页壁纸、全局设置页导航布局。 */
export const AppearanceSection: React.FC<SettingsSectionBaseProps> = ({
  settings,
  onSave,
}) => {
  const navMode = settings.settingsNavMode === 'sidebar' ? 'sidebar' : 'tabs';
  const wallpaperMode: WallpaperMode =
    settings.wallpaperMode === 'dark' ||
    settings.wallpaperMode === 'light' ||
    settings.wallpaperMode === 'custom'
      ? settings.wallpaperMode
      : 'auto';
  const customWallpaper = settings.customWallpaper || '';
  const hasCustomWallpaper = customWallpaper.startsWith('data:image/');
  const activeWallpaperMode: WallpaperMode =
    wallpaperMode === 'custom' && !hasCustomWallpaper ? 'auto' : wallpaperMode;

  const fileInputRef = useRef<HTMLInputElement>(null);
  const [processingWallpaper, setProcessingWallpaper] = useState(false);
  const [wallpaperError, setWallpaperError] = useState('');

  const handleWallpaperFile = async (event: React.ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    // 清空 input 值，保证同一张图片修改后可以再次选择并触发 change。
    event.target.value = '';
    if (!file) return;
    setWallpaperError('');
    setProcessingWallpaper(true);
    try {
      const processed = await processWallpaperFile(file);
      onSave({
        ...settings,
        wallpaperMode: 'custom',
        customWallpaper: processed.dataUrl,
        customWallpaperName: file.name,
        customWallpaperTone: processed.tone,
      });
    } catch (cause) {
      setWallpaperError(
        cause instanceof Error && cause.message
          ? cause.message
          : '图片处理失败，请换一张图片重试。',
      );
    } finally {
      setProcessingWallpaper(false);
    }
  };

  const handleRemoveCustomWallpaper = () => {
    setWallpaperError('');
    onSave({
      ...settings,
      wallpaperMode: wallpaperMode === 'custom' ? 'auto' : wallpaperMode,
      customWallpaper: '',
      customWallpaperName: '',
      customWallpaperTone: 'light',
    });
  };

  return (
    <>
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <Palette className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">主题</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">深色、浅色或跟随操作系统自动切换</p>
          </div>
        </div>

        <div role="radiogroup" aria-label="界面主题" className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          {[
            { id: 'dark' as const, label: '深色模式', title: '深色模式 (Dark)', desc: '暗色护眼，体素光影质感，适合长时间沉浸', icon: <Moon className="w-5 h-5" />, iconBox: 'bg-neutral-950 text-amber-400 border-neutral-800' },
            { id: 'light' as const, label: '浅色模式', title: '浅色模式 (Light)', desc: '清爽明亮，高对比度排版，明亮日光下清晰易读', icon: <Sun className="w-5 h-5" />, iconBox: 'bg-amber-50 dark:bg-neutral-800 text-amber-500 border-amber-200 dark:border-neutral-700' },
            { id: 'system' as const, label: '跟随系统', title: '跟随系统 (System)', desc: '随系统自动切换深浅色，重启后保持跟随偏好', icon: <Monitor className="w-5 h-5" />, iconBox: 'bg-slate-100 dark:bg-neutral-800 text-emerald-600 dark:text-emerald-400 border-slate-200 dark:border-neutral-700' },
          ].map((item) => {
            const active = settings.theme === item.id;
            return (
              <button
                key={item.id}
                type="button"
                role="radio"
                aria-checked={active}
                aria-label={item.label}
                onClick={() => onSave({ ...settings, theme: item.id })}
                className={`relative p-4 rounded-xl border cursor-pointer transition-all text-left w-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
                  active
                    ? 'bg-emerald-500/10 border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                    : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-600'
                }`}
              >
                <div className="flex items-start gap-3 min-w-0">
                  <div className={`w-10 h-10 rounded-xl flex items-center justify-center border shadow-inner shrink-0 ${item.iconBox}`}>
                    {item.icon}
                  </div>
                  <div className="min-w-0">
                    <div className="text-xs font-bold text-slate-900 dark:text-white pr-14">{item.title}</div>
                    <div className="text-xs text-slate-500 dark:text-neutral-400 mt-1 leading-relaxed">{item.desc}</div>
                  </div>
                </div>
                {active && (
                  <span className="absolute top-3.5 right-3 text-emerald-600 dark:text-emerald-400 text-xs flex items-center gap-1 font-semibold">
                    <Check className="w-3.5 h-3.5" /> 选用
                  </span>
                )}
              </button>
            );
          })}
        </div>
      </div>

      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <ImageIcon className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">启动页壁纸</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">
              选择主页首屏主视觉，默认随深色 / 浅色主题自动切换；自定义图片只保存在本机
            </p>
          </div>
        </div>

        <div role="radiogroup" aria-label="启动页壁纸" className="grid grid-cols-1 sm:grid-cols-3 gap-3">
          {WALLPAPER_OPTIONS.map((item) => {
            const active = activeWallpaperMode === item.id;
            return (
              <button
                key={item.id}
                type="button"
                role="radio"
                aria-checked={active}
                aria-label={item.label}
                onClick={() => onSave({ ...settings, wallpaperMode: item.id })}
                className={`relative p-3 rounded-xl border cursor-pointer transition-all text-left w-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
                  active
                    ? 'bg-emerald-500/10 border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                    : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-600'
                }`}
              >
                <div className="relative aspect-video w-full rounded-lg overflow-hidden border border-slate-200/80 dark:border-neutral-700/80 bg-slate-100 dark:bg-neutral-800">
                  {item.id === 'auto' ? (
                    <div className="grid grid-cols-2 h-full w-full">
                      <img src={BUILTIN_WALLPAPERS.dark} alt="" className="w-full h-full object-cover" />
                      <img src={BUILTIN_WALLPAPERS.light} alt="" className="w-full h-full object-cover" />
                    </div>
                  ) : (
                    <img
                      src={BUILTIN_WALLPAPERS[item.id]}
                      alt=""
                      className="w-full h-full object-cover"
                    />
                  )}
                </div>
                <div className="mt-2.5 flex items-start justify-between gap-2">
                  <div className="min-w-0">
                    <div className="text-xs font-bold text-slate-900 dark:text-white">{item.title}</div>
                    <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5 leading-relaxed">{item.desc}</div>
                  </div>
                  {active && (
                    <span className="shrink-0 text-emerald-600 dark:text-emerald-400 text-xs flex items-center gap-1 font-semibold mt-0.5">
                      <Check className="w-3.5 h-3.5" />
                    </span>
                  )}
                </div>
              </button>
            );
          })}
        </div>

        <div className="rounded-xl border border-slate-200 dark:border-neutral-700 bg-slate-50/70 dark:bg-neutral-950/50 p-4">
          <div className="flex flex-col sm:flex-row gap-4">
            <div className="relative aspect-video w-full sm:w-52 shrink-0 rounded-xl overflow-hidden border border-slate-200 dark:border-neutral-700 bg-slate-100 dark:bg-neutral-900 flex items-center justify-center">
              {hasCustomWallpaper ? (
                <img
                  src={customWallpaper}
                  alt="自定义壁纸预览"
                  className="w-full h-full object-cover"
                />
              ) : (
                <div className="flex flex-col items-center justify-center gap-1.5 text-slate-400 dark:text-neutral-500 px-4 text-center">
                  <ImageIcon className="w-5 h-5" />
                  <span className="text-[11px] leading-relaxed">还没有选择自定义图片</span>
                </div>
              )}
              {hasCustomWallpaper && activeWallpaperMode === 'custom' && (
                <span className="absolute top-2 left-2 inline-flex items-center gap-1 rounded-md bg-emerald-500/95 px-1.5 py-0.5 text-[10px] font-semibold text-neutral-950 shadow-sm">
                  <Check className="w-3 h-3" /> 使用中
                </span>
              )}
            </div>

            <div className="min-w-0 flex-1 flex flex-col justify-between gap-3">
              <div className="space-y-1">
                <div className="text-xs font-bold text-slate-900 dark:text-neutral-100">自定义壁纸</div>
                <p className="text-[11px] leading-relaxed text-slate-500 dark:text-neutral-400">
                  支持 PNG、JPG、WebP 等常见图片，自动压缩后保存在当前设备，不会上传网络。
                </p>
                {hasCustomWallpaper && (
                  <div className="flex flex-wrap items-center gap-1.5 text-[11px] text-slate-600 dark:text-neutral-300 pt-0.5">
                    <span className="truncate max-w-full">{settings.customWallpaperName || '已选择的自定义图片'}</span>
                    <span className="text-slate-400 dark:text-neutral-500">·</span>
                    <span>{settings.customWallpaperTone === 'dark' ? '深色画面' : '明亮画面'}</span>
                  </div>
                )}
              </div>

              <div className="flex flex-wrap items-center gap-2">
                <input
                  ref={fileInputRef}
                  type="file"
                  accept="image/png,image/jpeg,image/webp,image/avif,image/gif"
                  aria-label="选择自定义壁纸文件"
                  className="hidden"
                  onChange={(event) => { void handleWallpaperFile(event); }}
                />
                <button
                  type="button"
                  disabled={processingWallpaper}
                  onClick={() => fileInputRef.current?.click()}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 disabled:opacity-60 disabled:cursor-wait text-neutral-950 text-xs font-bold transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
                >
                  {processingWallpaper ? (
                    <Loader2 className="w-3.5 h-3.5 animate-spin" />
                  ) : (
                    <Upload className="w-3.5 h-3.5" />
                  )}
                  {processingWallpaper ? '正在处理图片…' : hasCustomWallpaper ? '更换图片' : '选择图片'}
                </button>

                {hasCustomWallpaper && activeWallpaperMode !== 'custom' && (
                  <button
                    type="button"
                    disabled={processingWallpaper}
                    onClick={() => onSave({ ...settings, wallpaperMode: 'custom' })}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-emerald-500/50 bg-emerald-500/10 hover:bg-emerald-500/20 text-emerald-700 dark:text-emerald-300 text-xs font-semibold transition-colors cursor-pointer disabled:opacity-60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
                  >
                    <Check className="w-3.5 h-3.5" /> 使用自定义壁纸
                  </button>
                )}

                {hasCustomWallpaper && (
                  <button
                    type="button"
                    disabled={processingWallpaper}
                    onClick={handleRemoveCustomWallpaper}
                    className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-slate-300 dark:border-neutral-600 hover:bg-slate-100 dark:hover:bg-neutral-800 text-slate-600 dark:text-neutral-300 text-xs font-semibold transition-colors cursor-pointer disabled:opacity-60 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500"
                  >
                    <Trash2 className="w-3.5 h-3.5" /> 移除
                  </button>
                )}
              </div>

              {wallpaperError && (
                <p role="alert" className="text-xs text-rose-600 dark:text-rose-400">
                  {wallpaperError}
                </p>
              )}
            </div>
          </div>
        </div>
      </div>

      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 space-y-4 shadow-xs">
        <div className="flex items-center gap-2.5">
          <LayoutDashboard className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">设置导航布局</h2>
            <p className="text-xs text-slate-500 dark:text-neutral-400">
              切换全局设置分类的展示方式，选择后立即生效并自动保存
            </p>
          </div>
        </div>

        <div role="radiogroup" aria-label="设置导航布局" className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <button
            type="button"
            role="radio"
            aria-checked={navMode === 'tabs'}
            aria-label="顶部页签"
            onClick={() => onSave({ ...settings, settingsNavMode: 'tabs' })}
            className={`p-4 rounded-xl border cursor-pointer transition-all flex items-start justify-between text-left w-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
              navMode === 'tabs'
                ? 'bg-emerald-500/10 border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-700'
            }`}
          >
            <div className="flex items-start gap-3">
              <div className="w-10 h-10 rounded-xl bg-slate-100 dark:bg-neutral-800 text-emerald-600 dark:text-emerald-400 border border-slate-200 dark:border-neutral-700 flex items-center justify-center shrink-0">
                <LayoutDashboard className="w-5 h-5" />
              </div>
              <div>
                <div className="text-xs font-bold text-slate-900 dark:text-white">顶部页签（默认）</div>
                <div className="text-xs text-slate-500 dark:text-neutral-400 mt-0.5 leading-relaxed">
                  五个分类横排在页面顶部，点选切换、横向扫读直观
                </div>
              </div>
            </div>
            {navMode === 'tabs' && <Check className="w-4 h-4 text-emerald-600 dark:text-emerald-400 shrink-0 mt-1" />}
          </button>

          <button
            type="button"
            role="radio"
            aria-checked={navMode === 'sidebar'}
            aria-label="左侧二级菜单"
            onClick={() => onSave({ ...settings, settingsNavMode: 'sidebar' })}
            className={`p-4 rounded-xl border cursor-pointer transition-all flex items-start justify-between text-left w-full focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
              navMode === 'sidebar'
                ? 'bg-emerald-500/10 border-emerald-500/60 ring-1 ring-emerald-500/30 shadow-md'
                : 'bg-slate-50 dark:bg-neutral-950/60 border-slate-200 dark:border-neutral-700 hover:border-slate-300 dark:hover:border-neutral-700'
            }`}
          >
            <div className="flex items-start gap-3">
              <div className="w-10 h-10 rounded-xl bg-slate-100 dark:bg-neutral-800 text-emerald-600 dark:text-emerald-400 border border-slate-200 dark:border-neutral-700 flex items-center justify-center shrink-0">
                <PanelLeft className="w-5 h-5" />
              </div>
              <div>
                <div className="text-xs font-bold text-slate-900 dark:text-white">左侧二级菜单</div>
                <div className="text-xs text-slate-500 dark:text-neutral-400 mt-0.5 leading-relaxed">
                  左侧竖排子菜单并附分类说明，切换后停留在当前分类，可随时回到此处换回
                </div>
              </div>
            </div>
            {navMode === 'sidebar' && <Check className="w-4 h-4 text-emerald-600 dark:text-emerald-400 shrink-0 mt-1" />}
          </button>
        </div>
      </div>
    </>
  );
};
