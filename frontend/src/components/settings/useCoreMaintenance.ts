import { useEffect, useState } from 'react';
import { errorMessage } from '../../services/errors';
import { instanceService, subscribeCoreRebuildProgress } from '../../services/instance';

interface CoreSpacePreview {
  needBytes: number;
  availableBytes: number;
  shortfallBytes: number;
  extraCacheBytes: number;
  sufficient: boolean;
  unknown?: boolean;
}

export interface CoreMaintenanceState {
  selectedInstanceName?: string;
  confirmRebuildOpen: boolean;
  previewingRebuild: boolean;
  rebuildBusy: boolean;
  rebuildMessage: string | null;
  rebuildProgress: { phase: string; ratio: number } | null;
  rebuildSpace: CoreSpacePreview | null;
  confirmCleanupOpen: boolean;
  cleanupBusy: boolean;
  cleanupMessage: string | null;
  requestRebuildCore: () => Promise<void>;
  confirmRebuildCore: () => void;
  cancelRebuild: () => void;
  openCleanupConfirm: () => void;
  confirmCleanupUnusedCore: () => void;
  cancelCleanup: () => void;
}

/**
 * 核心重建/清理的状态常驻在 SettingsView 壳层：用户在维护进行中切到其他子菜单再切回，
 * busy、进度与结果提示都不会丢失，也不会绕过正在进行的操作重复点击。
 */
export function useCoreMaintenance(
  selectedInstanceId?: string,
  selectedInstanceName?: string,
): CoreMaintenanceState {
  const [confirmRebuildOpen, setConfirmRebuildOpen] = useState(false);
  const [previewingRebuild, setPreviewingRebuild] = useState(false);
  const [rebuildBusy, setRebuildBusy] = useState(false);
  const [rebuildMessage, setRebuildMessage] = useState<string | null>(null);
  const [rebuildProgress, setRebuildProgress] = useState<{ phase: string; ratio: number } | null>(null);
  const [rebuildSpace, setRebuildSpace] = useState<CoreSpacePreview | null>(null);
  const [confirmCleanupOpen, setConfirmCleanupOpen] = useState(false);
  const [cleanupBusy, setCleanupBusy] = useState(false);
  const [cleanupMessage, setCleanupMessage] = useState<string | null>(null);

  useEffect(() => {
    if (!rebuildBusy) return undefined;
    return subscribeCoreRebuildProgress((progress) => {
      setRebuildProgress({ phase: progress.phase, ratio: progress.progress });
    });
  }, [rebuildBusy]);

  const requestRebuildCore = async () => {
    if (rebuildBusy || previewingRebuild) return;
    setRebuildSpace(null);
    setPreviewingRebuild(true);
    try {
      if (selectedInstanceId) {
        try {
          setRebuildSpace(await instanceService.previewCoreSpace(selectedInstanceId));
        } catch {
          setRebuildSpace(null);
        }
      }
    } finally {
      setPreviewingRebuild(false);
    }
    setConfirmRebuildOpen(true);
  };

  const confirmRebuildCore = () => {
    setConfirmRebuildOpen(false);
    void (async () => {
      setRebuildBusy(true);
      setRebuildMessage(null);
      setRebuildProgress({ phase: '正在准备重建', ratio: 0.01 });
      try {
        const result = await instanceService.rebuildCore();
        const megabytes = (result.bytes / (1024 * 1024)).toFixed(1);
        setRebuildMessage(
          `已重建 ${result.versions} 个版本、${result.files} 个文件（${megabytes} MB）。`,
        );
      } catch (cause) {
        setRebuildMessage(errorMessage(cause));
      } finally {
        setRebuildBusy(false);
        setRebuildProgress(null);
      }
    })();
  };

  const openCleanupConfirm = () => {
    if (cleanupBusy) return;
    setConfirmCleanupOpen(true);
  };

  const confirmCleanupUnusedCore = () => {
    setConfirmCleanupOpen(false);
    void (async () => {
      setCleanupBusy(true);
      setCleanupMessage(null);
      try {
        const report = await instanceService.cleanupUnusedCore();
        const megabytes = (report.freedBytes / (1024 * 1024)).toFixed(1);
        const removed = report.removed ?? [];
        const skipped = report.skipped ?? [];
        if (removed.length === 0) {
          setCleanupMessage(
            skipped.length > 0
              ? `没有可清理的版本（${skipped.length} 个被跳过：仍在使用、正在运行或不是启动器安装的）。`
              : '没有可清理的版本。',
          );
        } else {
          setCleanupMessage(`已清理 ${removed.length} 个版本，释放 ${megabytes} MB。`);
        }
      } catch (cause) {
        setCleanupMessage(errorMessage(cause));
      } finally {
        setCleanupBusy(false);
      }
    })();
  };

  return {
    selectedInstanceName,
    confirmRebuildOpen,
    previewingRebuild,
    rebuildBusy,
    rebuildMessage,
    rebuildProgress,
    rebuildSpace,
    confirmCleanupOpen,
    cleanupBusy,
    cleanupMessage,
    requestRebuildCore,
    confirmRebuildCore,
    cancelRebuild: () => setConfirmRebuildOpen(false),
    openCleanupConfirm,
    confirmCleanupUnusedCore,
    cancelCleanup: () => setConfirmCleanupOpen(false),
  };
}
