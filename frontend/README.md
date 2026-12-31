# NineVoxel Launcher 前端

React 19 + TypeScript + Tailwind CSS 4 + Vite 的桌面端界面，由 Wails v3 内置资源服务器加载 `dist/` 产物。

## 开发命令

```bash
pnpm install --frozen-lockfile
pnpm run lint   # tsc --noEmit
pnpm test       # vitest run
pnpm run build  # vite build
```

TypeScript 绑定由 `wails3 generate bindings -clean=true -ts -i` 生成到 `frontend/bindings/`，属于忽略目录，不提交到仓库。完整开发说明见仓库根目录 `README.md`。
