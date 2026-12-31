// NineVoxel 覆盖层 Java Agent：以 `-javaagent` 方式进入游戏 JVM，在 LWJGL 的每帧呈现点
// 注入回调并在游戏帧内绘制覆盖层（思路对应 Steam 覆盖层：注入进程 + hook 图形 API 呈现）。
//
// 选择 Java Agent 而非模组的原因：原版实例没有加载器，模组无处挂载；而 Agent 由 JVM 在
// 主类运行前加载，对原版、Fabric、Forge、NeoForge 一视同仁。
//
// 类加载边界：Forge/NeoForge 的 ModLauncher 用 ModuleClassLoader 加载游戏与 LWJGL，
// 不属于任何模块的包会回退给平台类加载器，看不到挂在 AppClassLoader 上的 `-javaagent`
// Jar。因此这里把只含 AgentHooks 及其内部类 OverlayClassLoader 的桥接 Jar 追加到引导类路径，
// 桥接层再按目标类的类加载器装载覆盖层实现类（详见 AgentHooks 注释）。
//
// 边界声明（当前阶段）：
//   - 仅覆盖使用 OpenGL 后端、经 LWJGL2 Display.swapBuffers、LWJGL3 GLFW.glfwSwapBuffers
//     （26.2 及更早的默认 OpenGL 路径）或 LWJGL3 SDL SDL_GL_SwapWindow（26.3 起改用 SDL3
//     的 OpenGL 路径）呈现的版本。26.4+ 默认 Vulkan 的版本不经过这些呈现点，覆盖层静默
//     不显示，但绝不干扰游戏；
//   - 任何异常都在钩子内吞掉并降级，绝不让覆盖层把游戏带崩。
package com.ninezhou.ninevoxel.overlay;

import java.io.File;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.lang.instrument.Instrumentation;
import java.net.URL;
import java.util.jar.JarFile;

/**
 * Agent 入口：安装引导类路径桥接并注册类转换器，改写 LWJGL 的呈现方法入口。
 */
public final class OverlayAgent {

    /** 构建脚本打进主 Jar 的桥接 Jar 资源路径（含 AgentHooks 及其内部类 OverlayClassLoader）。 */
    private static final String BRIDGE_RESOURCE = "META-INF/ninevoxel/overlay-bridge.jar";

    /** 持有打开的桥接 JarFile 引用，确保 JVM 追加到引导类路径后不会被回收关闭。 */
    private static volatile JarFile bridgeJar;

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
            installBootstrapBridge(inst);
            inst.addTransformer(new OverlayTransformer(), false);
            System.err.println("[ninevoxel-overlay] agent attached");
        } catch (Throwable failure) {
            // 桥接安装失败时绝不能继续注入：否则 Forge 等模块类加载器环境会每帧抛
            // NoClassDefFoundError 把游戏带崩。这里直接放弃注册转换器。
            System.err.println("[ninevoxel-overlay] attach failed, overlay disabled: " + failure);
        }
    }

    /**
     * 把内嵌的桥接 Jar 解到临时文件并追加到引导类路径，然后把主 Agent Jar 的路径告诉桥接层。
     */
    private static void installBootstrapBridge(Instrumentation inst) throws Exception {
        ClassLoader own = OverlayAgent.class.getClassLoader();
        InputStream in = own != null
                ? own.getResourceAsStream(BRIDGE_RESOURCE)
                : ClassLoader.getSystemResourceAsStream(BRIDGE_RESOURCE);
        if (in == null) {
            throw new IllegalStateException("缺少内嵌桥接 Jar: " + BRIDGE_RESOURCE);
        }
        File temp = File.createTempFile("ninevoxel-overlay-bridge-", ".jar");
        temp.deleteOnExit();
        try (InputStream src = in; OutputStream out = new FileOutputStream(temp)) {
            byte[] buffer = new byte[8192];
            int read;
            while ((read = src.read(buffer)) != -1) {
                out.write(buffer, 0, read);
            }
        }
        JarFile jar = new JarFile(temp);
        inst.appendToBootstrapClassLoaderSearch(jar);
        bridgeJar = jar;

        String agentJar = resolveAgentJarPath();
        if (agentJar == null) {
            throw new IllegalStateException("无法定位覆盖层 Agent Jar 路径");
        }
        // 必须用引导类加载器解析 AgentHooks：主 Jar 里已不再包含该类，桥接 Jar 才是唯一来源。
        Class<?> hooks = Class.forName(
                "com.ninezhou.ninevoxel.overlay.AgentHooks", false, null);
        hooks.getMethod("configure", String.class).invoke(null, agentJar);
        System.err.println("[ninevoxel-overlay] bootstrap bridge installed");
    }

    private static String resolveAgentJarPath() {
        try {
            URL location = OverlayAgent.class.getProtectionDomain().getCodeSource().getLocation();
            if (location != null && "file".equals(location.getProtocol())) {
                return new File(location.toURI()).getAbsolutePath();
            }
        } catch (Throwable ignored) {
            // 退回 null，由调用方按安装失败处理。
        }
        return null;
    }
}
