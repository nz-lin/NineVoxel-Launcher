package com.ninezhou.ninevoxel.overlay;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;

import org.lwjgl.opengl.GL11;
import org.lwjgl.opengl.GL13;
import org.lwjgl.opengl.GL15;
import org.lwjgl.opengl.GL20;
import org.lwjgl.opengl.GL30;
import org.lwjgl.opengl.GL33;

/**
 * LWJGL3 / OpenGL Core Profile 公共绘制实现：最小化着色器 + VAO/VBO 绘制覆盖层。
 *
 * <p>窗口系统相关部分（帧缓冲尺寸、按键/鼠标轮询、光标抓取）留给子类：
 * <ul>
 *   <li>{@link ModernGlBackend}：GLFW 窗口（Minecraft 1.13 到 26.2 的默认路径）；</li>
 *   <li>{@link SdlGlBackend}：SDL3 窗口（Minecraft 26.3+ 的 OpenGL 路径）。</li>
 * </ul>
 * 两个子类分开加载，避免缺少 LWJGL GLFW 的版本（26.3+ 的库清单里已无 lwjgl-glfw）
 * 在执行到公共绘制逻辑前就因类链接失败。</p>
 *
 * <p>Core Profile 不支持固定管线。顶点属性固定为 position(0)/uv(1)/color(2)，
 * 着色器内完成像素坐标到 NDC 的转换。每帧绘制前保存并恢复程序、VAO、缓冲、纹理、
 * 混合与视口等状态，避免破坏游戏渲染。</p>
 */
abstract class AbstractModernGlBackend implements OverlayBackend {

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
    private static final int GL_UNPACK_ROW_LENGTH = 0x0CF2;
    private static final int GL_UNPACK_SKIP_ROWS = 0x0CF3;
    private static final int GL_UNPACK_SKIP_PIXELS = 0x0CF4;
    private static final int GL_UNPACK_SWAP_BYTES = 0x0CF0;
    private static final int GL_UNPACK_LSB_FIRST = 0x0CF1;
    private static final int GL_SAMPLER_BINDING = 0x8919;
    private static final int GL_BLEND_EQUATION_RGB = 0x8009;
    private static final int GL_BLEND_EQUATION_ALPHA = 0x883D;
    private static final int GL_FUNC_ADD = 0x8006;
    private static final int GL_COLOR_LOGIC_OP = 0x0BF2;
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
    protected String glVersion = "OpenGL";
    protected String glRenderer = "未知";

    private final IntBuffer intScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer viewportScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();

    private ByteBuffer vertexBytes;
    private FloatBuffer vertexFloats;

    @Override
    public void init(FontAtlas atlas) {
        String version = GL11.glGetString(GL_VERSION);
        if (version != null && !version.isEmpty()) {
            glVersion = version;
        }
        String renderer = GL11.glGetString(GL11.GL_RENDERER);
        if (renderer != null && !renderer.isEmpty()) {
            glRenderer = renderer;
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
        // 上传前把像素解包状态归零并保存/恢复：Minecraft 26.3 的渲染器可能留下非零的
        // UNPACK_ROW_LENGTH / SKIP_* 等全局状态，导致 512x512 图集上传错位或失败。
        int prevUnpackAlignment = GL11.glGetInteger(GL_UNPACK_ALIGNMENT);
        int prevUnpackRowLength = GL11.glGetInteger(GL_UNPACK_ROW_LENGTH);
        int prevUnpackSkipRows = GL11.glGetInteger(GL_UNPACK_SKIP_ROWS);
        int prevUnpackSkipPixels = GL11.glGetInteger(GL_UNPACK_SKIP_PIXELS);
        boolean prevUnpackSwapBytes = GL11.glGetBoolean(GL_UNPACK_SWAP_BYTES);
        boolean prevUnpackLsbFirst = GL11.glGetBoolean(GL_UNPACK_LSB_FIRST);
        try {
            GL11.glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
            GL11.glPixelStorei(GL_UNPACK_ROW_LENGTH, 0);
            GL11.glPixelStorei(GL_UNPACK_SKIP_ROWS, 0);
            GL11.glPixelStorei(GL_UNPACK_SKIP_PIXELS, 0);
            GL11.glPixelStorei(GL_UNPACK_SWAP_BYTES, GL11.GL_FALSE);
            GL11.glPixelStorei(GL_UNPACK_LSB_FIRST, GL11.GL_FALSE);
            GL11.glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA8, atlas.texWidth, atlas.texHeight,
                    0, GL_RGBA, GL_UNSIGNED_BYTE, atlas.pixels);
        } finally {
            GL11.glPixelStorei(GL_UNPACK_ALIGNMENT, prevUnpackAlignment);
            GL11.glPixelStorei(GL_UNPACK_ROW_LENGTH, prevUnpackRowLength);
            GL11.glPixelStorei(GL_UNPACK_SKIP_ROWS, prevUnpackSkipRows);
            GL11.glPixelStorei(GL_UNPACK_SKIP_PIXELS, prevUnpackSkipPixels);
            GL11.glPixelStorei(GL_UNPACK_SWAP_BYTES, prevUnpackSwapBytes ? GL11.GL_TRUE : GL11.GL_FALSE);
            GL11.glPixelStorei(GL_UNPACK_LSB_FIRST, prevUnpackLsbFirst ? GL11.GL_TRUE : GL11.GL_FALSE);
        }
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
    public String gpu() {
        return glRenderer;
    }

    @Override
    public boolean requiresReinitOnWindowChange() {
        return true;
    }

    @Override
    public boolean resourcesValid() {
        return program != 0 && GL20.glIsProgram(program);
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
        // 采样器对象（GL_ARB_sampler_objects）会覆盖纹理对象自身的过滤/环绕参数。
        // 新版渲染器（Minecraft 26.3 起）可能在 texture unit 0 上绑定了带 mipmap 过滤的
        // 采样器；我们只上传了 level 0 的图集，若沿用该采样器纹理会不完整，
        // 采样结果固定为 (0,0,0,1)——表现为整块黑色面板、文字不可见。
        // 绘制期间临时解绑采样器，恢复时再还原。
        // GL_SAMPLER_BINDING 是按纹理单元索引的状态，用 glGetIntegeri_v 明确查询 unit 0。
        intScratch.clear();
        GL30.glGetIntegeri_v(GL_SAMPLER_BINDING, 0, intScratch);
        int prevSampler = intScratch.get(0);
        GL33.glBindSampler(0, 0);
        boolean prevBlend = GL11.glIsEnabled(GL_BLEND);
        boolean prevDepth = GL11.glIsEnabled(GL_DEPTH_TEST);
        boolean prevCull = GL11.glIsEnabled(GL_CULL_FACE);
        boolean prevScissor = GL11.glIsEnabled(GL_SCISSOR_TEST);
        boolean prevLogicOp = GL11.glIsEnabled(GL_COLOR_LOGIC_OP);
        int prevBlendEqRgb = GL11.glGetInteger(GL_BLEND_EQUATION_RGB);
        int prevBlendEqAlpha = GL11.glGetInteger(GL_BLEND_EQUATION_ALPHA);

        try {
            GL11.glViewport(0, 0, width, height);
            GL11.glDisable(GL_DEPTH_TEST);
            GL11.glDisable(GL_CULL_FACE);
            GL11.glDisable(GL_SCISSOR_TEST);
            GL11.glDisable(GL_COLOR_LOGIC_OP);
            GL11.glEnable(GL_BLEND);
            GL20.glBlendEquationSeparate(GL_FUNC_ADD, GL_FUNC_ADD);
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
            GL33.glBindSampler(0, prevSampler);
            GL13.glActiveTexture(prevActiveTexture);
            GL11.glViewport(prevViewportX, prevViewportY, prevViewportW, prevViewportH);
            setEnabled(GL_BLEND, prevBlend);
            setEnabled(GL_DEPTH_TEST, prevDepth);
            setEnabled(GL_CULL_FACE, prevCull);
            setEnabled(GL_SCISSOR_TEST, prevScissor);
            setEnabled(GL_COLOR_LOGIC_OP, prevLogicOp);
            GL20.glBlendEquationSeparate(prevBlendEqRgb, prevBlendEqAlpha);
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
}
