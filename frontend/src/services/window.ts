/**
 * 启动器主窗口与系统外部浏览器行为封装。
 *
 * `launch.closeOnLaunch` 的语义是「游戏成功启动后最小化启动器主窗口」，
 * 这里只负责调用 Wails 的窗口 API，方便在单元测试中验证该设置是否被消费。
 */
import { Browser, Window } from '@wailsio/runtime'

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

/**
 * 在系统默认浏览器中打开 http/https 外部链接。
 *
 * 不能依赖 `<a target="_blank">`：Windows WebView2 会自动交给系统浏览器，
 * 而 macOS WKWebView（Wails v3）默认拦截新窗口导航，点击后无反应。
 * 统一走 Wails `Browser.OpenURL`（macOS 底层执行系统 `open` 命令）；
 * 纯浏览器 dev 预览没有原生进程导致调用失败时，回退 `window.open`。
 */
export async function openExternalUrl(url: string): Promise<boolean> {
  const target = url.trim()
  if (!/^https?:\/\//i.test(target)) return false
  try {
    await Browser.OpenURL(target)
    return true
  } catch {
    const opened = window.open(target, '_blank', 'noopener,noreferrer')
    return opened !== null
  }
}
