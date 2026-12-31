/**
 * 前端服务层统一调用包装。
 *
 * 绑定调用或结果归一化抛出的异常统一归一为 `AppError`，
 * 不把后端原始错误直接透传给界面。
 */
import { toAppError } from './errors'

/** 执行一次绑定调用；失败时抛出归一化后的 `AppError`。 */
export async function callBound<T>(operation: () => Promise<T>): Promise<T> {
  try {
    return await operation()
  } catch (cause) {
    throw toAppError(cause)
  }
}

/** 执行一次绑定调用并把原始结果归一化为视图模型；任一步失败都转为 `AppError`。 */
export async function callBoundNormalize<T>(
  operation: () => Promise<unknown>,
  normalize: (raw: unknown) => T,
): Promise<T> {
  return callBound(async () => normalize(await operation()))
}
