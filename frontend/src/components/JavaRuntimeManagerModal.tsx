import React from 'react';
import { ESCAPE_LAYER_PRIORITY, useModalEscape } from '../hooks/useModalEscape';
import { JavaRuntimePanel, type JavaRuntimePanelProps } from './JavaRuntimePanel';

/**
 * Java 管理弹窗：与「全局设置 → Java 环境」共用 JavaRuntimePanel。
 *
 * 弹窗只承担遮罩、容器与外层 Esc（modal=50）；下载/绑定子弹窗（subModal=60）
 * 和卸载确认框（confirm=100）的 Esc 由各自组件注册，天然按栈逐层关闭。
 */
export interface JavaRuntimeManagerModalProps extends JavaRuntimePanelProps {
  isOpen: boolean;
  onClose: () => void;
  /** 打开弹窗时要直接下载的 Java 大版本（正数自动展开下载子面板并预选）。 */
  initialDownloadMajor?: number | null;
}

export const JavaRuntimeManagerModal: React.FC<JavaRuntimeManagerModalProps> = ({
  isOpen,
  onClose,
  initialDownloadMajor = null,
  ...panelProps
}) => {
  useModalEscape(isOpen, onClose, ESCAPE_LAYER_PRIORITY.modal);
  if (!isOpen) return null;

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center p-4 bg-black/60 dark:bg-black/75 backdrop-blur-sm animate-in fade-in duration-200">
      <div
        role="dialog"
        aria-modal="true"
        aria-label="Java 管理"
        className="w-full max-w-3xl bg-white dark:bg-neutral-900 border border-slate-200 dark:border-neutral-700/80 rounded-2xl shadow-2xl flex flex-col max-h-[85vh] overflow-hidden"
      >
        <JavaRuntimePanel
          variant="modal"
          active={isOpen}
          onClose={onClose}
          initialDownloadMajor={initialDownloadMajor}
          {...panelProps}
        />
      </div>
    </div>
  );
};
