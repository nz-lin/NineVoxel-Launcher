import React from 'react';
import { Coffee, FolderOpen } from 'lucide-react';
import type { JavaRuntime } from '../../types/launcher';
import type { JavaRuntimePanelProps } from '../JavaRuntimePanel';
import { JavaRuntimePanel } from '../JavaRuntimePanel';
import type { SettingsSectionBaseProps } from './types';

interface JavaSectionProps extends SettingsSectionBaseProps {
  javaRuntimes: JavaRuntime[];
  onOpenJavaManager?: () => void;
  onOpenFolder: (path: string) => void;
  /** 由 App.tsx 注入的完整 Java 管理器能力；提供时内嵌完整管理器，未提供时回退精简预览卡。 */
  javaManager?: JavaRuntimePanelProps;
}

/** 「Java 环境」子菜单：内嵌完整 Java 管理器 + 自动下载开关。 */
export const JavaSection: React.FC<JavaSectionProps> = ({
  settings,
  onSave,
  unsupported,
  javaRuntimes,
  onOpenJavaManager,
  onOpenFolder,
  javaManager,
}) => (
  <div className="space-y-6">
    <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-3 shadow-xs">
      <div className="flex items-center justify-between">
        <div className="flex items-center gap-2.5">
          <Coffee className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
          <div>
            <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java 自动下载</h2>
            <p className="text-[11px] text-slate-500 dark:text-neutral-400">
              实例启动时若缺少对应大版本的 Java，可自动下载匹配的运行时。
            </p>
          </div>
        </div>
      </div>
      <label className="flex items-center gap-2 text-xs text-slate-700 dark:text-neutral-300 cursor-pointer">
        <input
          type="checkbox"
          checked={settings.autoDownloadJava}
          disabled={unsupported.has('autoDownloadJava')}
          onChange={(e) => onSave({ ...settings, autoDownloadJava: e.target.checked })}
          className="accent-emerald-500"
        />
        <span>
          缺少所需 Java 版本时自动下载
          {unsupported.has('autoDownloadJava') && <em className="ml-2 not-italic text-amber-600 dark:text-amber-400">尚未支持（仅本次会话）</em>}
        </span>
      </label>
    </div>

    {javaManager ? (
      <JavaRuntimePanel variant="inline" {...javaManager} />
    ) : (
      <div className="p-5 rounded-2xl bg-white dark:bg-neutral-900/50 border border-slate-200 dark:border-neutral-800 space-y-4 shadow-xs">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <Coffee className="w-5 h-5 text-emerald-600 dark:text-emerald-400" />
            <div>
              <h2 className="text-sm font-bold text-slate-900 dark:text-neutral-100">Java 运行时</h2>
              <p className="text-[11px] text-slate-500 dark:text-neutral-400">启动器会自动管理已安装的 Java。</p>
            </div>
          </div>
          <div className="flex items-center gap-2">
            <button type="button" onClick={() => onOpenFolder('Ninevoxel/javaruntime')} className="px-2.5 py-1.5 rounded-lg bg-slate-100 dark:bg-neutral-800 hover:bg-slate-200 dark:hover:bg-neutral-700 text-slate-700 dark:text-neutral-300 text-xs flex items-center gap-1.5 transition-colors cursor-pointer">
              <FolderOpen className="w-3.5 h-3.5 text-slate-400 dark:text-neutral-400" />
              <span>打开目录</span>
            </button>
            {onOpenJavaManager && (
              <button type="button" onClick={onOpenJavaManager} className="px-3 py-1.5 rounded-lg bg-emerald-500 hover:bg-emerald-400 text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-colors cursor-pointer shadow-sm">
                <Coffee className="w-3.5 h-3.5" />
                <span>管理 Java</span>
              </button>
            )}
          </div>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          {javaRuntimes.map((j) => (
            <div key={j.id} className="p-3 rounded-xl bg-slate-50 dark:bg-neutral-950/60 border border-slate-200 dark:border-neutral-800 flex items-center justify-between text-xs">
              <span className="font-bold text-slate-800 dark:text-neutral-200">{j.vendor} · Java {j.majorVersion}</span>
              <span className="text-[10px] text-slate-500 dark:text-neutral-400">{j.status === 'ready' ? '就绪' : j.status}</span>
            </div>
          ))}
        </div>
      </div>
    )}
  </div>
);
