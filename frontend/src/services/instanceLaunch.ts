import type { Instance } from '../types/launcher'

/**
 * 版本实例菜单的统一启动顺序：先切换到被点击的实例，再启动同一个实例。
 *
 * 选择失败会直接抛出，调用方不得继续启动。启动回调自己负责展示启动错误，
 * 本函数不吞掉选择错误，便于上层统一提示并保持当前选中不变。
 */
export async function launchInstanceFromMenu(
  instance: Instance,
  selectedInstanceId: string,
  selectInstance: (id: string) => Promise<unknown>,
  startSelected: (instance: Instance) => Promise<void>,
): Promise<void> {
  if (instance.id !== selectedInstanceId) {
    await selectInstance(instance.id)
  }
  await startSelected(instance)
}
