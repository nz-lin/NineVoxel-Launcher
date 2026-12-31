import { errorMessage } from '../services/errors'
import React, { useEffect, useState } from 'react';
import { X, Download, AlertCircle, ListChecks } from 'lucide-react';
import type { InstanceConfig } from '../services/instance';
import type { InstanceGroup, LoaderType } from '../types/launcher';
import { MOD_LOADER_OPTIONS, type ModLoaderType } from '../types/loader';
import { useLoaderAvailability, useLoaderVersions } from '../hooks/useLoaderVersions';
import { AppSelect } from './AppSelect';
import { VersionSelectorModal } from './VersionSelectorModal';
import { useModalEscape } from '../hooks/useModalEscape';

interface CreateInstanceModalProps {
  onClose: () => void;
  onCreate: (config: InstanceConfig) => Promise<void>;
  groups: InstanceGroup[];
  defaultGroup: string;
  globalMemoryMb: number;
  /** 版本选择时的 Java 缺失提示可跳转到 Java 管理下载。 */
  onOpenJavaManager?: (major: number) => void;
}

export const CreateInstanceModal: React.FC<CreateInstanceModalProps> = ({
  onClose,
  onCreate,
  groups,
  defaultGroup,
  globalMemoryMb,
  onOpenJavaManager,
}) => {
  const [name, setName] = useState('我的全新世界');
  const [version, setVersion] = useState('');
  const [loaderType, setLoaderType] = useState<LoaderType>('vanilla');
  const [loaderVersion, setLoaderVersion] = useState('');
  const [icon, setIcon] = useState('🟩');
  const [partition, setPartition] = useState(defaultGroup);
  const [memoryMode, setMemoryMode] = useState<'global' | 'custom'>('global');
  const [memoryMb, setMemoryMb] = useState(globalMemoryMb);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [selectorOpen, setSelectorOpen] = useState(false);

  // 新建实例弹窗支持 Esc 关闭；子弹窗与下拉框处于更高优先级，不会被一并关闭。
  useModalEscape(!saving, onClose);
  const field = 'w-full px-3 py-2 rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-300 dark:border-neutral-700 text-sm';
  const modLoader = loaderType === 'vanilla' ? '' : loaderType as ModLoaderType;
  const loaderCatalog = useLoaderVersions(modLoader, version);
  /** 当前 Minecraft 版本下四个加载器的可用性；只用于过滤，不改变版本列表协议。 */
  const loaderAvailability = useLoaderAvailability(version);
  const selectedLoaderStatus = modLoader ? loaderAvailability.statuses[modLoader] : null;
  /** 加载器版本目录查询失败提示；已知不可用由能力快照直接处理，不依赖错误文案。 */
  const loaderCatalogError = loaderCatalog.error;
  /** 已知版本只允许快照中可安装的加载器；未知新版本允许试选，但仍要有真实版本。 */
  const selectedLoaderReady = modLoader !== ''
    && selectedLoaderStatus?.status !== 'unsupported'
    && loaderCatalog.data?.loader === modLoader
    && loaderCatalog.data?.minecraftVersion === version
    && loaderCatalog.data.versions.some((item) => item.version === loaderVersion);
  const canSubmit = name.trim() !== '' && version.trim() !== '' && (loaderType === 'vanilla' || selectedLoaderReady);

  useEffect(() => {
    if (loaderType === 'vanilla') {
      setLoaderVersion('');
      return;
    }
    if (loaderCatalog.data?.loader !== loaderType || loaderCatalog.data?.minecraftVersion !== version) {
      setLoaderVersion('');
      return;
    }
    const available = loaderCatalog.data?.versions ?? [];
    if (available.some((item) => item.version === loaderVersion)) return;
    const recommended = loaderCatalog.data?.recommended;
    setLoaderVersion(recommended || available[0]?.version || '');
  }, [loaderCatalog.data, loaderType, loaderVersion]);

  useEffect(() => {
    // 仅在构建期快照确认该版本没有此加载器时回退；未知新版本保留用户试选。
    if (!version || !modLoader) return;
    if (loaderAvailability.statuses[modLoader].status !== 'unsupported') return;
    setLoaderType('vanilla');
    setLoaderVersion('');
  }, [loaderAvailability.statuses, modLoader, version]);

  const groupOptions = groups.map((group) => ({
    value: group.name,
    label: group.name,
    hint: group.isDefault ? '默认分组' : `${group.instanceCount} 个实例`,
  }));

  const submit = async (event: React.FormEvent) => {
    event.preventDefault();
    if (saving || !canSubmit) return;
    setSaving(true);
    setError(null);
    try {
      await onCreate({
        name: name.trim(),
        mcVersion: version.trim(),
        loader: loaderType,
        loaderVersion: loaderType === 'vanilla' ? '' : loaderVersion,
        partition,
        icon,
        memoryMode,
        memoryMb: memoryMode === 'custom' ? memoryMb : globalMemoryMb,
        // 新建实例默认跟随全局 JVM 预设，避免写死参数覆盖设置页选择的 Aikar / ZGC 等预设。
        jvmMode: 'global',
        jvmArgs: '',
        javaMode: 'global',
        description: '',
        isFavorite: false,
        customJavaPath: '',
        customJavaRuntimeId: '',
      });
      onClose();
    } catch (cause) {
      setError(errorMessage(cause));
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/60 dark:bg-black/80 backdrop-blur-sm">
      <form onSubmit={submit} className="w-full max-w-xl max-h-[85vh] overflow-y-auto bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700 rounded-2xl shadow-2xl">
        <div className="flex justify-between items-center px-6 py-4 border-b border-slate-200 dark:border-neutral-700">
          <div><h2 className="font-bold">新建 Minecraft 实例</h2><p className="text-xs text-slate-500 dark:text-neutral-400 mt-1">创建独立游戏目录并安装原版游戏资源</p></div>
          <button type="button" disabled={saving} onClick={onClose} aria-label="关闭" className="p-2 disabled:opacity-40 cursor-pointer"><X className="w-4 h-4" /></button>
        </div>
        <fieldset disabled={saving} className="p-6 space-y-4 disabled:opacity-60">
          <label className="block text-xs space-y-1.5"><span>实例名称</span><input required maxLength={80} value={name} onChange={e => setName(e.target.value)} className={field} /></label>

          <div className="space-y-1.5">
            <span className="text-xs">Minecraft 版本</span>
            <div className="flex items-center gap-2">
              <div className={`${field} flex-1 min-w-0 font-mono flex items-center ${version ? 'text-slate-800 dark:text-neutral-200' : 'text-slate-400 dark:text-neutral-400'}`}>
                <span className="truncate">{version || '未选择版本'}</span>
              </div>
              <button
                type="button"
                onClick={() => setSelectorOpen(true)}
                className="shrink-0 px-3.5 py-2 rounded-lg bg-emerald-500/15 hover:bg-emerald-500 text-emerald-700 dark:text-emerald-300 hover:text-neutral-950 font-bold text-xs flex items-center gap-1.5 transition-colors cursor-pointer"
              >
                <ListChecks className="w-4 h-4" />
                <span>选择版本</span>
              </button>
            </div>
          </div>

          <div className="space-y-2">
            <span className="text-xs">游戏核心 / 模组加载器</span>
            <div className="grid grid-cols-2 sm:grid-cols-5 gap-2">
              <button type="button" aria-pressed={loaderType === 'vanilla'} onClick={() => { setLoaderType('vanilla'); setLoaderVersion(''); }} className={`p-2.5 rounded-lg border text-xs font-bold transition-colors cursor-pointer ${loaderType === 'vanilla' ? 'bg-emerald-500/15 border-emerald-500 text-emerald-700 dark:text-emerald-300' : 'bg-slate-50 dark:bg-neutral-950 border-slate-200 dark:border-neutral-700 text-slate-600 dark:text-neutral-400'}`}>Vanilla</button>
              {MOD_LOADER_OPTIONS
                .filter((option) => loaderAvailability.statuses[option.value].status !== 'unsupported')
                .map((option) => {
                  return (
                    <button
                      key={option.value}
                      type="button"
                      aria-pressed={loaderType === option.value}
                      onClick={() => { setLoaderType(option.value); setLoaderVersion(''); }}
                      className={`p-2.5 rounded-lg border text-xs font-bold transition-colors cursor-pointer ${loaderType === option.value ? 'bg-emerald-500/15 border-emerald-500 text-emerald-700 dark:text-emerald-300' : 'bg-slate-50 dark:bg-neutral-950 border-slate-200 dark:border-neutral-700 text-slate-600 dark:text-neutral-400'}`}
                    >{option.label}</button>
                  );
                })}
            </div>
            {version && !loaderAvailability.known && (
              <p className="text-xs text-slate-500 dark:text-neutral-400">该 Minecraft 版本尚未包含在构建时的能力快照中；可先选择加载器，再读取官方可用版本。</p>
            )}
            {version && MOD_LOADER_OPTIONS.some((option) => loaderAvailability.statuses[option.value].status === 'unsupported') && (
              <p className="text-xs text-slate-500 dark:text-neutral-400">仅显示该 Minecraft 版本有可用构建的加载器；未列出的加载器暂不支持 Minecraft {version}。</p>
            )}
            {loaderType !== 'vanilla' && (
              <div className="rounded-lg bg-slate-50 dark:bg-neutral-950 border border-slate-200 dark:border-neutral-700 p-3 space-y-2 text-xs">
                <div className="flex items-center justify-between gap-2">
                  <span className="font-semibold">{MOD_LOADER_OPTIONS.find((item) => item.value === loaderType)?.label} 版本</span>
                  {loaderCatalog.loading && <span className="text-slate-500 dark:text-neutral-400">正在读取官方版本…</span>}
                </div>
                {loaderCatalogError ? (
                  <div role="alert" className="flex items-start gap-2 text-rose-500">
                    <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                    <span>{loaderCatalogError}</span>
                    <button
                      type="button"
                      onClick={() => { void loaderCatalog.reload(); }}
                      className="ml-auto underline font-semibold shrink-0 cursor-pointer"
                    >重试</button>
                  </div>
                ) : (
                  <AppSelect
                    value={loaderVersion}
                    onChange={setLoaderVersion}
                    options={(loaderCatalog.data?.versions ?? []).map((item) => ({
                      value: item.version,
                      label: item.version,
                      hint: item.recommended ? '推荐' : item.stable ? '稳定' : '预览',
                    }))}
                    ariaLabel="加载器版本"
                    placeholder={loaderCatalog.loading ? '正在加载…' : '请选择加载器版本'}
                  />
                )}
                <p className="text-slate-500 dark:text-neutral-400">该版本将使用官方文件安装。</p>
                {loaderCatalog.data?.sourceProvider && (
                  <p className="text-slate-500 dark:text-neutral-400">加载器版本列表来源：{loaderCatalog.data.sourceProvider === 'bmclapi' ? 'BMCLAPI' : '官方源'}</p>
                )}
              </div>
            )}
          </div>

          <div className="space-y-1.5">
            <span className="text-xs">分组</span>
            <AppSelect
              value={partition}
              onChange={setPartition}
              options={groupOptions}
              ariaLabel="实例分组"
              placeholder={defaultGroup || '选择分组'}
            />
          </div>

          <div className="space-y-1.5">
            <span className="text-xs">图标</span>
            <div className="flex flex-wrap gap-1.5" role="group" aria-label="实例图标">
              {['🟩', '💎', '⚡', '⚙️', '🔮', '🌲', '🚀', '⭐'].map(value => (
                <button
                  key={value}
                  type="button"
                  disabled={saving}
                  aria-label={`选择图标 ${value}`}
                  aria-pressed={icon === value}
                  onClick={() => setIcon(value)}
                  className={`w-9 h-9 rounded-lg border text-lg flex items-center justify-center transition-colors cursor-pointer disabled:opacity-50 ${icon === value ? 'border-emerald-500 bg-emerald-500/15 ring-1 ring-emerald-500/40' : 'border-slate-300 dark:border-neutral-700 bg-slate-50 dark:bg-neutral-950 hover:border-emerald-500/50'}`}
                >
                  {value}
                </button>
              ))}
            </div>
          </div>
          <div className="space-y-2">
            <span className="text-xs">最大内存</span>
            <div className="flex gap-2">
              <button type="button" aria-pressed={memoryMode === 'global'} onClick={() => setMemoryMode('global')} className={`px-3 py-2 rounded-lg border text-xs ${memoryMode === 'global' ? 'border-emerald-500 text-emerald-700 dark:text-emerald-300' : 'border-slate-300 dark:border-neutral-700'}`}>跟随全局（{globalMemoryMb} MB）</button>
              <button type="button" aria-pressed={memoryMode === 'custom'} onClick={() => setMemoryMode('custom')} className={`px-3 py-2 rounded-lg border text-xs ${memoryMode === 'custom' ? 'border-emerald-500 text-emerald-700 dark:text-emerald-300' : 'border-slate-300 dark:border-neutral-700'}`}>自定义</button>
            </div>
            {memoryMode === 'custom' && <label className="block text-xs space-y-1.5"><span>最大内存（MB）</span><input type="number" required min={512} max={1048576} step={256} value={memoryMb} onChange={e => setMemoryMb(Number(e.target.value))} className={field} /></label>}
          </div>
          <p className="text-xs text-slate-500 dark:text-neutral-400">安装将下载客户端、当前平台依赖库和资源文件；下载线路遵循启动器设置。进度与失败信息会保存在实例列表中。</p>
        </fieldset>
        {error && <div role="alert" className="px-6 pb-4 flex gap-2 text-xs text-rose-500"><AlertCircle className="w-4 h-4 shrink-0" />{error}</div>}
        <div className="px-6 py-4 border-t border-slate-200 dark:border-neutral-700 flex justify-end gap-3">
          <button type="button" disabled={saving} onClick={onClose} className="text-xs px-3 py-2 cursor-pointer">取消</button>
          <button type="submit" disabled={saving || !canSubmit} className="px-4 py-2 rounded-lg bg-emerald-500 text-neutral-950 font-bold text-xs flex gap-2 items-center disabled:opacity-40 cursor-pointer"><Download className="w-4 h-4" />{saving ? '正在创建…' : '创建并安装'}</button>
        </div>
      </form>

      {selectorOpen && (
        <VersionSelectorModal
          selectedVersion={version}
          onSelect={(value) => { setVersion(value); setLoaderVersion(''); }}
          onClose={() => setSelectorOpen(false)}
          onOpenJavaManager={onOpenJavaManager}
        />
      )}
    </div>
  );
};
