/**
 * 「关于与许可」服务封装层。
 *
 * 前端只有本文件可以直接 `import` 生成目录中的 `LegalService` 绑定；
 * 「关于与许可」页签与相关组件统一通过 `fetchLegalOverview` 取数，
 * 不直接触碰 bindings。
 *
 * 绑定返回的 `components`、`documents` 以及每个组件的 `licenseFiles`
 * 都可能为 null（Go 侧切片缺省序列化为 null），这里统一归一化为空数组，
 * 并保留后端给定的文档与组件顺序；绑定调用或归一化过程中的任何失败
 * 都经 `callBound` 转换为脱敏 `AppError`，不向界面泄露底层细节。
 */
import { LegalService } from '../../bindings/example.com/ninevoxel/launcher'
import { callBound } from './call'
import type { LegalComponent, LegalDocument, LegalOverview } from '../types/legal'

/**
 * 读取项目许可、第三方声明与组件清单的完整快照。
 *
 * @returns 已把可选数组归一化为空数组的许可视图模型
 * @throws AppError 绑定调用失败或返回结构异常时的归一化错误
 */
export function fetchLegalOverview(): Promise<LegalOverview> {
  return callBound(async () => {
    const raw = await LegalService.Snapshot()

    const components: LegalComponent[] = (raw.components ?? []).map((item) => ({
      id: item.id,
      group: item.group,
      name: item.name,
      version: item.version,
      license: item.license,
      note: item.note,
      licenseFiles: item.licenseFiles ?? [],
    }))

    const documents: LegalDocument[] = (raw.documents ?? []).map((item) => ({
      path: item.path,
      title: item.title,
      group: item.group,
      content: item.content,
    }))

    return { components, documents }
  })
}
