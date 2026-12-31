package com.ninezhou.ninevoxel.overlay;

import java.lang.instrument.ClassFileTransformer;
import java.security.ProtectionDomain;

import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

/**
 * 字节码转换器：只在 LWJGL 呈现方法入口插入一条静态调用。
 *
 * <p>目标与语义：
 * <ul>
 *   <li>{@code org.lwjgl.glfw.GLFW.glfwSwapBuffers(long)}（LWJGL3/GLFW，Minecraft 1.13 到
 *       26.2 的 OpenGL 后端）：入口插入 {@code AgentHooks.onGlfwSwapBuffers(window)}；</li>
 *   <li>{@code org.lwjgl.sdl.SDLVideo.SDL_GL_SwapWindow(long)}（LWJGL3/SDL3，Minecraft 26.3+
 *       的 OpenGL 后端）：入口插入 {@code AgentHooks.onSdlSwapWindow(window)}；</li>
 *   <li>{@code org.lwjgl.opengl.Display.swapBuffers()}（LWJGL2，1.12.2 及更早）：入口插入
 *       {@code AgentHooks.onLegacySwapBuffers()}。</li>
 * </ul>
 * 26.3 的版本库清单已不包含 lwjgl-glfw、也没有任何类引用 GLFW，因此必须单独挂 SDL 呈现点；
 * 未加载的类不会进入本转换器，挂了也不会有副作用。</p>
 *
 * <p>为什么用 {@code COMPUTE_MAXS} 而不是 {@code COMPUTE_FRAMES}：插入点位于方法最开头，
 * 且注入代码净栈深为零（long 参数入栈再被 invokestatic 弹出）、局部变量表不变，原有
 * StackMapTable 帧整体平移后仍然有效；而 COMPUTE_FRAMES 需要解析类的继承关系，默认
 * ClassWriter 的类加载器看不到游戏类，容易在转换期抛 ClassNotFoundException。</p>
 */
final class OverlayTransformer implements ClassFileTransformer {

    private static final String HOOKS = "com/ninezhou/ninevoxel/overlay/AgentHooks";

    @Override
    public byte[] transform(ClassLoader loader, String className, Class<?> classBeingRedefined,
                            ProtectionDomain protectionDomain, byte[] classfileBuffer) {
        try {
            if ("org/lwjgl/glfw/GLFW".equals(className)) {
                byte[] patched = injectHook(classfileBuffer, "glfwSwapBuffers", "(J)V", true,
                        "onGlfwSwapBuffers");
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.glfw.GLFW.glfwSwapBuffers");
                }
                return patched;
            }
            if ("org/lwjgl/sdl/SDLVideo".equals(className)) {
                // 26.3 起窗口与呈现改用 SDL3：OpenGL 后端每帧调用 SDL_GL_SwapWindow(long)Z。
                byte[] patched = injectHook(classfileBuffer, "SDL_GL_SwapWindow", "(J)Z", true,
                        "onSdlSwapWindow");
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.sdl.SDLVideo.SDL_GL_SwapWindow");
                }
                return patched;
            }
            if ("org/lwjgl/opengl/Display".equals(className)) {
                byte[] patched = injectHook(classfileBuffer, "swapBuffers", "()V", false,
                        "onLegacySwapBuffers");
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.opengl.Display.swapBuffers");
                }
                return patched;
            }
            if ("net/minecraft/client/renderer/GameRenderer".equals(className)) {
                // Minecraft 26.4+ 引入 RenderPearl，Windows 默认走 Vulkan 渲染 + DXGI 交换链，
                // 不经过 SDL_GL_SwapWindow / vkQueuePresentKHR；改为在 GameRenderer.render()
                // 返回前、Minecraft 统一提交共享 CommandEncoder 之前录制覆盖层 RenderPass。
                if (!hasRenderPearl(loader)) {
                    return null;
                }
                byte[] patched = injectReturnHook(classfileBuffer, "render", "()V", "onRenderPearlFrame");
                if (patched != null) {
                    AgentHooks.markRenderPearlPlatform();
                    System.err.println("[ninevoxel-overlay] hooked net.minecraft.client.renderer.GameRenderer.render (RenderPearl)");
                }
                return patched;
            }
            if ("org/lwjgl/input/Mouse".equals(className)) {
                // 覆盖层打开时吞掉鼠标事件与按键增量，点击不会穿透到游戏。
                byte[] patched = classfileBuffer;
                boolean any = false;
                byte[] step = wrapStatic(patched, className, "next", "()Z",
                        "filterNext", "(Z)Z", Opcodes.IRETURN);
                if (step != null) {
                    patched = step;
                    any = true;
                }
                step = wrapStatic(patched, className, "getDX", "()I",
                        "filterMouseDelta", "(I)I", Opcodes.IRETURN);
                if (step != null) {
                    patched = step;
                    any = true;
                }
                step = wrapStatic(patched, className, "getDY", "()I",
                        "filterMouseDelta", "(I)I", Opcodes.IRETURN);
                if (step != null) {
                    patched = step;
                    any = true;
                }
                if (any) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.input.Mouse input filters");
                }
                return any ? patched : null;
            }
            if ("com/mojang/blaze3d/platform/SDLEventHandler".equals(className)) {
                // 26.3 的键盘/鼠标事件统一从 SDLEvents.SDL_PollEvent 取出；重定向到
                // SdlInputFilter，覆盖层打开时丢弃输入事件，阻止点击/按键穿透到游戏。
                byte[] patched = redirectStaticCall(classfileBuffer,
                        "org/lwjgl/sdl/SDLEvents", "SDL_PollEvent", "(Lorg/lwjgl/sdl/SDL_Event;)Z",
                        "com/ninezhou/ninevoxel/overlay/SdlInputFilter", "pollEvent",
                        "(Lorg/lwjgl/sdl/SDL_Event;)Z");
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked com.mojang.blaze3d.platform.SDLEventHandler.pollEvents input filter");
                }
                return patched;
            }
            if ("org/lwjgl/input/Keyboard".equals(className)) {
                byte[] patched = wrapStatic(classfileBuffer, className, "next", "()Z",
                        "filterNext", "(Z)Z", Opcodes.IRETURN);
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.input.Keyboard.next filter");
                }
                return patched;
            }
        } catch (Throwable failure) {
            // 转换失败必须退回未修改的字节码，让游戏照常运行。
            System.err.println("[ninevoxel-overlay] transform failed for " + className + ": " + failure);
            failure.printStackTrace();
        }
        return null;
    }

    /**
     * 在目标方法第一条指令前插入静态钩子调用。
     *
     * @param original     原始类字节码
     * @param methodName   目标方法名
     * @param methodDesc   目标方法描述符
     * @param passWindow   是否把第一个 long 参数（窗口句柄）传给钩子
     * @param hookName     AgentHooks 中的静态钩子方法名（入参为 (J)V 或 ()V）
     * @return 修改后的字节码；未找到目标方法时返回 null
     */
    private static byte[] injectHook(byte[] original, final String methodName, final String methodDesc,
                                     final boolean passWindow, final String hookName) {
        final boolean[] found = new boolean[1];
        ClassReader reader = new ClassReader(original);
        ClassWriter writer = new ClassWriter(reader, ClassWriter.COMPUTE_MAXS);
        ClassVisitor visitor = new ClassVisitor(Opcodes.ASM9, writer) {
            @Override
            public MethodVisitor visitMethod(int access, String name, String desc, String signature,
                                             String[] exceptions) {
                MethodVisitor base = super.visitMethod(access, name, desc, signature, exceptions);
                if (!methodName.equals(name) || !methodDesc.equals(desc)) {
                    return base;
                }
                return new MethodVisitor(Opcodes.ASM9, base) {
                    @Override
                    public void visitCode() {
                        super.visitCode();
                        found[0] = true;
                        if (passWindow) {
                            visitVarInsn(Opcodes.LLOAD, 0);
                            visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, hookName, "(J)V", false);
                        } else {
                            visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, hookName, "()V", false);
                        }
                    }
                };
            }
        };
        reader.accept(visitor, 0);
        return found[0] ? writer.toByteArray() : null;
    }

    /**
     * 判断当前运行环境是否包含 RenderPearl（Minecraft 26.4+）。
     * 使用资源探测而不是 Class.forName，避免在转换期提前触发渲染类加载。
     */
    private static boolean hasRenderPearl(ClassLoader loader) {
        ClassLoader check = loader != null ? loader : ClassLoader.getSystemClassLoader();
        if (check != null && check.getResource("com/mojang/renderpearl/api/device/GpuDevice.class") != null) {
            return true;
        }
        ClassLoader own = OverlayTransformer.class.getClassLoader();
        return own != null && own != check
                && own.getResource("com/mojang/renderpearl/api/device/GpuDevice.class") != null;
    }

    /**
     * 在目标 void 方法的每个 RETURN 指令前插入无参静态钩子调用。
     *
     * <p>与入口注入相同，插入点栈为空、不引入分支，COMPUTE_MAXS 足以保持现有
     * StackMapTable 有效。</p>
     *
     * @param original   原始类字节码
     * @param methodName 目标方法名
     * @param methodDesc 目标方法描述符（必须返回 void）
     * @param hookName   AgentHooks 中的无参静态钩子方法名
     * @return 修改后的字节码；未找到目标方法时返回 null
     */
    private static byte[] injectReturnHook(byte[] original, final String methodName,
                                           final String methodDesc, final String hookName) {
        final boolean[] found = new boolean[1];
        ClassReader reader = new ClassReader(original);
        ClassWriter writer = new ClassWriter(reader, ClassWriter.COMPUTE_MAXS);
        ClassVisitor visitor = new ClassVisitor(Opcodes.ASM9, writer) {
            @Override
            public MethodVisitor visitMethod(int access, String name, String desc, String signature,
                                             String[] exceptions) {
                MethodVisitor base = super.visitMethod(access, name, desc, signature, exceptions);
                if (!methodName.equals(name) || !methodDesc.equals(desc)) {
                    return base;
                }
                return new MethodVisitor(Opcodes.ASM9, base) {
                    @Override
                    public void visitInsn(int opcode) {
                        if (opcode == Opcodes.RETURN) {
                            found[0] = true;
                            visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, hookName, "()V", false);
                        }
                        super.visitInsn(opcode);
                    }
                };
            }
        };
        reader.accept(visitor, 0);
        return found[0] ? writer.toByteArray() : null;
    }

    /**
     * 把类中对某个静态方法的调用重定向到另一个同签名的静态方法。
     *
     * <p>不改变方法结构、不插入分支，也不需要重新计算 StackMapTable；仅在发现至少一处
     * 匹配调用时返回新字节码，否则返回 null 让调用方视为未命中。</p>
     */
    private static byte[] redirectStaticCall(byte[] original, final String oldOwner,
                                             final String oldName, final String oldDesc,
                                             final String newOwner, final String newName,
                                             final String newDesc) {
        final boolean[] found = new boolean[1];
        ClassReader reader = new ClassReader(original);
        ClassWriter writer = new ClassWriter(reader, ClassWriter.COMPUTE_MAXS);
        ClassVisitor visitor = new ClassVisitor(Opcodes.ASM9, writer) {
            @Override
            public MethodVisitor visitMethod(int access, String name, String desc, String signature,
                                             String[] exceptions) {
                MethodVisitor base = super.visitMethod(access, name, desc, signature, exceptions);
                return new MethodVisitor(Opcodes.ASM9, base) {
                    @Override
                    public void visitMethodInsn(int opcode, String owner, String mName, String mDesc,
                                                boolean isInterface) {
                        if (opcode == Opcodes.INVOKESTATIC && oldOwner.equals(owner)
                                && oldName.equals(mName) && oldDesc.equals(mDesc)) {
                            found[0] = true;
                            super.visitMethodInsn(opcode, newOwner, newName, newDesc, false);
                            return;
                        }
                        super.visitMethodInsn(opcode, owner, mName, mDesc, isInterface);
                    }
                };
            }
        };
        reader.accept(visitor, 0);
        return found[0] ? writer.toByteArray() : null;
    }

    /**
     * 把无参静态方法包装成「调用原方法 → 结果过一遍 AgentHooks 过滤器」。
     *
     * <p>原方法改名为 {@code $ninevoxel$<原名>} 后原地保留，新生成的同名方法只有一条
     * 直线字节码（没有分支，因此无需重新计算 StackMapTable），从而不需要
     * {@code COMPUTE_FRAMES}。覆盖层打开时，原方法仍会执行（事件队列照常被消费），
     * 只是返回值被过滤器改写（下一事件返回 false、鼠标增量归零）。</p>
     *
     * @return 修改后的字节码；未找到目标方法时返回 null
     */
    private static byte[] wrapStatic(byte[] original, final String owner, final String methodName,
                                     final String methodDesc, final String hookName,
                                     final String hookDesc, final int returnOpcode) {
        final boolean[] found = new boolean[1];
        final String renamed = "$ninevoxel$" + methodName;
        ClassReader reader = new ClassReader(original);
        ClassWriter writer = new ClassWriter(reader, ClassWriter.COMPUTE_MAXS);
        ClassVisitor visitor = new ClassVisitor(Opcodes.ASM9, writer) {
            @Override
            public MethodVisitor visitMethod(int access, String name, String desc, String signature,
                                             String[] exceptions) {
                if (methodName.equals(name) && methodDesc.equals(desc)) {
                    found[0] = true;
                    return super.visitMethod(access | Opcodes.ACC_SYNTHETIC, renamed, desc, signature,
                            exceptions);
                }
                return super.visitMethod(access, name, desc, signature, exceptions);
            }

            @Override
            public void visitEnd() {
                if (found[0]) {
                    // public static 与原方法一致：原方法本身都是 public static。
                    MethodVisitor wrapper = super.visitMethod(Opcodes.ACC_PUBLIC | Opcodes.ACC_STATIC,
                            methodName, methodDesc, null, null);
                    wrapper.visitCode();
                    wrapper.visitMethodInsn(Opcodes.INVOKESTATIC, owner, renamed, methodDesc, false);
                    wrapper.visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, hookName, hookDesc, false);
                    wrapper.visitInsn(returnOpcode);
                    wrapper.visitMaxs(0, 0);
                    wrapper.visitEnd();
                }
                super.visitEnd();
            }
        };
        reader.accept(visitor, 0);
        return found[0] ? writer.toByteArray() : null;
    }
}