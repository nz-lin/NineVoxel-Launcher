import React from 'react';
import { Globe } from 'lucide-react';
import type { SettingsSectionBaseProps } from './types';

/** 独立「下载源」子菜单。 */
export const DownloadSection: React.FC<SettingsSectionBaseProps> = ({
  settings,
  onSave,
  saving,
}) => (
  <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
    <div className="flex items-center gap-2.5">
      <Globe className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
      <div>
        <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">下载源</h2>
        <p className="text-[11px] text-slate-500 dark:text-neutral-400">仅影响 Minecraft 文件与元数据；优先使用所选来源，无法获取时回退到官方源。</p>
      </div>
    </div>

    <fieldset disabled={saving} className="disabled:opacity-60">
      <legend className="mb-2 text-xs font-semibold text-slate-800 dark:text-neutral-200">下载源</legend>
      <div className="grid grid-cols-1 sm:grid-cols-3 gap-2.5">
        {[
          { id: 'auto' as const, name: '自动选择（推荐）', desc: '官方优先，慢或失败时自动切换 BMCLAPI' },
          { id: 'official' as const, name: '仅官方源', desc: '只用官方文件与元数据' },
          { id: 'bmclapi' as const, name: 'BMCLAPI 优先', desc: '镜像优先，失败回退官方源' },
        ].map((src) => (
          <label key={src.id} className={`flex items-start gap-2 p-3 rounded-xl border cursor-pointer transition-all ${
            settings.downloadSource === src.id
              ? 'bg-emerald-500/15 border-emerald-500/50 ring-1 ring-emerald-500/20'
              : 'bg-slate-50 dark:bg-neutral-950/40 border-slate-200 dark:border-neutral-800 hover:border-slate-300 dark:hover:border-neutral-700'
          }`}>
            <input type="radio" name="download-source-mode" checked={settings.downloadSource === src.id}
              onChange={() => onSave({ ...settings, downloadSource: src.id })} className="mt-0.5 accent-emerald-500" />
            <span>
              <span className="block text-xs font-bold text-slate-800 dark:text-neutral-200">{src.name}</span>
              <span className="block text-[11px] text-slate-500 dark:text-neutral-400 mt-1">{src.desc}</span>
            </span>
          </label>
        ))}
      </div>
      <p className="mt-2 text-[11px] text-slate-500 dark:text-neutral-400">文件仍会校验完整性；选择 BMCLAPI 优先或以自动模式回退到 BMCLAPI 时，版本信息与校验值也以 BMCLAPI 提供的元数据为准。</p>
    </fieldset>
  </div>
);
