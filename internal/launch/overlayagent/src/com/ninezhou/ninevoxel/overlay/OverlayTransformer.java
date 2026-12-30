package com.ninezhou.ninevoxel.overlay;

import java.lang.instrument.ClassFileTransformer;
import java.security.ProtectionDomain;

import org.objectweb.asm.ClassReader;
import org.objectweb.asm.ClassVisitor;
import org.objectweb.asm.ClassWriter;
import org.objectweb.asm.MethodVisitor;
import org.objectweb.asm.Opcodes;

/**
 * 字节码转换器：只在两个 LWJGL 呈现方法入口插入一条静态调用。
 *
 * <p>目标与语义：
 * <ul>
 *   <li>{@code org.lwjgl.glfw.GLFW.glfwSwapBuffers(long)}（LWJGL3，Minecraft 1.13+ 直到
 *       26.3 的 OpenGL 后端）：入口插入 {@code AgentHooks.onGlfwSwapBuffers(window)}；</li>
 *   <li>{@code org.lwjgl.opengl.Display.swapBuffers()}（LWJGL2，1.12.2 及更早）：入口插入
 *       {@code AgentHooks.onLegacySwapBuffers()}。</li>
 * </ul>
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
                byte[] patched = injectHook(classfileBuffer, "glfwSwapBuffers", "(J)V", true);
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.glfw.GLFW.glfwSwapBuffers");
                }
                return patched;
            }
            if ("org/lwjgl/opengl/Display".equals(className)) {
                byte[] patched = injectHook(classfileBuffer, "swapBuffers", "()V", false);
                if (patched != null) {
                    System.err.println("[ninevoxel-overlay] hooked org.lwjgl.opengl.Display.swapBuffers");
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
     * @param passWindow   是否把第一个 long 参数（GLFW 窗口句柄）传给钩子
     * @return 修改后的字节码；未找到目标方法时返回 null
     */
    private static byte[] injectHook(byte[] original, final String methodName, final String methodDesc,
                                     final boolean passWindow) {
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
                            visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, "onGlfwSwapBuffers", "(J)V", false);
                        } else {
                            visitMethodInsn(Opcodes.INVOKESTATIC, HOOKS, "onLegacySwapBuffers", "()V", false);
                        }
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