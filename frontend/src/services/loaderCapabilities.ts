/**
 * 构建期加载器能力快照的查询入口。
 *
 * 快照由 cmd/loader-capabilities 在构建前生成，只包含 Minecraft 版本到加载器
 * 类型的映射，不含加载器版本。已知版本据此立即决定按钮；快照中不存在的版本
 * 返回 known=false，调用方必须把它当作“未知”而不是“不支持”。
 */
import { GENERATED_LOADER_CAPABILITIES } from '../generated/loaderCapabilities'
import { MOD_LOADER_OPTIONS, type ModLoaderType } from '../types/loader'

/** 生成文件里的快照形状；使用窄类型避免把每个版本的字面量类型带入调用方。 */
type GeneratedVersionCapability = {
  loaders: readonly string[]
  blocked?: Readonly<Record<string, string>>
}

const generated = GENERATED_LOADER_CAPABILITIES as unknown as {
  schemaVersion: number
  versions: Record<string, GeneratedVersionCapability>
}

/** 单个 Minecraft 版本的加载器能力。 */
export interface LoaderCapability {
  /** 是否在本次构建固定下来的快照中。 */
  known: boolean
  /** 已知版本可安装的加载器类型；未知版本为空，调用方按“全部可试”处理。 */
  supported: ModLoaderType[]
  /** 已知版本的不可安装原因，例如 forge_legacy_unsupported。 */
  blocked: Partial<Record<ModLoaderType, string>>
}

const MOD_LOADER_VALUES = MOD_LOADER_OPTIONS.map((option) => option.value)

function isModLoader(value: string): value is ModLoaderType {
  return (MOD_LOADER_VALUES as string[]).includes(value)
}

/** 查询一个 Minecraft 版本在构建期快照中的加载器能力。 */
export function loaderCapabilityForVersion(minecraftVersion: string): LoaderCapability {
  const raw = generated.versions[minecraftVersion]
  if (!raw) {
    return { known: false, supported: [], blocked: {} }
  }
  const blocked: Partial<Record<ModLoaderType, string>> = {}
  for (const option of MOD_LOADER_OPTIONS) {
    const reason = raw.blocked?.[option.value]
    if (reason) blocked[option.value] = reason
  }
  return {
    known: true,
    supported: raw.loaders.filter(isModLoader),
    blocked,
  }
}
