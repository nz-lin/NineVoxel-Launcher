import React from 'react';
import { BatchCreateInstancesModal } from './BatchCreateInstancesModal';
import { CreateInstanceModal } from './CreateInstanceModal';
import { InstanceDetailModal } from './InstanceDetailModal';
import { ConfirmDialog } from './ConfirmDialog';
import { JavaRuntimeManagerModal } from './JavaRuntimeManagerModal';
import { JavaRequiredDialog } from './JavaRequiredDialog';
import { InstanceTrashModal } from './InstanceTrashModal';
import { DownloadsDrawer } from './DownloadsDrawer';

/** 从既有弹窗组件推导 props，避免在 App 与弹窗之间重复维护字段清单。 */
type ComponentPropsOf<T extends React.ComponentType<any>> = React.ComponentProps<T>;

/**
 * AppOverlays 接收的弹窗编排状态：每一项要么为 null（未打开），要么是可直接展开给对应弹窗的完整 props。
 * 弹窗的挂载顺序与历史行为一致，按需挂载：关闭即卸载，保证每次打开都以最新状态初始化。
 */
export interface AppOverlaysProps {
  batchCreate: ComponentPropsOf<typeof BatchCreateInstancesModal> | null;
  createInstance: ComponentPropsOf<typeof CreateInstanceModal> | null;
  /** 详情弹窗额外携带 React key，切换到另一实例或页签时强制重挂。 */
  detail: (ComponentPropsOf<typeof InstanceDetailModal> & { key?: string }) | null;
  duplicateConfirm: ComponentPropsOf<typeof ConfirmDialog> | null;
  javaManager: ComponentPropsOf<typeof JavaRuntimeManagerModal>;
  javaRequired: ComponentPropsOf<typeof JavaRequiredDialog> | null;
  trash: ComponentPropsOf<typeof InstanceTrashModal> | null;
  deleteConfirm: ComponentPropsOf<typeof ConfirmDialog> | null;
  batchDeleteConfirm: ComponentPropsOf<typeof ConfirmDialog> | null;
  forceStopConfirm: ComponentPropsOf<typeof ConfirmDialog> | null;
  gracefulStopConfirm: ComponentPropsOf<typeof ConfirmDialog> | null;
  downloads: ComponentPropsOf<typeof DownloadsDrawer>;
}

/** 工作台全部弹窗与抽屉的挂载点：把弹窗编排从 App 主渲染中下沉到独立组件。 */
export const AppOverlays: React.FC<AppOverlaysProps> = ({
  batchCreate,
  createInstance,
  detail,
  duplicateConfirm,
  javaManager,
  javaRequired,
  trash,
  deleteConfirm,
  batchDeleteConfirm,
  forceStopConfirm,
  gracefulStopConfirm,
  downloads,
}) => (
  <>
    {/* 弹窗按需挂载：关闭即卸载，避免 hooks 调用数量变化导致白屏，
        同时保证每次打开都用当前实例重新初始化状态（不串数据）。 */}
    {batchCreate && <BatchCreateInstancesModal {...batchCreate} />}
    {createInstance && <CreateInstanceModal {...createInstance} />}
    {detail && <InstanceDetailModal {...detail} />}
    {duplicateConfirm && <ConfirmDialog {...duplicateConfirm} />}
    <JavaRuntimeManagerModal {...javaManager} />
    {javaRequired && <JavaRequiredDialog {...javaRequired} />}
    {trash && <InstanceTrashModal {...trash} />}
    {deleteConfirm && <ConfirmDialog {...deleteConfirm} />}
    {batchDeleteConfirm && <ConfirmDialog {...batchDeleteConfirm} />}
    {forceStopConfirm && <ConfirmDialog {...forceStopConfirm} />}
    {gracefulStopConfirm && <ConfirmDialog {...gracefulStopConfirm} />}
    <DownloadsDrawer {...downloads} />
  </>
);
