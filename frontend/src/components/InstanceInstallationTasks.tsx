/** 实例安装阶段来自安装编排器，和下载队列的文件传输进度独立。 */
import type { Instance } from '../types/launcher';

const stageLabels: Readonly<Record<string, string>> = {
  queued: '等待安装',
  resolving: '解析 Minecraft 版本',
  resolving_loader: '读取加载器元数据',
  downloading_minecraft_libraries: '下载 Minecraft 与依赖库',
  checking_assets: '检查资源索引与缓存',
  downloading_assets: '下载游戏资源',
  preparing_natives: '校验并解包本地库',
  downloading_installer: '下载加载器安装器',
  parsing_installer: '解析加载器安装器',
  downloading_processor_dependencies: '下载处理器依赖',
  downloading_loader_dependencies: '下载加载器依赖库',
  downloading_legacy_fml_libraries: '下载旧版 FML 兼容库',
  preparing_processors: '准备加载器处理器',
  running_processors: '处理加载器产物',
  verifying: '校验安装产物',
  materializing_instance: '复制文件到实例核心',
  committing: '提交实例安装',
  cancelling: '正在取消安装',
};

/** 已完成、失败和取消仅来自实例安装终态，不受下载记录状态影响。 */
export function instanceInstallStatus(instance: Instance) {
  const stage = instance.installationStage;
  switch (instance.installationState) {
    case 'installing': {
      const label = stage && Object.hasOwn(stageLabels, stage.phase) ? stageLabels[stage.phase] : undefined;
      if (!label || !stage) return { label: '安装中', running: true, canCancel: true };
      const current = stage.current ?? 0;
      const total = stage.total ?? 0;
      const rawProgress = instance.installationProgress;
      const progress = typeof rawProgress === 'number' && Number.isFinite(rawProgress)
        ? Math.max(0, Math.min(99, Math.floor(rawProgress * 100)))
        : undefined;
      return {
        label: stage.phase === 'running_processors' && current > 0 && current <= total
          ? `${label} ${current}/${total}`
          : label,
        progress,
        running: true,
        canCancel: stage.phase !== 'cancelling',
      };
    }
    case 'installed':
      return stage?.phase === 'completed' ? { label: '安装完成', running: false, canCancel: false } : null;
    case 'failed':
      // 终态阶段是任务中心的历史记录；用户清理记录后为 nil，不再生成展示条目。
      // 实例自身的失败状态与错误文案仍保留，用于实例详情/启动页重试。
      if (!stage) return null;
      if (stage?.phase === 'cancelled') return { label: '安装已取消', running: false, canCancel: false };
      return { label: '安装失败', running: false, canCancel: false };
    default:
      return null;
  }
}

interface InstallationTasksProps {
  instances: readonly Instance[];
  onCancel: (instance: Instance) => void;
}

export function InstanceInstallationTasks({ instances, onCancel }: InstallationTasksProps) {
  const installations = instances.flatMap((instance) => {
    const status = instanceInstallStatus(instance);
    return status ? [{ instance, status }] : [];
  }).sort((a, b) => Number(b.status.running) - Number(a.status.running)
    || (b.instance.installationStage?.startedAtMs ?? 0) - (a.instance.installationStage?.startedAtMs ?? 0));

  if (installations.length === 0) return null;

  return (
    <section aria-label="实例安装" className="space-y-2">
      <h3 className="text-[11px] font-semibold text-slate-600 dark:text-neutral-400">实例安装</h3>
      {installations.map(({ instance, status }) => (
        <article key={instance.id} aria-label={`${instance.name} · 实例安装`} className="rounded-xl border border-slate-200 bg-slate-50 p-3.5 dark:border-neutral-800 dark:bg-neutral-950/60 space-y-2">
          <div className="flex items-start justify-between gap-2">
            <div className="min-w-0">
              <h4 className="truncate text-xs font-semibold text-slate-900 dark:text-neutral-100">{instance.name}</h4>
              <p className="text-[11px] text-slate-600 dark:text-neutral-400">
                Minecraft {instance.mcVersion}{instance.loader !== 'vanilla' ? ` · ${[instance.loader, instance.loaderVersion].filter(Boolean).join(' ')}` : ''}
              </p>
            </div>
            {status.canCancel && (
              <button type="button" aria-label={`取消安装 ${instance.name}`} onClick={() => onCancel(instance)} className="rounded px-2 py-1 text-[11px] text-rose-700 hover:bg-rose-100 dark:text-rose-300 dark:hover:bg-rose-950 cursor-pointer">
                取消安装
              </button>
            )}
          </div>
          <p className="text-xs font-medium text-slate-800 dark:text-neutral-200">{status.label}</p>
          {status.progress !== undefined && (
            <div className="space-y-1">
              <div className="text-[11px] text-slate-600 dark:text-neutral-400">整体安装进度（估算） {status.progress}%</div>
              <progress aria-label="整体安装进度（估算）" className="block w-full h-1.5 accent-emerald-500" max={100} value={status.progress} />
            </div>
          )}
          {!status.running && instance.installationError && (
            <p className="text-[11px] break-words text-slate-600 dark:text-neutral-400">{instance.installationError}</p>
          )}
        </article>
      ))}
    </section>
  );
}
