export type LoaderType = 'fabric' | 'forge' | 'neoforge' | 'quilt' | 'optifine' | 'vanilla';

export interface InstalledLoader {
  type: LoaderType;
  version: string;
  isPrimary: boolean;
  updateAvailable?: string;
  installDate?: string;
}

export interface ResourcePackItem {
  id: string;
  name: string;
  fileName: string;
  description: string;
  resolution: '16x' | '32x' | '64x' | '128x';
  enabled: boolean;
  priority: number;
  icon: string;
  fileSizeBytes: number;
}

export interface ShaderPackItem {
  id: string;
  name: string;
  fileName: string;
  author: string;
  description: string;
  enabled: boolean;
  profile: 'Low' | 'Medium' | 'High' | 'Ultra';
  fileSizeBytes: number;
}

/** 实例分组及其数量（对应后端 InstanceGroup）。 */
export interface InstanceGroup {
  name: string;
  isDefault: boolean;
  instanceCount: number;
  createdAtMs: number;
}

/** 批量操作中单个实例的处理结果；failed 表示异常，skipped 表示运行中等受保护状态。 */
export interface BatchItemResult {
  instanceId: string;
  status: 'succeeded' | 'skipped' | 'failed';
  message?: string;
}

/** 批量操作结果及操作后的权威实例列表。 */
export interface BatchOperationResult {
  items: BatchItemResult[];
  list: {
    items: Instance[];
    selectedInstanceId: string;
  };
}

/** 实例分组列表与默认分组名。 */
export interface InstanceGroupList {
  items: InstanceGroup[];
  defaultGroup: string;
}

/** 批量新建实例的逐项结果（后端 BatchCreateItemResult）。 */
export interface BatchCreateItemResult {
  index: number
  name: string
  mcVersion: string
  loader: LoaderType
  loaderVersion: string
  status: 'created' | 'skipped' | 'failed'
  instanceId: string
  message?: string
}

/** 批量新建汇总；安装由后端以有界并发在后台继续，进度看实例列表。 */
export interface BatchCreateResult {
  items: BatchCreateItemResult[]
  created: number
  skipped: number
  failed: number
}

/** 实例回收站条目（对应后端 TrashItem）。 */
export interface InstanceTrashItem {
  trashId: string;
  instanceId: string;
  name: string;
  mcVersion: string;
  loader: string;
  icon: string;
  deletedAtMs: number;
  sizeBytes: number;
  restorable: boolean;
  errorMessage?: string;
}

export interface Instance {
  /** damaged/incomplete 是列表核验发现核心文件问题时的派生状态（不写回 instance.json）。 */
  installationState?: 'not_installed' | 'installing' | 'installed' | 'failed' | 'damaged' | 'incomplete';
  installationProgress?: number;
  installationError?: string;
  installationStage?: {
    phase: string;
    startedAtMs: number;
    current?: number;
    total?: number;
  };
  installTaskId?: string;
  /** 最近一次核心完整性核验结果：ok / damaged / incomplete / unknown。 */
  verificationStatus?: 'ok' | 'damaged' | 'incomplete' | 'unknown';
  /** 后台核验进行中：界面显示「正在校验核心」，不阻塞列表。 */
  verificationInProgress?: boolean;
  /** 最近一次核验完成时间（Unix 毫秒）。 */
  verificationCheckedAtMs?: number;
  /** 最近一次核验发现的问题文件数。 */
  verificationProblemCount?: number;
  /** 实际启动/安装的版本目录；加载器实例可能不同于 mcVersion。 */
  versionId?: string;
  id: string;
  name: string;
  mcVersion: string;
  loader: LoaderType;
  loaderVersion: string;
  installedLoaders?: InstalledLoader[];
  partition: string; // 实例分区 / 分组, 例如: "大型整合包", "纯净原版", "生电测试", "怀旧服"
  icon: string;
  bannerUrl?: string;
  playTimeMinutes: number;
  lastPlayed: string;
  /** 最近一次游戏结束的结局（exited_normally / stopped_by_user / stop_timeout_killed / force_killed / crashed）。 */
  lastOutcome?: string;
  javaVersion: string;
  customJavaPath?: string; // 允许实例独立指定使用的本地 javaruntime
  /** 实例专属 Java 运行时 id；空字符串表示跟随全局 Java 设置。 */
  customJavaRuntimeId?: string;
  /** 内存取值来源：`global` 跟随全局，`custom` 使用 memoryMb。 */
  memoryMode: 'global' | 'custom';
  memoryMb: number;
  /** JVM 参数来源：`global` 不使用实例参数，`custom` 使用 jvmArgs（可为空）。 */
  jvmMode: 'global' | 'custom';
  jvmArgs: string;
  /** Java 来源：`global` 跟随全局，`managed` 用运行时 id，`custom` 用路径。 */
  javaMode: 'global' | 'managed' | 'custom';
  /** 旧版 LWJGL2 ARM 原生适配：`global` 跟随全局，`on` 强制开启，`off` 关闭。 */
  lwjgl2Arm64Mode?: 'global' | 'on' | 'off';
  modsCount: number;
  /** 实例光影包数量（后端真实扫描，可能缺失于旧快照）。 */
  shaderCount?: number;
  /** 实例资源包数量（后端真实扫描，可能缺失于旧快照）。 */
  resourcePackCount?: number;
  description: string;
  isFavorite: boolean;
  status: 'ready' | 'launching' | 'running';
  folderPath: string; // 格式: instances/<instance_name>/.minecraft/
  isolatedDirectory: boolean; // 独立游戏核心目录，与其它实例互不影响
}

/**
 * 展示层使用的 Java 运行时信息。
 *
 * 字段来源有两个：设计稿的演示数据，以及后端 `RuntimeService` 的真实探测结果。
 * 真实结果不含绝对路径（后端有意不下发路径），也不含安装体积，因此路径与体积
 * 三项都是可选的——界面在缺失时显示「—」，不得用编造的路径或大小填充。
 */
export interface JavaRuntime {
  id: string;
  /** 主版本号。真实探测到的可能是 8、11、16 等任意值，不限于设计稿的四档。 */
  majorVersion: number;
  vendor: string; // e.g. Eclipse Temurin, GraalVM CE, Microsoft OpenJDK, Oracle
  versionString: string; // e.g. 21.0.3+9
  /** CPU 架构；后端可能给出 x86、aarch64 或未知。 */
  architecture: string;
  /** 安装目录（仅演示数据有；真实数据为空）。 */
  folderPath?: string;
  /** 可执行文件路径（仅演示数据有；后端不下发路径）。 */
  binaryPath?: string;
  isDownloadedByLauncher: boolean;
  /** 安装体积（MB）；后端不下发时为 undefined。 */
  sizeMb?: number;
  status: 'ready' | 'downloading' | 'error';
  downloadProgress?: number;
  /** 与本机架构不兼容的原因（兼容时为空）。 */
  incompatibleReason?: string;
}

export interface Account {
  id: string;
  username: string;
  uuid: string;
  type: 'microsoft' | 'offline' | 'third_party';
  authServerName?: string; // e.g. LittleSkin, 自建 Yggdrasil, Blessing Skin
  authServerUrl?: string; // e.g. https://littleskin.cn/api/yggdrasil
  email?: string;
  skinUrl: string;
  capeUrl?: string;
  capeName?: string;
  active: boolean;
  createdDate: string;
  tokenExpiry?: string;
}

export interface ModItem {
  id: string;
  name: string;
  fileName: string;
  slug: string;
  author: string;
  summary: string;
  downloads: string;
  follows: string;
  category: 'performance' | 'tech' | 'magic' | 'adventure' | 'shaders' | 'resourcepack' | 'modpack';
  loaders: LoaderType[];
  gameVersions: string[];
  iconUrl: string;
  installed: boolean;
  enabled: boolean;
  installedVersion?: string;
  latestVersion: string;
  fileSizeBytes: number;
  source: 'modrinth' | 'curseforge';
  updateAvailable?: boolean;
}

export interface DownloadTask {
  id: string;
  name: string;
  category: 'core' | 'mod' | 'assets' | 'java' | 'loader' | 'shader' | 'resourcepack';
  progress: number; // 0 - 100
  downloadedBytes: number;
  totalBytes: number;
  speed: string; // e.g. "8.4 MB/s"
  /** 瞬时速度的原始数值，用于底部总速率求和。 */
  speedBytesPerSecond?: number;
  /** 同一实例操作的分组标识；文件下载列表仍逐项显示各下载计划。 */
  operationId?: string;
  /** 旧版顶栏使用的粗粒度状态；任务中心直接使用 rawState。 */
  status: 'downloading' | 'completed' | 'paused' | 'failed';
  targetFolder?: string;
  /** 后端原始状态（九态之一），保留用于展示排队/校验/提交等细节。 */
  rawState?: string;
  /** 后端下载字节进度；总大小未知时为空，不能用文件数伪造百分比。 */
  downloadProgress?: number | null;
  /** 已完成制品数（父任务为已完成子任务数）。 */
  completedCount?: number;
  /** 制品总数。 */
  artifactCount?: number;
  /** 失败原因（仅失败时出现）。 */
  errorMessage?: string;
  /** 实际下载来源：official / bmclapi / mixed。 */
  sourceProvider?: string;
  /** 是否经历过候选回退。 */
  sourceFallback?: boolean;
}

export interface LogEntry {
  id: string;
  timestamp: string;
  level: 'INFO' | 'WARN' | 'ERROR' | 'FATAL' | 'DEBUG';
  source: string;
  message: string;
}

export interface CrashDiagnosis {
  title: string;
  cause: string;
  affectedComponents: string[];
  recommendation: string;
  oneClickActionLabel?: string;
  actionType?: 'increase_ram' | 'update_loader' | 'remove_mod' | 'switch_java';
}

/** 「全局设置」页内导航布局：tabs 顶部页签（默认）/ sidebar 左侧二级子菜单。 */
export type SettingsNavMode = 'tabs' | 'sidebar';

/** 启动页壁纸选择：跟随主题 / 固定暗色 / 固定亮色 / 用户自定义图片。 */
export type WallpaperMode = 'auto' | 'dark' | 'light' | 'custom';

/** 壁纸整体明暗倾向，用于决定主视觉上的遮罩与文字配色。 */
export type WallpaperTone = 'dark' | 'light';

export interface LauncherSettings {
  /** 全局设置页内导航布局（appearance.settingsNavMode）。 */
  settingsNavMode: SettingsNavMode;
  downloadSource: 'auto' | 'official' | 'bmclapi';
  javaPath: string;
  maxMemoryMb: number;
  minMemoryMb: number;
  autoDownloadJava: boolean;
  instancesDirectory: string; // 默认 instances/ 根目录
  javaRuntimeDirectory: string; // 默认 javaruntime/ 根目录
  /** 主题偏好：dark / light 固定主题，system 跟随操作系统。 */
  theme: 'dark' | 'light' | 'system';
  accentTheme: 'emerald' | 'cyan' | 'amethyst' | 'redstone' | 'amber';
  fullscreen: boolean;
  resolutionWidth: number;
  resolutionHeight: number;
  jvmPreset: 'standard' | 'aikar' | 'zgc' | 'shenandoah';
  lwjgl2Arm64Mode: 'auto' | 'on' | 'off';
  enableDiscordRPC: boolean;
  closeOnLaunch: boolean;
  /** 启动前跳过实例文件检查，直接尝试启动。 */
  skipFileCheck: boolean;
  /** 用户是否希望启用游戏内覆盖层（默认关闭，需与确认标记同时为真才注入）。 */
  inGameOverlay: boolean;
  /** 用户是否已确认覆盖层的进程内注入与风险提示。 */
  inGameOverlayAcknowledged: boolean;
  /** 打开 / 收起游戏内覆盖层的快捷键（至少一个修饰键 + 一个主键）。 */
  inGameOverlayHotkey: string;
  /** 启动页壁纸模式（appearance.wallpaperMode，本地持久化）。 */
  wallpaperMode: WallpaperMode;
  /** 用户自定义壁纸（压缩后的 data URL；空串表示未选择）。 */
  customWallpaper: string;
  /** 自定义壁纸的原文件名，仅用于界面展示。 */
  customWallpaperName: string;
  /** 自定义壁纸的明暗倾向，用于自动匹配主视觉遮罩与文字配色。 */
  customWallpaperTone: WallpaperTone;
}
