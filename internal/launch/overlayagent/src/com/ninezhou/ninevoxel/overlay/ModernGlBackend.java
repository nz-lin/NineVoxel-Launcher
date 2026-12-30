package com.ninezhou.ninevoxel.overlay;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.DoubleBuffer;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;

import org.lwjgl.glfw.GLFW;
import org.lwjgl.opengl.GL11;
import org.lwjgl.opengl.GL13;
import org.lwjgl.opengl.GL15;
import org.lwjgl.opengl.GL20;
import org.lwjgl.opengl.GL30;

/**
 * LWJGL3 / OpenGL Core Profile 渲染后端（Minecraft 1.13+ 到 26.3 的 OpenGL 后端）。
 *
 * <p>Core Profile 不支持固定管线，因此这里使用最小化着色器 + VAO/VBO 绘制：
 * 顶点属性固定为 position(0)/uv(1)/color(2)，着色器内完成像素坐标到 NDC 的转换。
 * 每帧绘制前保存并恢复程序、VAO、缓冲、纹理、混合与视口等状态，避免破坏游戏渲染。</p>
 */
final class ModernGlBackend implements OverlayBackend {

    private static final int GL_ARRAY_BUFFER = 0x8892;
    private static final int GL_DYNAMIC_DRAW = 0x88E8;
    private static final int GL_FLOAT = 0x1406;
    private static final int GL_TRIANGLES = 0x0004;
    private static final int GL_TEXTURE0 = 0x84C0;
    private static final int GL_TEXTURE_2D = 0x0DE1;
    private static final int GL_TEXTURE_MIN_FILTER = 0x2801;
    private static final int GL_TEXTURE_MAG_FILTER = 0x2800;
    private static final int GL_TEXTURE_WRAP_S = 0x2802;
    private static final int GL_TEXTURE_WRAP_T = 0x2803;
    private static final int GL_LINEAR = 0x2601;
    private static final int GL_CLAMP_TO_EDGE = 0x812F;
    private static final int GL_RGBA8 = 0x8058;
    private static final int GL_RGBA = 0x1908;
    private static final int GL_UNSIGNED_BYTE = 0x1401;
    private static final int GL_UNPACK_ALIGNMENT = 0x0CF5;
    private static final int GL_BLEND = 0x0BE2;
    private static final int GL_DEPTH_TEST = 0x0B71;
    private static final int GL_CULL_FACE = 0x0B44;
    private static final int GL_SCISSOR_TEST = 0x0C11;
    private static final int GL_SRC_ALPHA = 0x0302;
    private static final int GL_ONE_MINUS_SRC_ALPHA = 0x0303;
    private static final int GL_CURRENT_PROGRAM = 0x8B8D;
    private static final int GL_VERTEX_ARRAY_BINDING = 0x85B5;
    private static final int GL_ARRAY_BUFFER_BINDING = 0x8894;
    private static final int GL_ACTIVE_TEXTURE = 0x84E0;
    private static final int GL_TEXTURE_BINDING_2D = 0x8069;
    private static final int GL_VIEWPORT = 0x0BA2;
    private static final int GL_VERSION = 0x1F02;
    private static final int GL_VERTEX_SHADER = 0x8B31;
    private static final int GL_FRAGMENT_SHADER = 0x8B30;
    private static final int GL_COMPILE_STATUS = 0x8B81;
    private static final int GL_LINK_STATUS = 0x8B82;

    private static final String VERTEX_SHADER =
            "#version 150 core\n"
                    + "in vec2 aPos;\n"
                    + "in vec2 aUV;\n"
                    + "in vec4 aColor;\n"
                    + "out vec2 vUV;\n"
                    + "out vec4 vColor;\n"
                    + "uniform vec2 uViewport;\n"
                    + "void main(){\n"
                    + "    vUV = aUV;\n"
                    + "    vColor = aColor;\n"
                    + "    gl_Position = vec4(aPos.x / uViewport.x * 2.0 - 1.0,"
                    + " 1.0 - aPos.y / uViewport.y * 2.0, 0.0, 1.0);\n"
                    + "}\n";

    private static final String FRAGMENT_SHADER =
            "#version 150 core\n"
                    + "in vec2 vUV;\n"
                    + "in vec4 vColor;\n"
                    + "out vec4 fragColor;\n"
                    + "uniform sampler2D uTexture;\n"
                    + "void main(){\n"
                    + "    fragColor = texture(uTexture, vUV) * vColor;\n"
                    + "}\n";

    private int program;
    private int vao;
    private int vbo;
    private int texture;
    private int uViewport;
    private int uTexture;
    private String glVersion = "OpenGL";

    private final IntBuffer intScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer viewportScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer widthScratch =
            ByteBuffer.allocateDirect(4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer heightScratch =
            ByteBuffer.allocateDirect(4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final DoubleBuffer cursorXScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asDoubleBuffer();
    private final DoubleBuffer cursorYScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asDoubleBuffer();
    private final IntBuffer windowWidthScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer windowHeightScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asIntBuffer();
    private int savedCursorMode = -1;

    private ByteBuffer vertexBytes;
    private FloatBuffer vertexFloats;

    @Override
    public void init(FontAtlas atlas) {
        String version = GL11.glGetString(GL_VERSION);
        if (version != null && !version.isEmpty()) {
            glVersion = version;
        }

        int vertexShader = compileShader(GL_VERTEX_SHADER, VERTEX_SHADER);
        int fragmentShader = compileShader(GL_FRAGMENT_SHADER, FRAGMENT_SHADER);
        program = GL20.glCreateProgram();
        GL20.glAttachShader(program, vertexShader);
        GL20.glAttachShader(program, fragmentShader);
        GL20.glBindAttribLocation(program, 0, "aPos");
        GL20.glBindAttribLocation(program, 1, "aUV");
        GL20.glBindAttribLocation(program, 2, "aColor");
        GL20.glLinkProgram(program);
        intScratch.clear();
        GL20.glGetProgramiv(program, GL_LINK_STATUS, intScratch);
        if (intScratch.get(0) == 0) {
            throw new IllegalStateException("link failed: " + GL20.glGetProgramInfoLog(program, 2048));
        }
        GL20.glDeleteShader(vertexShader);
        GL20.glDeleteShader(fragmentShader);
        uViewport = GL20.glGetUniformLocation(program, "uViewport");
        uTexture = GL20.glGetUniformLocation(program, "uTexture");

        // VAO 记录属性布局；VBO 只在绘制时用 glBufferData 更新内容，句柄保持不变。
        vao = GL30.glGenVertexArrays();
        vbo = GL15.glGenBuffers();
        GL30.glBindVertexArray(vao);
        GL15.glBindBuffer(GL_ARRAY_BUFFER, vbo);
        int stride = VertexBatch.FLOATS_PER_VERTEX * 4;
        GL20.glVertexAttribPointer(0, 2, GL_FLOAT, false, stride, 0L);
        GL20.glVertexAttribPointer(1, 2, GL_FLOAT, false, stride, 8L);
        GL20.glVertexAttribPointer(2, 4, GL_FLOAT, false, stride, 16L);
        GL20.glEnableVertexAttribArray(0);
        GL20.glEnableVertexAttribArray(1);
        GL20.glEnableVertexAttribArray(2);
        GL30.glBindVertexArray(0);
        GL15.glBindBuffer(GL_ARRAY_BUFFER, 0);

        texture = GL11.glGenTextures();
        GL11.glBindTexture(GL_TEXTURE_2D, texture);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
        GL11.glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
        GL11.glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, atlas.texWidth, atlas.texHeight,
                0, GL_RGBA, GL_UNSIGNED_BYTE, atlas.pixels);
        GL11.glBindTexture(GL_TEXTURE_2D, 0);
    }

    private int compileShader(int type, String source) {
        int shader = GL20.glCreateShader(type);
        GL20.glShaderSource(shader, new CharSequence[]{source});
        GL20.glCompileShader(shader);
        intScratch.clear();
        GL20.glGetShaderiv(shader, GL_COMPILE_STATUS, intScratch);
        if (intScratch.get(0) == 0) {
            throw new IllegalStateException("shader compile failed: " + GL20.glGetShaderInfoLog(shader, 2048));
        }
        return shader;
    }

    @Override
    public int[] framebufferSize(long window) {
        widthScratch.clear();
        heightScratch.clear();
        GLFW.glfwGetFramebufferSize(window, widthScratch, heightScratch);
        return new int[]{widthScratch.get(0), heightScratch.get(0)};
    }

    @Override
    public int pollKeys(long window) {
        int keys = 0;
        if (GLFW.glfwGetKey(window, GLFW.GLFW_KEY_LEFT_SHIFT) != 0
                || GLFW.glfwGetKey(window, GLFW.GLFW_KEY_RIGHT_SHIFT) != 0) {
            keys |= BIT_SHIFT;
        }
        if (GLFW.glfwGetKey(window, GLFW.GLFW_KEY_TAB) != 0) {
            keys |= BIT_TAB;
        }
        if (GLFW.glfwGetKey(window, GLFW.GLFW_KEY_ESCAPE) != 0) {
            keys |= BIT_ESCAPE;
        }
        return keys;
    }

    @Override
    public int[] pollMouse(long window, int fbWidth, int fbHeight) {
        try {
            cursorXScratch.clear();
            cursorYScratch.clear();
            GLFW.glfwGetCursorPos(window, cursorXScratch, cursorYScratch);
            windowWidthScratch.clear();
            windowHeightScratch.clear();
            GLFW.glfwGetWindowSize(window, windowWidthScratch, windowHeightScratch);
            int winWidth = windowWidthScratch.get(0);
            int winHeight = windowHeightScratch.get(0);
            if (winWidth <= 0 || winHeight <= 0) {
                return null;
            }
            double cursorX = cursorXScratch.get(0);
            double cursorY = cursorYScratch.get(0);
            int x = (int) (cursorX * fbWidth / winWidth);
            int y = (int) (cursorY * fbHeight / winHeight);
            int buttons = GLFW.glfwGetMouseButton(window, GLFW.GLFW_MOUSE_BUTTON_LEFT) == GLFW.GLFW_PRESS ? 1 : 0;
            return new int[]{x, y, buttons};
        } catch (Throwable ignored) {
            return null;
        }
    }

    @Override
    public void setInputCaptured(long window, boolean captured) {
        try {
            if (captured) {
                savedCursorMode = GLFW.glfwGetInputMode(window, GLFW.GLFW_CURSOR);
                GLFW.glfwSetInputMode(window, GLFW.GLFW_CURSOR, GLFW.GLFW_CURSOR_NORMAL);
            } else if (savedCursorMode >= 0) {
                GLFW.glfwSetInputMode(window, GLFW.GLFW_CURSOR, savedCursorMode);
                savedCursorMode = -1;
            }
        } catch (Throwable ignored) {
            // 光标模式切换失败不影响覆盖层绘制。
        }
    }

    @Override
    public void draw(VertexBatch batch, int width, int height) {
        if (program == 0 || batch.vertices == 0) {
            return;
        }
        ensureVertexBuffer(batch.floats);
        vertexFloats.clear();
        vertexFloats.put(batch.data, 0, batch.floats);
        vertexFloats.flip();

        viewportScratch.clear();
        GL11.glGetIntegerv(GL_VIEWPORT, viewportScratch);
        int prevViewportX = viewportScratch.get(0);
        int prevViewportY = viewportScratch.get(1);
        int prevViewportW = viewportScratch.get(2);
        int prevViewportH = viewportScratch.get(3);
        int prevProgram = GL11.glGetInteger(GL_CURRENT_PROGRAM);
        int prevVao = GL11.glGetInteger(GL_VERTEX_ARRAY_BINDING);
        int prevArrayBuffer = GL11.glGetInteger(GL_ARRAY_BUFFER_BINDING);
        int prevActiveTexture = GL11.glGetInteger(GL_ACTIVE_TEXTURE);
        GL13.glActiveTexture(GL_TEXTURE0);
        int prevTexture = GL11.glGetInteger(GL_TEXTURE_BINDING_2D);
        boolean prevBlend = GL11.glIsEnabled(GL_BLEND);
        boolean prevDepth = GL11.glIsEnabled(GL_DEPTH_TEST);
        boolean prevCull = GL11.glIsEnabled(GL_CULL_FACE);
        boolean prevScissor = GL11.glIsEnabled(GL_SCISSOR_TEST);

        try {
            GL11.glViewport(0, 0, width, height);
            GL11.glDisable(GL_DEPTH_TEST);
            GL11.glDisable(GL_CULL_FACE);
            GL11.glDisable(GL_SCISSOR_TEST);
            GL11.glEnable(GL_BLEND);
            GL11.glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA);

            GL20.glUseProgram(program);
            GL13.glActiveTexture(GL_TEXTURE0);
            GL11.glBindTexture(GL_TEXTURE_2D, texture);
            GL20.glUniform1i(uTexture, 0);
            GL20.glUniform2f(uViewport, (float) width, (float) height);
            GL30.glBindVertexArray(vao);
            GL15.glBindBuffer(GL_ARRAY_BUFFER, vbo);
            GL15.glBufferData(GL_ARRAY_BUFFER, vertexFloats, GL_DYNAMIC_DRAW);
            GL11.glDrawArrays(GL_TRIANGLES, 0, batch.vertices);
        } finally {
            GL30.glBindVertexArray(prevVao);
            GL15.glBindBuffer(GL_ARRAY_BUFFER, prevArrayBuffer);
            GL20.glUseProgram(prevProgram);
            GL11.glBindTexture(GL_TEXTURE_2D, prevTexture);
            GL13.glActiveTexture(prevActiveTexture);
            GL11.glViewport(prevViewportX, prevViewportY, prevViewportW, prevViewportH);
            setEnabled(GL_BLEND, prevBlend);
            setEnabled(GL_DEPTH_TEST, prevDepth);
            setEnabled(GL_CULL_FACE, prevCull);
            setEnabled(GL_SCISSOR_TEST, prevScissor);
        }
    }

    private static void setEnabled(int capability, boolean enabled) {
        if (enabled) {
            GL11.glEnable(capability);
        } else {
            GL11.glDisable(capability);
        }
    }

    private void ensureVertexBuffer(int floatCount) {
        int neededBytes = floatCount * 4;
        if (vertexBytes != null && vertexBytes.capacity() >= neededBytes) {
            return;
        }
        int capacity = 4096;
        while (capacity < neededBytes) {
            capacity *= 2;
        }
        vertexBytes = ByteBuffer.allocateDirect(capacity).order(ByteOrder.nativeOrder());
        vertexFloats = vertexBytes.asFloatBuffer();
    }

    @Override
    public String describe() {
        return "OpenGL " + glVersion + " · LWJGL3";
    }
}