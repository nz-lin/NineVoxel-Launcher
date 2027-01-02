import type { LauncherSettings } from '../../types/launcher';

/** 全局设置内部 6 个子菜单的标识与顺序。 */
export type SettingsSectionId =
  | 'launch'
  | 'java'
  | 'download'
  | 'appearance'
  | 'storage'
  | 'about';

export interface SettingsSectionItem {
  id: SettingsSectionId;
  label: string;
  desc: string;
}

export const SETTINGS_SECTIONS: readonly SettingsSectionItem[] = [
  { id: 'launch', label: '运行与启动', desc: '内存与 JVM、窗口与启动选项' },
  { id: 'java', label: 'Java 环境', desc: 'Java 运行时管理与自动下载' },
  { id: 'download', label: '下载源', desc: 'Minecraft 文件与版本信息来源' },
  { id: 'appearance', label: '界面外观', desc: '主题、启动页壁纸与设置导航布局' },
  { id: 'storage', label: '存储与维护', desc: '游戏数据目录与文件维护' },
  { id: 'about', label: '关于与许可', desc: '版本信息、项目许可与第三方声明' },
];

export interface SettingsSectionBaseProps {
  settings: LauncherSettings;
  onSave: (next: LauncherSettings) => void;
  saving: boolean;
  unsupported: Set<string>;
}
