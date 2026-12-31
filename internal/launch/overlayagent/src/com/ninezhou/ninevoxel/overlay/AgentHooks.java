package com.ninezhou.ninevoxel.overlay;

import java.io.File;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;
import java.nio.ByteBuffer;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;

/**
 * 被注入到 LWJGL 呈现方法与输入方法里的静态钩子（引导类路径桥接层）。
 *
 * <p>这个类会被单独打进一个极小的桥接 Jar，由 {@link OverlayAgent} 在 premain 阶段通过
 * {@code Instrumentation.appendToBootstrapClassLoaderSearch} 挂到引导类路径上，因此
 * 任何类加载器（包括原版/Fabric 的 AppClassLoader 与 Forge/NeoForge 的
 * {@code cpw.mods.cl.ModuleClassLoader}）都能沿「平台 → 引导」的委托链解析到它。</p>
 *
 * <p>桥接层刻意只依赖 JDK 类，不直接引用 {@code OverlayRuntime}、LWJGL 等任何游戏侧类型：
 * 覆盖层实现类由首次调用时创建的 {@link URLClassLoader} 以「目标类所在的类加载器」为父
 * 加载器装载。原版/Fabric 下父加载器就是 AppClassLoader，行为与之前一致；Forge/NeoForge
 * 下父加载器是加载 LWJGL 的 ModuleClassLoader，后端引用到的 GL 类正是游戏实际使用的那一份。
 * 这样既解决了 ModuleClassLoader 默认回退到平台类加载器导致的
 * {@code NoClassDefFoundError: AgentHooks}，又不会让后端链接到错误的 LWJGL 副本。</p>
 *
 * <p>所有钩子都吞掉一切异常：钩子运行在游戏渲染线程上，任何未捕获异常都会让游戏崩溃，
 * 装载失败时覆盖层静默停用。</p>
 */
public final class AgentHooks {

    /** 与原 OverlayRuntime 中的平台常量保持一致（桥接层不能引用该类）。 */
    private static final int PLATFORM_LEGACY = 0;
    private static final int PLATFORM_GLFW = 1;
    private static final int PLATFORM_SDL = 2;

    /**
     * 当前进程的 GameRenderer 是否装了 RenderPearl 帧末钩子。
     * 注意：很多版本（例如 26.3）虽然带有 RenderPearl API 且能装上帧末钩子，实际仍走
     * OpenGL + SDL_GL_SwapWindow，因此这里不能用来屏蔽 GL 呈现钩子；由 OverlayRuntime
     * 按实际收到的帧类型决定使用 GL 交换钩子还是 RenderPearl 帧末钩子。
     */
    private static volatile boolean renderPearlPlatform;

    /** 主 Agent Jar 的绝对路径，由 premain 写入；URLClassLoader 从这里定义覆盖层实现类。 */
    private static volatile String agentJarPath;

    private static volatile Method onFrameMethod;
    private static volatile Method onRenderPearlFrameMethod;
    private static volatile Method isInputCapturedMethod;

    /** 运行时装载失败后不再重试，避免每帧重复异常与重复日志。 */
    private static volatile boolean runtimeUnavailable;

    /**
     * 加载游戏实际使用的 {@code org.lwjgl.sdl} 模块的类加载器。
     *
     * <p>Forge 26.4+ 把 LWJGL 放进 SECURE-BOOTSTRAP 模块层，而 launcher 的 app 类路径上
     * 也带着同一批 Jar；覆盖层运行时若沿常规父委托加载 {@code SDLKeyboard}，会拿到 app
     * 那份未绑定 native 状态的副本，{@code SDL_GetKeyboardState()} 永远返回全零。
     * 转换 {@code org.lwjgl.sdl.SDLVideo} 时拿到的 loader 才是游戏真正使用的模块加载器，
     * 由它反射加载 SDL 输入函数即可读到真实键鼠状态。</p>
     */
    private static volatile ClassLoader sdlClassLoader;
    private static volatile boolean sdlResolved;
    private static volatile Method sdlGetKeyboardState;
    private static volatile Method sdlGetMouseState;
    private static volatile Method sdlGetWindowRelativeMouseMode;
    private static volatile Method sdlSetWindowRelativeMouseMode;
    private static volatile Method sdlShowCursor;
    private static volatile Method sdlGetWindowSize;

    private AgentHooks() {
    }

    /** 由 {@link OverlayAgent} 在安装桥接后调用。 */
    public static void configure(String agentJar) {
        agentJarPath = agentJar;
    }

    /** 由 OverlayTransformer 在转换 GameRenderer 时调用。 */
    public static void markRenderPearlPlatform() {
        renderPearlPlatform = true;
    }

    /**
     * 供注入到游戏类里的 SDL 事件过滤方法查询：覆盖层当前是否正在捕获输入。
     *
     * <p>纯 JDK 方法，不引用任何 LWJGL/Minecraft 类型，各模块类加载器（包括 Forge 26.4+
     * 的模块层）都能直接调用引导类路径上的本类，避免外部滤镜类被 app 类加载器加载后
     * 链接到另一份 {@code org.lwjgl.sdl.SDL_Event} 导致类加载冲突。</p>
     */
    public static boolean isSdlInputCaptured() {
        Method captured = isInputCapturedMethod;
        if (captured == null) {
            return false;
        }
        try {
            return ((Boolean) captured.invoke(null)).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /** 供注入代码判断某个 SDL 事件类型是否属于需要丢弃的键盘/鼠标输入事件。 */
    public static boolean isBlockedSdlInputType(int type) {
        return (type >= 768 && type <= 772) || (type >= 1024 && type <= 1027);
    }

    /**
     * 由 OverlayTransformer 在转换 {@code org.lwjgl.sdl.SDLVideo} 时记录游戏使用的
     * SDL 模块加载器，供输入查询反射加载 {@code SDLKeyboard/SDLMouse/SDLVideo}。
     */
    public static void setSdlClassLoader(ClassLoader loader) {
        if (loader == null || sdlClassLoader == loader) {
            return;
        }
        synchronized (AgentHooks.class) {
            sdlClassLoader = loader;
            sdlResolved = false;
            sdlGetKeyboardState = null;
            sdlGetMouseState = null;
            sdlGetWindowRelativeMouseMode = null;
            sdlSetWindowRelativeMouseMode = null;
            sdlShowCursor = null;
            sdlGetWindowSize = null;
        }
    }

    private static boolean ensureSdlResolvedLocked() {
        if (sdlResolved) {
            return true;
        }
        ClassLoader loader = sdlClassLoader;
        if (loader == null) {
            return false;
        }
        try {
            Class<?> keyboard = Class.forName("org.lwjgl.sdl.SDLKeyboard", false, loader);
            Class<?> mouse = Class.forName("org.lwjgl.sdl.SDLMouse", false, loader);
            Class<?> video = Class.forName("org.lwjgl.sdl.SDLVideo", false, loader);
            sdlGetKeyboardState = keyboard.getMethod("SDL_GetKeyboardState");
            sdlGetMouseState = mouse.getMethod("SDL_GetMouseState", FloatBuffer.class, FloatBuffer.class);
            sdlGetWindowRelativeMouseMode = mouse.getMethod("SDL_GetWindowRelativeMouseMode", long.class);
            sdlSetWindowRelativeMouseMode = mouse.getMethod(
                    "SDL_SetWindowRelativeMouseMode", long.class, boolean.class);
            sdlShowCursor = mouse.getMethod("SDL_ShowCursor");
            sdlGetWindowSize = video.getMethod("SDL_GetWindowSize",
                    long.class, IntBuffer.class, IntBuffer.class);
            sdlResolved = true;
            return true;
        } catch (Throwable failure) {
            System.err.println("[ninevoxel-overlay] SDL input bridge unavailable: " + failure);
            return false;
        }
    }

    private static boolean ensureSdlResolved() {
        if (sdlResolved) {
            return true;
        }
        synchronized (AgentHooks.class) {
            return ensureSdlResolvedLocked();
        }
    }

    /** 读取游戏 SDL 模块维护的键盘状态缓冲区（512 字节，按 scancode 索引）。 */
    public static ByteBuffer sdlKeyboardState() {
        if (!ensureSdlResolved()) {
            return null;
        }
        try {
            return (ByteBuffer) sdlGetKeyboardState.invoke(null);
        } catch (Throwable ignored) {
            return null;
        }
    }

    /** 查询全局鼠标坐标与按键掩码（SDL_GetMouseState）。 */
    public static int sdlMouseState(FloatBuffer x, FloatBuffer y) {
        if (!ensureSdlResolved()) {
            return 0;
        }
        try {
            return ((Integer) sdlGetMouseState.invoke(null, x, y)).intValue();
        } catch (Throwable ignored) {
            return 0;
        }
    }

    /** 查询窗口大小（SDL_GetWindowSize）。 */
    public static boolean sdlWindowSize(long window, IntBuffer width, IntBuffer height) {
        if (!ensureSdlResolved()) {
            return false;
        }
        try {
            return ((Boolean) sdlGetWindowSize.invoke(
                    null, Long.valueOf(window), width, height)).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /** 查询窗口相对鼠标模式。 */
    public static boolean sdlGetWindowRelativeMouseMode(long window) {
        if (!ensureSdlResolved()) {
            return false;
        }
        try {
            return ((Boolean) sdlGetWindowRelativeMouseMode.invoke(
                    null, Long.valueOf(window))).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /** 设置窗口相对鼠标模式。 */
    public static boolean sdlSetWindowRelativeMouseMode(long window, boolean mode) {
        if (!ensureSdlResolved()) {
            return false;
        }
        try {
            return ((Boolean) sdlSetWindowRelativeMouseMode.invoke(
                    null, Long.valueOf(window), Boolean.valueOf(mode))).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /** 显示鼠标光标（SDL_ShowCursor）。 */
    public static boolean sdlShowCursor() {
        if (!ensureSdlResolved()) {
            return false;
        }
        try {
            return ((Boolean) sdlShowCursor.invoke(null)).booleanValue();
        } catch (Throwable ignored) {
            return false;
        }
    }

    /**
     * 按目标类所在的类加载器装载覆盖层运行时（只成功装载一次）。
     *
     * @param anchor 被注入钩子的目标类（GLFW / SDLVideo / Display / GameRenderer 等）
     */
    private static boolean ensureRuntime(Class<?> anchor) {
        if (onFrameMethod != null) {
            return true;
        }
        if (runtimeUnavailable) {
            return false;
        }
        synchronized (AgentHooks.class) {
            return loadRuntimeLocked(anchor);
        }
    }

    private static boolean loadRuntimeLocked(Class<?> anchor) {
        if (onFrameMethod != null) {
            return true;
        }
        if (runtimeUnavailable) {
            return false;
        }
        try {
            String path = agentJarPath;
            if (path == null || path.length() == 0) {
                throw new IllegalStateException("未配置覆盖层 Agent Jar 路径");
            }
            ClassLoader parent = anchor != null ? anchor.getClassLoader() : null;
            if (parent == null) {
                parent = ClassLoader.getSystemClassLoader();
            }
            URLClassLoader loader = new OverlayClassLoader(
                    new URL[] { new File(path).toURI().toURL() }, parent);
            Class<?> runtime = Class.forName(
                    "com.ninezhou.ninevoxel.overlay.OverlayRuntime", true, loader);
            Method frame = runtime.getDeclaredMethod("onFrame", long.class, int.class);
            frame.setAccessible(true);
            Method pearl = runtime.getDeclaredMethod("onRenderPearlFrame");
            pearl.setAccessible(true);
            Method captured = runtime.getDeclaredMethod("isInputCaptured");
            captured.setAccessible(true);
            onRenderPearlFrameMethod = pearl;
            isInputCapturedMethod = captured;
            onFrameMethod = frame;
            System.err.println("[ninevoxel-overlay] runtime loaded via " + runtime.getClassLoader()
                    + " (parent=" + parent + ")");
            return true;
        } catch (Throwable failure) {
            runtimeUnavailable = true;
            System.err.println("[ninevoxel-overlay] runtime unavailable, overlay disabled: " + failure);
            return false;
        }
    }

    private static void invokeFrame(long window, int platformKind, Class<?> anchor) {
        try {
            Method frame = onFrameMethod;
            if (frame == null) {
                if (!ensureRuntime(anchor)) {
                    return;
                }
                frame = onFrameMethod;
            }
            frame.invoke(null, Long.valueOf(window), Integer.valueOf(platformKind));
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * LWJGL3 / GLFW 路径：{@code GLFW.glfwSwapBuffers(long window)} 入口调用
     * （Minecraft 1.13 到 26.2 的默认路径）。
     *
     * @param window GLFW 窗口句柄
     * @param anchor 注入点所在类（{@code org.lwjgl.glfw.GLFW}），用于定位正确的类加载器
     */
    public static void onGlfwSwapBuffers(long window, Class<?> anchor) {
        invokeFrame(window, PLATFORM_GLFW, anchor);
    }

    /**
     * LWJGL3 / SDL 路径：{@code SDLVideo.SDL_GL_SwapWindow(long window)} 入口调用
     * （Minecraft 26.3+ 的 OpenGL 呈现路径）。
     *
     * @param window SDL 窗口指针
     * @param anchor 注入点所在类（{@code org.lwjgl.sdl.SDLVideo}）
     */
    public static void onSdlSwapWindow(long window, Class<?> anchor) {
        invokeFrame(window, PLATFORM_SDL, anchor);
    }

    /**
     * LWJGL2 路径：{@code Display.swapBuffers()} 入口调用。
     *
     * @param anchor 注入点所在类（{@code org.lwjgl.opengl.Display}）
     */
    public static void onLegacySwapBuffers(Class<?> anchor) {
        invokeFrame(0L, PLATFORM_LEGACY, anchor);
    }

    /**
     * Minecraft 26.4+ / RenderPearl 路径：{@code GameRenderer.render()} 返回前调用。
     *
     * <p>26.4 Windows 默认使用 Vulkan 渲染 + DXGI 交换链，{@code SDL_GL_SwapWindow} 不会命中；
     * 这里在游戏统一提交共享 {@code CommandEncoder} 之前录制覆盖层 RenderPass。</p>
     *
     * @param anchor 注入点所在类（{@code net.minecraft.client.renderer.GameRenderer}）
     */
    public static void onRenderPearlFrame(Class<?> anchor) {
        if (!renderPearlPlatform) {
            return;
        }
        try {
            if (!ensureRuntime(anchor)) {
                return;
            }
            onRenderPearlFrameMethod.invoke(null);
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * 输入过滤钩子：包在 {@code Mouse.next()/Keyboard.next()} 外层。
     * 覆盖层打开时返回 false（事件已在原方法里被消费掉），避免点击/按键穿透到游戏。
     */
    public static boolean filterNext(boolean original, Class<?> anchor) {
        try {
            Method captured = isInputCapturedMethod;
            if (captured == null) {
                if (!ensureRuntime(anchor)) {
                    return original;
                }
                captured = isInputCapturedMethod;
            }
            return ((Boolean) captured.invoke(null)).booleanValue() ? false : original;
        } catch (Throwable ignored) {
            return original;
        }
    }

    /**
     * 输入过滤钩子：包在 {@code Mouse.getDX()/getDY()} 外层。
     * 覆盖层打开时把视角增量归零，避免鼠标移动带动游戏镜头。
     */
    public static int filterMouseDelta(int original, Class<?> anchor) {
        try {
            Method captured = isInputCapturedMethod;
            if (captured == null) {
                if (!ensureRuntime(anchor)) {
                    return original;
                }
                captured = isInputCapturedMethod;
            }
            return ((Boolean) captured.invoke(null)).booleanValue() ? 0 : original;
        } catch (Throwable ignored) {
            return original;
        }
    }

    /**
     * 覆盖层专用类加载器：只把 {@code com.ninezhou.ninevoxel.overlay.*} 从主 Agent Jar 自己加载，
     * 其余类型（LWJGL、Minecraft 等）一律交给注入点所在的游戏类加载器解析。
     *
     * <p>普通 {@link URLClassLoader} 是父委托优先：Quilt Loader 的 {@code KnotClassLoader}
     * 父级是系统类加载器，而 {@code -javaagent} 会把主 Agent Jar 挂进系统类路径，于是
     * {@code OverlayRuntime} 被系统类加载器加载，随后它引用的 LWJGL 也落到系统类路径上的
     * 副本，触发 {@code Native Library lwjgl.dll already loaded in another classloader}。
     * 这里对覆盖层自身包做子优先加载，保证运行时和桥接层共用同一个游戏类加载器视图。</p>
     */
    private static final class OverlayClassLoader extends URLClassLoader {

        private final ClassLoader target;

        OverlayClassLoader(URL[] urls, ClassLoader target) {
            super(urls, target);
            this.target = target;
        }

        @Override
        protected Class<?> loadClass(String name, boolean resolve) throws ClassNotFoundException {
            synchronized (getClassLoadingLock(name)) {
                Class<?> loaded = findLoadedClass(name);
                if (loaded == null) {
                    if (name.startsWith("com.ninezhou.ninevoxel.overlay.")
                            && !"com.ninezhou.ninevoxel.overlay.AgentHooks".equals(name)) {
                        try {
                            loaded = findClass(name);
                        } catch (ClassNotFoundException ignored) {
                            // 非主 Jar 内的覆盖层类（如引导桥接层）继续交给游戏类加载器链。
                        }
                    }
                    if (loaded == null) {
                        loaded = target.loadClass(name);
                    }
                }
                if (resolve) {
                    resolveClass(loaded);
                }
                return loaded;
            }
        }
    }
}
