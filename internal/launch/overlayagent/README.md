# 游戏内覆盖层（overlayagent）

类似 Steam 游戏内覆盖层的进程注入式实现：启动器在启动游戏时追加 `-javaagent`，Agent 在 JVM 里改写 LWJGL 的呈现方法入口，在游戏自己的 OpenGL 帧末绘制覆盖层。**不依赖任何模组加载器**，原版实例同样生效。

## 结构

| 路径 | 作用 |
| --- | --- |
| `src/com/ninezhou/ninevoxel/overlay/OverlayAgent.java` | Agent 入口（`premain`），注册类转换器 |
| `OverlayTransformer.java` | ASM 改写：在 `GLFW.glfwSwapBuffers(J)V`（GLFW）、`SDLVideo.SDL_GL_SwapWindow(J)Z`（SDL3）、`Display.swapBuffers()V`（LWJGL2）入口插入 `AgentHooks` 调用；检测到 RenderPearl（26.4+）时改为在 `GameRenderer.render()V` 返回前插入帧末钩子；在 `SDLEventHandler` 类内注入私有静态事件过滤方法并重定向 `SDL_PollEvent` 调用；转换 `SDLVideo` 时登记游戏真实 SDL 模块的类加载器；包装 LWJGL2 `Mouse.next/getDX/getDY` 与 `Keyboard.next` 做输入过滤 |
| `RenderPearlBackend.java` | RenderPearl（Vulkan）后端：反射调用 RenderPearl 设备 API，在 `mainRenderTarget` 的颜色附件上打开 RenderPass 绘制覆盖层，复用字体图集；键盘、鼠标、窗口与相对鼠标模式全部经 `AgentHooks` 的 SDL 反射桥接访问，不直接链接 `org.lwjgl.sdl.*` |
| `AgentHooks.java` | 引导桥接静态钩子（`onGlfwSwapBuffers` / `onSdlSwapWindow` / `onLegacySwapBuffers` / `onRenderPearlFrame`）、SDL 输入过滤状态查询（`isSdlInputCaptured` / `isBlockedSdlInputType`）与 SDL3 反射输入桥接（键盘状态、鼠标状态、窗口尺寸、光标与相对鼠标模式）；异常全部吞掉 |
| `OverlayRuntime.java` | 每帧驱动：热键开关、帧时间/FPS/1% Low 采样、堆内存与 GC 统计、实例信息与日志/截图/崩溃报告读取、快捷操作 |
| `OverlayHotkey.java` | 快捷键解析与校验（`Shift+Tab`、`Ctrl+Alt+O` 等），由启动器设置传入 |
| `OverlayUi.java` | 四页签面板（会话概览 / 性能状态 / 覆盖设置 / 关于与诊断）、性能 HUD 与游戏信息 HUD、收起提示、日志/崩溃报告弹窗 |
| `MinecraftAccess.java` | 纯反射读取当前玩家/世界状态（游戏模式、坐标、维度、朝向、生命/饥饿/经验），解析失败每 3 秒重试，异常全部吞掉 |
| `OverlayConfig.java` | 覆盖层界面设置持久化：读写数据根下的 `overlay-settings.properties`，原子替换，损坏字段回退默认值 |
| `AbstractModernGlBackend.java` | LWJGL3 公共绘制：GLSL `#version 150 core` + VAO/VBO |
| `ModernGlBackend.java` | LWJGL3/GLFW 窗口后端（Minecraft 1.13–26.2）：窗口尺寸、按键/鼠标轮询、光标模式走 GLFW |
| `SdlGlBackend.java` | LWJGL3/SDL3 窗口后端（Minecraft 26.3+ 的 OpenGL 路径）：同上的输入/窗口操作走 `org.lwjgl.sdl.*` |
| `LegacyGlBackend.java` | LWJGL2（≤1.12.2）后端：固定管线 `glOrtho` + 客户端顶点数组 |
| `FontAtlas.java` | 运行时从 Jar 内资源加载字体图集（不在游戏进程里创建 AWT 字体） |
| `VertexBatch.java` / `OverlayBackend.java` | 顶点批次与后端接口 |
| `tools/FontAtlasGen.java` | 构建期字体图集生成器（AWT 只在这里用），必须显式传入字体文件，输出 `font.png` + `font.txt` |
| `tools/fonts/NotoSansSC-OFL.txt` | Noto Sans SC 的 OFL-1.1 许可原文（含版权声明），构建时写入 Agent Jar 的 `META-INF/LICENSE-NotoSansSC.txt` |
| `resources/com/ninezhou/ninevoxel/overlay/` | 生成好的字体图集（已提交） |
| `ninevoxel-overlay-agent.jar` | 编译产物（已提交，被 Go 侧 `go:embed` 嵌入） |

## 重新编译

只改 `overlayagent/` 下的源码或字体工具时需要重新生成 Jar：

```bash
bash scripts/build-overlay-agent.sh
```

脚本需要本机有 JDK（`javac`/`java`/`jar`，支持 `--release 8`）和 `curl`。依赖的 ASM 与 LWJGL 编译期 Jar 会自动从 Maven Central 下载到临时目录，不进入仓库；字体图集源字体 `Noto Sans SC Regular 2.004` 会按固定提交从 notofonts/noto-cjk 下载到临时目录并校验 SHA-256，也不提交字体本体。离线或本地已有字体时可用 `NINEVOXEL_OVERLAY_FONT=/path/to/NotoSansSC-Regular.otf` 指定，脚本仍会校验同一哈希。

注意：LWJGL2 与 LWJGL3 共用 `org.lwjgl.opengl.GL11` 等类名但方法签名不同，脚本按两轮 `javac` 分别编译现代后端与传统后端，不能合并成一个 classpath。现代后端中 GLFW 与 SDL 两个窗口后端分别编译：`ModernGlBackend` 只引用 `org.lwjgl.glfw.*`，`SdlGlBackend` 只引用 `org.lwjgl.sdl.*`（编译期用 `lwjgl-sdl 3.4.3`），运行时按实际触发的呈现钩子反射实例化对应后端——Minecraft 26.3 的库清单里已经没有 `lwjgl-glfw`，不能在任何公共路径上链接 GLFW 的类。

字体图集（`font.png`/`font.txt`）由构建期工具 `tools/FontAtlasGen.java` 使用**固定版本 Noto Sans SC Regular 2.004（SIL OFL-1.1）**渲染生成，不再使用宿主机逻辑字体 `SansSerif` 或系统字体。字体文件和 SHA-256 校验值固定写在 `scripts/build-overlay-agent.sh` 中，生成器还会校验字符集中每个码位都有字形、不存在缺字方框，并在图集溢出时直接失败。`tools/FontAtlasGen.java` 预置 ASCII 与 GB2312 一级常用汉字（3755 字），并扫描源码目录中的全部 `.java` 字符，修改界面文案后不能再用 `SKIP_FONT_ATLAS=1`，需要正常执行脚本重新生成图集；只改逻辑、不新增字符时才可复用图集。图集为 2048×2048，行高按实际可见字形收紧，支持中英文界面文案与常见中文实例名/玩家名。字体版本或字符集范围变化后需要重新生成图集并提交，保证跨平台产物可复现。

脚本还会用 `tools/RelocateAsm.java` 把内嵌 ASM 从 `org.objectweb.asm` 重定位到 `com.ninezhou.ninevoxel.overlay.asm`：游戏 classpath 上常带旧版 ASM（如 Forge 1.7.10 的 `asm-all-5.0.3`），且系统类加载器先搜游戏 classpath、再搜 Agent Jar，不重定位时 Agent 会链接到旧版 ASM，表现为 `transform failed ... IllegalArgumentException`。

Forge/NeoForge 的 ModLauncher 用 `ModuleClassLoader` 加载游戏与 LWJGL，对不属于任何模块的包会回退到平台类加载器，看不到挂在 `AppClassLoader` 上的 `-javaagent` 主 Jar；直接把 `AgentHooks` 注入 GLFW 会每帧抛 `NoClassDefFoundError: com/ninezhou/ninevoxel/overlay/AgentHooks`。因此脚本会把只含 `AgentHooks` 及其内部类 `AgentHooks$OverlayClassLoader`（纯 JDK 依赖的桥接层）的 `META-INF/ninevoxel/overlay-bridge.jar` 内嵌进主 Jar，主 Jar 本身不再包含 `AgentHooks*.class`。`premain` 解出桥接 Jar 并 `appendToBootstrapClassLoaderSearch`，注入点额外把目标类的 `Class` 字面量传给钩子，桥接层再以该类的类加载器为目标创建 `OverlayClassLoader` 装载 `OverlayRuntime` 及各后端：原版/Fabric 下目标是 `AppClassLoader`（与旧行为一致），Forge/NeoForge 下目标是加载 LWJGL 的 `ModuleClassLoader`，后端链接到的正是游戏实际使用的 GL 类。`OverlayClassLoader` 只对 `com.ninezhou.ninevoxel.overlay.*`（`AgentHooks` 本身除外）做子优先加载，其余类型一律委托给目标加载器；这是因为普通父委托优先的 `URLClassLoader` 在 Quilt 的 `KnotClassLoader` 下会把 `OverlayRuntime` 交给系统类加载器加载，随后链接到系统类路径上的重复 LWJGL 副本并触发 `Native Library lwjgl.dll already loaded in another classloader`。

## Go 侧接入

- `internal/launch/overlayagent.go`：`go:embed` 内嵌 Jar；`prepareOverlayAgent` 每次启动落一份到临时目录；`injectOverlayAgentArguments` 在入口类之前插入 `-javaagent:<jar>` 与 `-Dninevoxel.overlay.version=<launcherVersion>`、`hotkey`、`instanceId`、`versionId`、`account`、`accountType`、`skinFace`、`skinHat`（值均做 URL 编码）。其中 `skinFace` / `skinHat` 是当前账号真实皮肤裁出的 8×8 RGBA 像素 Base64（`internal/skin` 抓取并裁剪，启动链路超时 3 秒，失败按无皮肤降级），覆盖层面板头像按格绘制；缺失时回退内置占位头像。
- 是否注入与快捷键由设置项 `launch.inGameOverlay`、`launch.inGameOverlayAcknowledged`、`launch.inGameOverlayHotkey` 控制：覆盖层默认关闭，且必须在设置中主动开启并确认风险提示后才会注入（默认快捷键 `Shift+Tab`）；在启动器「设置 → 运行与启动 → 游戏内覆盖」卡片中修改。
- `internal/launch/process.go` 的 `StartGameProcess`：与引导器一起落地、一起清理，是唯一注入点。

## 操作方式

- 进入游戏后常驻两个 HUD（可在「覆盖设置」页独立开关）：性能 HUD（默认左上，FPS/帧时间/1% Low/内存/时长）与游戏信息 HUD（默认下中，游戏模式/坐标/维度/朝向，可选生命/饥饿/经验；坐标与 F3 调试屏一致保留小数，未进入世界时整个 HUD 隐藏，徽标与性能 HUD 同为 `NV`）；并显示短暂的就绪提示；
- 两个 HUD 均支持 8 个锚点（左上/上/右上/左/右/左下/下/右下）；选择同一锚点时自动排布：顶部组向下竖排、底部组向上竖排、左/右中点向右/左横排，顺序固定为性能 HUD → 游戏信息 HUD；
- 默认 `Shift+Tab`（可在启动器设置中修改）打开/关闭覆盖层面板，打开时按 `Esc` 或点击右上角「收起」也可关闭；
- 面板含「会话概览 / 性能状态 / 覆盖设置 / 关于与诊断」四个页签；覆盖设置页可配置两个 HUD 及只读展示当前快捷键，快捷键修改需回到启动器设置；
- 打开覆盖层时释放鼠标抓取并显示系统光标，点击不会穿透到游戏；SDL3（26.3+）通过 `SDLEventHandler` 内注入的事件过滤方法丢弃键盘、文本与鼠标输入事件，LWJGL2 通过过滤 `Mouse/Keyboard.next()` 实现；GLFW（1.13–26.2）路径尚未实现事件屏蔽；
- 日志与崩溃报告以弹窗分页展示，不依赖滚轮事件；快捷操作：截图目录、实时日志、崩溃报告、重载资源包（提示 F3+T）、复制最新日志、打开游戏目录；
- LWJGL2 路径通过包装 `Mouse.next()/getDX()/getDY()` 与 `Keyboard.next()` 吞掉游戏输入事件；鼠标增量归零，避免视角跟动。

## 已知边界

- 呈现路径：Minecraft 1.13–26.2 OpenGL 经 `GLFW.glfwSwapBuffers`，26.3 的 OpenGL 后端经 `SDLVideo.SDL_GL_SwapWindow`（窗口系统从 GLFW 换成 SDL3），26.4+ 默认的 RenderPearl/Vulkan 后端经 `GameRenderer.render()` 返回前的帧末钩子 + RenderPearl API 绘制。若某个版本/加载器绕开了上述呈现点，则不会显示。注意 26.3 等版本同时带有 RenderPearl API、能被装上 `GameRenderer.render()` 钩子，但实际仍走 OpenGL 交换链；因此 GL 交换钩子不再因存在 RenderPearl 钩子而被屏蔽：运行时只有在连续 3 个帧末钩子之间都没有收到任何 GL 交换帧时，才切换到 RenderPearl 后端（日志打印 `switching to RenderPearl frame hook backend`），否则继续以 GL 交换钩子为准，避免在 render() 返回处画进离屏目标导致“输入被拦截但覆盖层不显示”。
- 字体图集依赖 `java.desktop`（`javax.imageio`）。若精简 JRE 缺少该模块，覆盖层会打印 `font atlas unavailable` 并自禁用，不影响游戏。
- 启动器设置中的「游戏内覆盖」提供启用开关与快捷键修改；两个 HUD 的开关/位置/字段、面板透明度与缩放会在修改时立即写入数据根下的 `overlay-settings.properties`（路径由启动器通过 `-Dninevoxel.overlay.config` 传入），下次启动游戏自动恢复；未传入路径时退回用户主目录 `.ninevoxel-launcher/overlay-settings.properties`。
- 输入屏蔽：LWJGL2（≤1.12.2）通过过滤 `Mouse/Keyboard.next()`（经引导桥接层，Forge 的 `ModuleClassLoader` 环境同样生效）；SDL3（26.3+）在 `SDLEventHandler` 类内注入私有静态方法 `$ninevoxel$pollSdlEvent(SDL_Event)`，并把类内对 `SDLEvents.SDL_PollEvent` 的调用重定向到它，过滤状态通过引导类路径上的 `AgentHooks.isSdlInputCaptured()` / `isBlockedSdlInputType(int)` 查询。26.4 Forge 使用 Java 25 模块层，`org.lwjgl.sdl` 位于 `SECURE-BOOTSTRAP`，外部主 Jar 中的 `SdlInputFilter` 会解析到另一份 `SDL_Event` 副本并触发 `LinkageError`，因此过滤逻辑必须与 `SDLEventHandler` 同模块、同加载器。`RenderPearlBackend` 的 SDL 输入也通过 `AgentHooks` 按转换 `SDLVideo` 时登记的真实 SDL 模块加载器反射调用，避免父委托拿到 app 类路径上的重复 LWJGL 副本而永远读不到按键；GLFW（1.13–26.2）尚未拦截输入回调，点击仍可能同时传到游戏。
- 渲染上下文：Forge/NeoForge 会先创建早期显示窗口（加载界面）再创建游戏主窗口，游戏主窗口带独立的 OpenGL 上下文；覆盖层的 GL 对象（program/VAO/VBO/字体纹理）在创建它的上下文里才有效。运行时记录初始化时的窗口句柄，句柄变化后会打印 `window changed (... -> ...), rebuilding renderer resources` 并在新上下文重建全部绘制资源，否则每帧会产生 `GL_INVALID_VALUE` / `GL_INVALID_OPERATION` 的 GlDebug 错误且 HUD 不可见。窗口重建时 SDL 也可能复用同一个窗口指针地址（释放的堆块被新窗口重新分配到相同地址），此时句柄比较发现不了上下文已更换；现代 GL 后端每帧用 `glIsProgram` 校验旧 program 是否仍属于当前上下文，失效时打印 `GL context changed while window handle ... was reused, rebuilding renderer resources` 并重建绘制资源。RenderPearl（26.4+）使用独立的 GPU 设备对象，不做重建。
- 类加载边界：Quilt 的 `KnotClassLoader` 会把父委托优先的普通 `URLClassLoader` 解析到系统类路径上的重复 LWJGL，因此 `OverlayClassLoader` 对覆盖层包采用子优先加载、其余类型委托给注入点所在的游戏类加载器。若日志出现 `bootstrap bridge installed`、`runtime loaded via com.ninezhou.ninevoxel.overlay.AgentHooks$OverlayClassLoader@... (parent=...)` 与 `frame hook active`，说明覆盖层已正确装载；若出现 `attach failed, overlay disabled` 或 `runtime unavailable, overlay disabled`，覆盖层会自禁用而不注入/不影响游戏。
- Minecraft 26.3 类文件为 Java 25（class 版本 69），内嵌 ASM 必须是 9.9.1 或更高版本，否则转换 `SDLEventHandler` 会报 `Unsupported class file major version 69`。
- 改写仅发生在内存中的类字节码上，不改动磁盘上的游戏 Jar。
## 第三方许可

Jar 内嵌重定位后的 ASM 9.9.1（BSD-3-Clause），`scripts/build-overlay-agent.sh` 打包时会写入 `META-INF/LICENSE-ASM.txt`；字体图集源字体 Noto Sans SC 2.004 使用 SIL OFL-1.1，打包时会把 `tools/fonts/NotoSansSC-OFL.txt` 写入 `META-INF/LICENSE-NotoSansSC.txt`。完整声明见仓库根目录 `THIRD_PARTY_NOTICES.md`。
