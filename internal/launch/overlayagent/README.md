# 游戏内覆盖层（overlayagent）

类似 Steam 游戏内覆盖层的进程注入式实现：启动器在启动游戏时追加 `-javaagent`，Agent 在 JVM 里改写 LWJGL 的呈现方法入口，在游戏自己的 OpenGL 帧末绘制覆盖层。**不依赖任何模组加载器**，原版实例同样生效。

## 结构

| 路径 | 作用 |
| --- | --- |
| `src/com/ninezhou/ninevoxel/overlay/OverlayAgent.java` | Agent 入口（`premain`），注册类转换器 |
| `OverlayTransformer.java` | ASM 改写：在 `glfwSwapBuffers(J)V` / `Display.swapBuffers()V` 入口插入 `AgentHooks` 调用；包装 LWJGL2 `Mouse.next/getDX/getDY` 与 `Keyboard.next` 做输入过滤 |
| `AgentHooks.java` | 静态钩子，异常全部吞掉，转入 `OverlayRuntime.onFrame` |
| `OverlayRuntime.java` | 每帧驱动：Shift+Tab 开关、FPS/运行时长统计、失败自禁用 |
| `OverlayUi.java` | 面板与就绪提示条的布局和文案 |
| `ModernGlBackend.java` | LWJGL3（Minecraft 1.13–26.3）后端：GLSL `#version 150 core` + VAO/VBO |
| `LegacyGlBackend.java` | LWJGL2（≤1.12.2）后端：固定管线 `glOrtho` + 客户端顶点数组 |
| `FontAtlas.java` | 运行时从 Jar 内资源加载字体图集（不在游戏进程里创建 AWT 字体） |
| `VertexBatch.java` / `OverlayBackend.java` | 顶点批次与后端接口 |
| `tools/FontAtlasGen.java` | 构建期字体图集生成器（AWT 只在这里用），输出 `font.png` + `font.txt` |
| `resources/com/ninezhou/ninevoxel/overlay/` | 生成好的字体图集（已提交） |
| `ninevoxel-overlay-agent.jar` | 编译产物（已提交，被 Go 侧 `go:embed` 嵌入） |

## 重新编译

只改 `overlayagent/` 下的源码或字体工具时需要重新生成 Jar：

```bash
bash scripts/build-overlay-agent.sh
```

脚本需要本机有 JDK（`javac`/`java`/`jar`，支持 `--release 8`）和 `curl`。依赖的 ASM 与 LWJGL 编译期 Jar 会自动从 Maven Central 下载到临时目录，不进入仓库。

注意：LWJGL2 与 LWJGL3 共用 `org.lwjgl.opengl.GL11` 等类名但方法签名不同，脚本按两轮 `javac` 分别编译现代后端与传统后端，不能合并成一个 classpath。

脚本还会用 `tools/RelocateAsm.java` 把内嵌 ASM 从 `org.objectweb.asm` 重定位到 `com.ninezhou.ninevoxel.overlay.asm`：游戏 classpath 上常带旧版 ASM（如 Forge 1.7.10 的 `asm-all-5.0.3`），且系统类加载器先搜游戏 classpath、再搜 Agent Jar，不重定位时 Agent 会链接到旧版 ASM，表现为 `transform failed ... IllegalArgumentException`。

## Go 侧接入

- `internal/launch/overlayagent.go`：`go:embed` 内嵌 Jar；`prepareOverlayAgent` 每次启动落一份到临时目录；`injectOverlayAgentArguments` 在入口类之前插入 `-javaagent:<jar>` 与 `-Dninevoxel.overlay.version=<launcherVersion>`。
- `internal/launch/process.go` 的 `StartGameProcess`：与引导器一起落地、一起清理，是唯一注入点。

## 操作方式

- 进入游戏后顶部出现 6 秒就绪提示；
- `Shift+Tab` 打开/关闭覆盖层面板，打开时按 `Esc` 或点击右上角「关闭覆盖层」也可关闭；
- 打开覆盖层时释放鼠标抓取并显示系统光标，左侧「游戏会话 / 状态 / 关于」可点击切换，点击不会穿透到游戏；
- LWJGL2 路径通过包装 `Mouse.next()/getDX()/getDY()` 与 `Keyboard.next()` 吞掉游戏输入事件；鼠标增量归零，避免视角跟动。

## 已知边界

- 暂不适配 Minecraft 26.4+：这些版本默认走 Vulkan 呈现，不调用 `glfwSwapBuffers`，钩子不触发时覆盖层静默不显示，不影响游戏启动。
- 仅支持 OpenGL 呈现路径；若某个版本/加载器把呈现点绕开了上述方法，覆盖层不会显示。
- 字体图集依赖 `java.desktop`（`javax.imageio`）。若精简 JRE 缺少该模块，覆盖层会打印 `font atlas unavailable` 并自禁用，不影响游戏。
- 当前为实验分支：所有启动都会注入，尚未提供设置开关。
- 输入屏蔽目前只完整覆盖 LWJGL2 路径（≤1.12.2）；LWJGL3（1.13+）路径目前只切换光标可见并支持面板点击，尚未拦截 GLFW 回调，点击仍可能同时传到游戏。
- 改写仅发生在内存中的类字节码上，不改动磁盘上的游戏 Jar。