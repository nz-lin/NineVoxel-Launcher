import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import path from 'node:path'
import { defineConfig } from 'vite'

/**
 * NineVoxel Launcher 前端构建配置。
 *
 * 说明：前端界面由设计稿迁移而来，技术栈为 React 19 + Tailwind 4。
 * 与 Wails v3 的集成点是 `base: './'`——桌面端由 Wails 内置资源服务器加载 index.html，
 * 资源必须使用相对路径，否则会指向 `wails://` 的根而不是 dist 目录。
 *
 * `server` 段是 Wails v3 开发模式的硬要求（与官方 React 模板一致）：
 * - `host: '127.0.0.1'`：Node 17+ 会把 `localhost` 优先解析为 IPv6 `::1`，
 *   Vite 默认只监听 `::1`，而 Wails 应用代理请求走 `127.0.0.1`，
 *   结果就是 `wails3 dev` 报 "Proxy error: connection refused"、窗口空白；
 * - `port` 与 `strictPort`：端口固定，避免 Vite 自动换端口后 Wails 找不到前端。
 */
export default defineConfig({
  server: {
    host: '127.0.0.1',
    port: Number(process.env.WAILS_VITE_PORT) || 9245,
    strictPort: true,
  },
  plugins: [react(), tailwindcss()],
  base: './',
  resolve: {
    alias: {
      '@': path.resolve(__dirname, '.'),
    },
  },
})
