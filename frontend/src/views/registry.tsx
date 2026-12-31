import React from 'react';
import type { LucideIcon } from 'lucide-react';
import { PlayCircle, Layers, Package, Terminal, User, Settings } from 'lucide-react';
import { LaunchView, type LaunchViewProps } from '../components/LaunchView';
import { InstancesView, type InstancesViewProps } from '../components/InstancesView';
import { ModsHubView, type ModsHubViewProps } from '../components/ModsHubView';
import { ConsoleView, type ConsoleViewProps } from '../components/ConsoleView';
import { AccountsView, type AccountsViewProps } from '../components/AccountsView';
import { SettingsView, type SettingsViewProps } from '../components/SettingsView';

/**
 * 视图渲染上下文：把 App 持有的状态与回调按视图需要的 props 分组传入。
 * 新增页签只需在下方 VIEW_REGISTRY 登记配置与组件，不需要修改 App 的渲染分支。
 */
export interface ViewRenderProps {
  hasCurrentInstance: boolean;
  launch?: LaunchViewProps;
  instances: InstancesViewProps;
  mods?: ModsHubViewProps;
  console?: ConsoleViewProps;
  accounts: AccountsViewProps;
  settings: SettingsViewProps;
}

/** 视图注册表条目：侧栏文案/图标、实例前置条件与视图组件。 */
export interface ViewDefinition {
  id: string;
  label: string;
  icon: LucideIcon;
  component: React.ComponentType<ViewRenderProps>;
  /** 未选择任何实例时是否由 App 显示「创建第一个实例」占位页。 */
  requiresInstance?: boolean;
}

const LaunchTab: React.FC<ViewRenderProps> = ({ launch }) => (launch ? <LaunchView {...launch} /> : null);
const ModsTab: React.FC<ViewRenderProps> = ({ mods }) =>
  mods ? <ModsHubView key={mods.currentInstance.id} {...mods} /> : null;
const ConsoleTab: React.FC<ViewRenderProps> = ({ console: consoleProps }) =>
  consoleProps ? <ConsoleView {...consoleProps} /> : null;

/** 全部内置视图的注册表；新增页签只改这里。 */
export const VIEW_REGISTRY: readonly ViewDefinition[] = [
  { id: 'launch', label: '主页', icon: PlayCircle, component: LaunchTab, requiresInstance: true },
  { id: 'instances', label: '版本实例', icon: Layers, component: ({ instances }) => <InstancesView {...instances} /> },
  { id: 'mods', label: '模组工坊', icon: Package, component: ModsTab, requiresInstance: true },
  { id: 'console', label: '游戏日志', icon: Terminal, component: ConsoleTab, requiresInstance: true },
  { id: 'accounts', label: '账号管理', icon: User, component: ({ accounts }) => <AccountsView {...accounts} /> },
  { id: 'settings', label: '全局设置', icon: Settings, component: ({ settings }) => <SettingsView {...settings} /> },
];

/** 导航页签标识由注册表派生，不再维护手写的字面量联合类型。 */
export type NavTab = (typeof VIEW_REGISTRY)[number]['id'];

/** 读取指定页签的注册信息。 */
export function findView(tab: string): ViewDefinition | undefined {
  return VIEW_REGISTRY.find((view) => view.id === tab);
}
