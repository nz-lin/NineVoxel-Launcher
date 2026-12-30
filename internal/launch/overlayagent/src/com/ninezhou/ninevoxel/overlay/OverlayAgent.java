// NineVoxel 覆盖层 Java Agent：以 `-javaagent` 方式进入游戏 JVM，在 LWJGL 的每帧呈现点
// 注入回调并在游戏帧内绘制覆盖层（思路对应 Steam 覆盖层：注入进程 + hook 图形 API 呈现）。
//
// 选择 Java Agent 而非模组的原因：原版实例没有加载器，模组无处挂载；而 Agent 由 JVM 在
// 主类运行前加载，对原版、Fabric、Forge、NeoForge 一视同仁。
//
// 边界声明（当前阶段）：
//   - 仅覆盖使用 OpenGL 后端、经 LWJGL2 Display.swapBuffers、LWJGL3 GLFW.glfwSwapBuffers
//     （26.2 及更早的默认 OpenGL 路径）或 LWJGL3 SDL SDL_GL_SwapWindow（26.3 起改用 SDL3
//     的 OpenGL 路径）呈现的版本。26.4+ 默认 Vulkan 的版本不经过这些呈现点，覆盖层静默
//     不显示，但绝不干扰游戏；
//   - 任何异常都在钩子内吞掉并降级，绝不让覆盖层把游戏带崩。
package com.ninezhou.ninevoxel.overlay;

import java.lang.instrument.Instrumentation;

/**
 * Agent 入口：注册类转换器，改写 LWJGL 的呈现方法入口。
 */
public final class OverlayAgent {

    private OverlayAgent() {
    }

    /**
     * JVM 启动时的 premain。
     *
     * @param agentArgs 未使用的 agent 参数
     * @param inst      JVM 注入的 Instrumentation
     */
    public static void premain(String agentArgs, Instrumentation inst) {
        try {
            inst.addTransformer(new OverlayTransformer(), false);
            System.err.println("[ninevoxel-overlay] agent attached");
        } catch (Throwable failure) {
            System.err.println("[ninevoxel-overlay] attach failed: " + failure);
        }
    }
}