/**
 * 「关于与许可」页签的前端视图模型。
 *
 * 字段与生成绑定 `bindings/example.com/ninevoxel/launcher/models.ts` 中的
 * LegalOverview / LegalComponent / LegalDocument 对齐，统一使用 lowerCamelCase。
 * 绑定里可能为 null 的数组（顶层 components / documents 以及组件 licenseFiles）
 * 由 `services/legal.ts` 归一化为空数组，组件与弹窗只消费非空数组，不再处理 null。
 *
 * 本文件只定义类型，不含任何运行时代码。
 */

/** 随发行物分发的一个第三方组件及其许可文件。 */
export interface LegalComponent {
  /** 组件稳定标识，形如 go/<module path>、frontend/<包名> 或 java/asm。 */
  id: string

  /** 组件分组：go / frontend / java。 */
  group: string

  /** 组件名称（Go 模块路径、npm 包名或 Java 组件名）。 */
  name: string

  /** 组件版本号；无版本号时为空字符串。 */
  version: string

  /** 许可标识（SPDX 标识或说明性文本，如 MIT、BSD-3-Clause、ISC AND MIT、OFL-1.1）。 */
  license: string

  /** 补充说明（例如许可文本取自同源仓库）；没有时缺省。 */
  note?: string

  /** 该组件随附的许可文件相对路径（相对发行物根目录），已归一化为非空数组。 */
  licenseFiles: string[]
}

/** 一份可在应用内弹窗查看的许可文本。 */
export interface LegalDocument {
  /** 相对发行物根目录的路径，例如 LICENSE 或 licenses/go/.../LICENSE。 */
  path: string

  /** 界面展示标题，同时用作许可弹窗的 aria-label。 */
  title: string

  /** 文档分组：project / notice / go / frontend / java。 */
  group: string

  /** 许可文本全文，按纯文本原文展示，不做 Markdown 渲染。 */
  content: string
}

/** 「关于与许可」页签所需的完整快照。 */
export interface LegalOverview {
  /** 第三方组件清单，顺序与后端 licenses/manifest.json 一致。 */
  components: LegalComponent[]

  /** 可查看的许可文档，顺序固定：项目 LICENSE、第三方声明，随后各组件许可文件。 */
  documents: LegalDocument[]
}
