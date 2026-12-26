/**
 * 启动器主窗口行为封装。
 *
 * `launch.closeOnLaunch` 的语义是「游戏成功启动后最小化启动器主窗口」，
 * 这里只负责调用 Wails 的窗口 API，方便在单元测试中验证该设置是否被消费。
 */
import { Window } from '@wailsio/runtime'

/** 最小化主窗口；失败不向调用方抛出（最小化失败不应影响游戏已启动的事实）。 */
export async function minimizeLauncherWindow(): Promise<boolean> {
  try {
    await Window.Minimise()
    return true
  } catch {
    return false
  }
}

/**
 * 按设置决定是否在游戏启动成功后最小化主窗口。
 *
 * @param closeOnLaunch 来自设置快照的 `launch.closeOnLaunch`
 * @returns 是否实际调用了最小化
 */
export async function minimizeLauncherWindowIfRequested(closeOnLaunch: boolean): Promise<boolean> {
  if (!closeOnLaunch) return false
  return minimizeLauncherWindow()
}
