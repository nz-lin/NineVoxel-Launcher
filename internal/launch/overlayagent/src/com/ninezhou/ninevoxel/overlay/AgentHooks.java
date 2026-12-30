package com.ninezhou.ninevoxel.overlay;

/**
 * 被注入到 LWJGL 呈现方法里的静态钩子。
 *
 * <p>这里只做一件事：把调用转给 {@link OverlayRuntime}，并吞掉一切异常。钩子运行在游戏
 * 渲染线程上，任何未捕获异常都会让游戏崩溃，因此这一层兜底不可省略。</p>
 */
public final class AgentHooks {

    private AgentHooks() {
    }

    /**
     * LWJGL3 路径：{@code GLFW.glfwSwapBuffers(long window)} 入口调用。
     *
     * @param window GLFW 窗口句柄
     */
    public static void onGlfwSwapBuffers(long window) {
        try {
            OverlayRuntime.onFrame(window, true);
        } catch (Throwable ignored) {
            // 覆盖层失败不能影响游戏帧循环。
        }
    }

    /**
     * LWJGL2 路径：{@code Display.swapBuffers()} 入口调用。
     */
    public static void onLegacySwapBuffers() {
        try {
            OverlayRuntime.onFrame(0L, false);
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