package com.ninezhou.ninevoxel.overlay;

/**
 * 被注入到 LWJGL 呈现方法里的静态钩子。
 *
 * <p>这里只做一件事：把调用转给 {@link OverlayRuntime}，并吞掉一切异常。钩子运行在游戏
 * 渲染线程上，任何未捕获异常都会让游戏崩溃，因此这一层兜底不可省略。</p>
 */
public final class AgentHooks {

    /**
     * 当前进程是否存在 RenderPearl 渲染层（Minecraft 26.4+）。
     * 置位后所有 GL 呈现钩子都不再触发，只由 GameRenderer.render() 末尾钩子驱动覆盖层。
     */
    private static volatile boolean renderPearlPlatform;

    private AgentHooks() {
    }

    /** 由 OverlayTransformer 在转换 GameRenderer 时调用。 */
    public static void markRenderPearlPlatform() {
        renderPearlPlatform = true;
    }

    /**
     * LWJGL3 / GLFW 路径：{@code GLFW.glfwSwapBuffers(long window)} 入口调用
     * （Minecraft 1.13 到 26.2 的默认路径）。
     *
     * @param window GLFW 窗口句柄
     */
    public static void onGlfwSwapBuffers(long window) {
        if (renderPearlPlatform) {
            return;
        }
        try {
            OverlayRuntime.onFrame(window, OverlayRuntime.PLATFORM_GLFW);
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * LWJGL3 / SDL 路径：{@code SDLVideo.SDL_GL_SwapWindow(long window)} 入口调用
     * （Minecraft 26.3+ 的 OpenGL 呈现路径）。
     *
     * @param window SDL 窗口指针
     */
    public static void onSdlSwapWindow(long window) {
        if (renderPearlPlatform) {
            return;
        }
        try {
            OverlayRuntime.onFrame(window, OverlayRuntime.PLATFORM_SDL);
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * LWJGL2 路径：{@code Display.swapBuffers()} 入口调用。
     */
    public static void onLegacySwapBuffers() {
        if (renderPearlPlatform) {
            return;
        }
        try {
            OverlayRuntime.onFrame(0L, OverlayRuntime.PLATFORM_LEGACY);
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * Minecraft 26.4+ / RenderPearl 路径：{@code GameRenderer.render()} 返回前调用。
     *
     * <p>26.4 Windows 默认使用 Vulkan 渲染 + DXGI 交换链，{@code SDL_GL_SwapWindow} 不会命中；
     * 这里在游戏统一提交共享 {@code CommandEncoder} 之前录制覆盖层 RenderPass。</p>
     */
    public static void onRenderPearlFrame() {
        if (!renderPearlPlatform) {
            return;
        }
        try {
            OverlayRuntime.onRenderPearlFrame();
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * 输入过滤钩子：包在 {@code Mouse.next()/Keyboard.next()} 外层。
     * 覆盖层打开时返回 false（事件已在原方法里被消费掉），避免点击/按键穿透到游戏。
     */
    public static boolean filterNext(boolean original) {
        try {
            return OverlayRuntime.isInputCaptured() ? false : original;
        } catch (Throwable ignored) {
            return original;
        }
    }

    /**
     * 输入过滤钩子：包在 {@code Mouse.getDX()/getDY()} 外层。
     * 覆盖层打开时把视角增量归零，避免鼠标移动带动游戏镜头。
     */
    public static int filterMouseDelta(int original) {
        try {
            return OverlayRuntime.isInputCaptured() ? 0 : original;
        } catch (Throwable ignored) {
            return original;
        }
    }
}