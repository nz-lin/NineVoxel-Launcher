package com.ninezhou.ninevoxel.overlay;

import java.io.File;
import java.lang.reflect.Method;
import java.net.URL;
import java.net.URLClassLoader;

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
     * 当前进程是否存在 RenderPearl 渲染层（Minecraft 26.4+）。
     * 置位后所有 GL 呈现钩子都不再触发，只由 GameRenderer.render() 末尾钩子驱动覆盖层。
     */
    private static volatile boolean renderPearlPlatform;

    /** 主 Agent Jar 的绝对路径，由 premain 写入；URLClassLoader 从这里定义覆盖层实现类。 */
    private static volatile String agentJarPath;

    private static volatile Method onFrameMethod;
    private static volatile Method onRenderPearlFrameMethod;
    private static volatile Method isInputCapturedMethod;

    /** 运行时装载失败后不再重试，避免每帧重复异常与重复日志。 */
    private static volatile boolean runtimeUnavailable;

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
            URLClassLoader loader = new URLClassLoader(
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
            System.err.println("[ninevoxel-overlay] runtime loaded via " + loader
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
        if (renderPearlPlatform) {
            return;
        }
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
        if (renderPearlPlatform) {
            return;
        }
        invokeFrame(window, PLATFORM_SDL, anchor);
    }

    /**
     * LWJGL2 路径：{@code Display.swapBuffers()} 入口调用。
     *
     * @param anchor 注入点所在类（{@code org.lwjgl.opengl.Display}）
     */
    public static void onLegacySwapBuffers(Class<?> anchor) {
        if (renderPearlPlatform) {
            return;
        }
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
}
