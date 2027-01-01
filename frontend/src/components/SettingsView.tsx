import React, { useEffect, useState } from 'react';
import { Check } from 'lucide-react';
import type { LauncherSettings, JavaRuntime } from '../types/launcher';
import type { JavaRuntimePanelProps } from './JavaRuntimePanel';
import { SETTINGS_SECTIONS, type SettingsSectionId } from './settings/types';
import { LaunchSection } from './settings/LaunchSection';
import { JavaSection } from './settings/JavaSection';
import { DownloadSection } from './settings/DownloadSection';
import { AppearanceSection } from './settings/AppearanceSection';
import { StorageSection } from './settings/StorageSection';
import { AboutSection } from './settings/AboutSection';
import { useCoreMaintenance } from './settings/useCoreMaintenance';

export interface SettingsViewProps {
  settings: LauncherSettings;
  onUpdateSettings: (newSettings: LauncherSettings) => void | Promise<boolean>;
  /** 是否正在写入设置库。 */
  saving?: boolean;
  /** 写入失败的说明；为空表示没有错误。 */
  saveError?: string | null;
  /** 最近一次成功写入后端的时间戳；变化即表示刚刚保存成功。 */
  lastSavedAt?: number | null;
  /** 仅本会话有效、后端尚无对应持久化能力的字段名。 */
  unsupportedFields?: readonly string[];
  javaRuntimes: JavaRuntime[];
  onOpenJavaManager?: () => void;
  onOpenFolder: (path: string) => void;
  /** 完整 Java 管理器所需的领域数据与回调；传入后「Java 环境」内嵌完整管理器。 */
  javaManager?: JavaRuntimePanelProps;
  /** 本机物理内存总量（MiB）；0 或未提供表示未知。 */
  totalMemoryMb?: number;
  /** 当前选中实例：用于重建前显示该实例核心的磁盘空间预估。 */
  selectedInstanceId?: string;
  /** 当前选中实例名称；用于重建确认框明确指向哪个实例。 */
  selectedInstanceName?: string;
  /** 启动器版本号；「关于与许可」页签展示，缺失时显示 v—。 */
  appVersion?: string;
}

/**
 * 全局设置壳组件：
 * - 6 个子菜单：运行与启动 / Java 环境 / 下载源 / 界面外观 / 存储与维护 / 关于与许可；
 * - 导航布局默认顶部页签（`settingsNavMode = 'tabs'`），可在「界面外观」内切换为左侧二级子菜单并持久化；
 * - 切到左侧二级子菜单后停留在「界面外观」，方便立即切回。
 */
export const SettingsView: React.FC<SettingsViewProps> = ({
  settings,
  onUpdateSettings,
  saving = false,
  saveError = null,
  lastSavedAt = null,
  unsupportedFields = [],
  javaRuntimes,
  onOpenJavaManager,
  onOpenFolder,
  javaManager,
  totalMemoryMb,
  selectedInstanceId,
  selectedInstanceName,
  appVersion,
}) => {
  const [localSettings, setLocalSettings] = useState<LauncherSettings>(settings);
  const [activeSection, setActiveSection] = useState<SettingsSectionId>('launch');
  const [savedBadge, setSavedBadge] = useState(false);
  const unsupported = new Set(unsupportedFields);
  const maintenance = useCoreMaintenance(selectedInstanceId, selectedInstanceName);

  useEffect(() => {
    setLocalSettings(settings);
  }, [settings]);

  useEffect(() => {
    if (lastSavedAt === null) return undefined;
    setSavedBadge(true);
    const timer = setTimeout(() => setSavedBadge(false), 1500);
    return () => clearTimeout(timer);
  }, [lastSavedAt]);

  const handleSave = (updated: LauncherSettings) => {
    const previous = localSettings;
    setLocalSettings(updated);
    void Promise.resolve(onUpdateSettings(updated)).then((ok) => {
      if (ok === false) {
        setLocalSettings((current) => (current === updated ? previous : current));
      }
    });
  };

  const navMode = localSettings.settingsNavMode === 'sidebar' ? 'sidebar' : 'tabs';

  const handleTabKeyDown = (event: React.KeyboardEvent<HTMLDivElement>, isVertical: boolean) => {
    const prevKey = isVertical ? 'ArrowUp' : 'ArrowLeft';
    const nextKey = isVertical ? 'ArrowDown' : 'ArrowRight';
    if (event.key !== prevKey && event.key !== nextKey) return;
    event.preventDefault();
    const index = SETTINGS_SECTIONS.findIndex((item) => item.id === activeSection);
    const delta = event.key === nextKey ? 1 : -1;
    const next = SETTINGS_SECTIONS[(index + delta + SETTINGS_SECTIONS.length) % SETTINGS_SECTIONS.length];
    setActiveSection(next.id);
    document.getElementById(`settings-tab-${next.id}`)?.focus();
  };

  const renderPanel = () => {
    switch (activeSection) {
      case 'launch':
        return (
          <LaunchSection
            settings={localSettings}
            onSave={handleSave}
            saving={saving}
            unsupported={unsupported}
            totalMemoryMb={totalMemoryMb}
            saveError={saveError}
          />
        );
      case 'java':
        return (
          <JavaSection
            settings={localSettings}
            onSave={handleSave}
            saving={saving}
            unsupported={unsupported}
            javaRuntimes={javaRuntimes}
            onOpenJavaManager={onOpenJavaManager}
            onOpenFolder={onOpenFolder}
            javaManager={javaManager}
          />
        );
      case 'download':
        return (
          <DownloadSection
            settings={localSettings}
            onSave={handleSave}
            saving={saving}
            unsupported={unsupported}
          />
        );
      case 'appearance':
        return (
          <AppearanceSection
            settings={localSettings}
            onSave={handleSave}
            saving={saving}
            unsupported={unsupported}
          />
        );
      case 'storage':
        return <StorageSection onOpenFolder={onOpenFolder} maintenance={maintenance} />;
      case 'about':
        return <AboutSection appVersion={appVersion} />;
    }
  };

  return (
    <div className="flex-1 overflow-y-auto bg-slate-100 dark:bg-neutral-950 p-6 flex flex-col transition-colors duration-150">
      <div className="flex flex-col md:flex-row md:items-center justify-between gap-4 pb-4 mb-5 border-b border-slate-200 dark:border-neutral-700/80">
        <div>
          <h1 className="text-xl font-bold text-slate-900 dark:text-neutral-100 flex flex-wrap items-center gap-2">
            <span>全局设置</span>
            {savedBadge && (
              <span className="text-xs text-emerald-700 dark:text-emerald-400 font-semibold bg-emerald-500/10 border border-emerald-500/30 px-2 py-0.5 rounded-full animate-in fade-in flex items-center gap-1">
                <Check className="w-3 h-3" /> 已自动保存
              </span>
            )}
            {saving && <span className="text-xs text-slate-500 dark:text-neutral-400 font-medium">保存中…</span>}
            {saveError && (
              <span className="text-xs text-rose-600 dark:text-rose-400 font-medium bg-rose-500/10 border border-rose-500/30 px-2 py-0.5 rounded-full">
                保存失败：{saveError}
              </span>
            )}
          </h1>
          <p className="text-xs text-slate-500 dark:text-neutral-400 mt-1">更改会自动保存；暂不可用的选项会标明。</p>
        </div>
      </div>

      {navMode === 'tabs' && (
        <div className="sticky top-0 z-10 -mt-1 pt-1 pb-4 bg-slate-100 dark:bg-neutral-950 max-w-4xl w-full">
          <div
            role="tablist"
            aria-label="全局设置分类"
            onKeyDown={(e) => handleTabKeyDown(e, false)}
            className="flex flex-wrap items-center gap-1.5 p-1 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 shadow-xs"
          >
            {SETTINGS_SECTIONS.map((item) => {
              const selected = item.id === activeSection;
              return (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  id={`settings-tab-${item.id}`}
                  aria-selected={selected}
                  aria-controls={`settings-panel-${item.id}`}
                  onClick={() => setActiveSection(item.id)}
                  className={`px-4 py-2 rounded-xl text-xs font-semibold transition-all cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
                    selected
                      ? 'bg-emerald-500 text-neutral-950 shadow-sm'
                      : 'text-slate-600 dark:text-neutral-400 hover:text-slate-900 dark:hover:text-neutral-100 hover:bg-slate-100 dark:hover:bg-neutral-800'
                  }`}
                >
                  {item.label}
                </button>
              );
            })}
          </div>
        </div>
      )}

      {navMode === 'sidebar' ? (
        <div className="flex items-start gap-6">
          <div
            role="tablist"
            aria-label="全局设置分类"
            aria-orientation="vertical"
            onKeyDown={(e) => handleTabKeyDown(e, true)}
            className="w-52 shrink-0 space-y-1.5 p-2 rounded-2xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 shadow-xs sticky top-0"
          >
            {SETTINGS_SECTIONS.map((item) => {
              const selected = item.id === activeSection;
              return (
                <button
                  key={item.id}
                  type="button"
                  role="tab"
                  id={`settings-tab-${item.id}`}
                  aria-selected={selected}
                  aria-controls={`settings-panel-${item.id}`}
                  onClick={() => setActiveSection(item.id)}
                  className={`w-full text-left px-3 py-2.5 rounded-xl transition-colors cursor-pointer focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-emerald-500 ${
                    selected
                      ? 'bg-emerald-500/15 border border-emerald-500/30 text-emerald-800 dark:text-emerald-300'
                      : 'border border-transparent text-slate-700 dark:text-neutral-300 hover:bg-slate-100 dark:hover:bg-neutral-800/70'
                  }`}
                >
                  <div className="text-xs font-bold">{item.label}</div>
                  <div className="text-[11px] text-slate-500 dark:text-neutral-400 mt-0.5">{item.desc}</div>
                </button>
              );
            })}
          </div>
          <div
            role="tabpanel"
            id={`settings-panel-${activeSection}`}
            aria-labelledby={`settings-tab-${activeSection}`}
            className="flex-1 min-w-0 max-w-4xl space-y-6"
          >
            {renderPanel()}
          </div>
        </div>
      ) : (
        <div
          role="tabpanel"
          id={`settings-panel-${activeSection}`}
          aria-labelledby={`settings-tab-${activeSection}`}
          className="max-w-4xl w-full space-y-6"
        >
          {renderPanel()}
        </div>
      )}
      <p className="max-w-4xl text-xs leading-relaxed text-slate-500 dark:text-neutral-400">
        NineVoxel Launcher 是非官方第三方启动器，与 Mojang Studios、Microsoft 或《Minecraft》官方无关联。
      </p>
    </div>
  );
};
