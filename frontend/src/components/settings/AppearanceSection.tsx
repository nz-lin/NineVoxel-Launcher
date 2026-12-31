import React from 'react';
import { Palette, Check, Moon, Sun, Monitor, LayoutDashboard, PanelLeft } from 'lucide-react';
import type { SettingsSectionBaseProps } from './types';

/** 「界面外观」子菜单：主题 + 全局设置页导航布局（顶部页签 / 左侧二级菜单）。 */
export const AppearanceSection: React.FC<SettingsSectionBaseProps> = ({
  settings,
  onSave,
}) => {
  const navMode = settings.settingsNavMode === 'sidebar' ? 'sidebar' : 'tabs';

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
