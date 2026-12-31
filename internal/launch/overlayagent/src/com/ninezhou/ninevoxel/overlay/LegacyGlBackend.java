package com.ninezhou.ninevoxel.overlay;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;

import org.lwjgl.input.Keyboard;
import org.lwjgl.input.Mouse;
import org.lwjgl.opengl.Display;
import org.lwjgl.opengl.GL11;

/**
 * LWJGL2 / 传统固定管线渲染后端（Minecraft 1.12.2 及更早，OpenGL 2.x 兼容上下文）。
 *
 * <p>用 glPushAttrib 整组保存/恢复渲染状态，用投影矩阵切换成“左上角原点、像素坐标”的
 * 正交投影；顶点通过客户端数组（位置/纹理坐标/颜色三个独立缓冲）直接提交固定管线。</p>
 */
final class LegacyGlBackend implements OverlayBackend {

    private static final int GL_TEXTURE_2D = 0x0DE1;
    private static final int GL_TEXTURE_MIN_FILTER = 0x2801;
    private static final int GL_TEXTURE_MAG_FILTER = 0x2800;
    private static final int GL_TEXTURE_WRAP_S = 0x2802;
    private static final int GL_TEXTURE_WRAP_T = 0x2803;
    private static final int GL_LINEAR = 0x2601;
    private static final int GL_CLAMP_TO_EDGE = 0x812F;
    private static final int GL_RGBA = 0x1908;
    private static final int GL_UNSIGNED_BYTE = 0x1401;
    private static final int GL_UNPACK_ALIGNMENT = 0x0CF5;
    private static final int GL_BLEND = 0x0BE2;
    private static final int GL_DEPTH_TEST = 0x0B71;
    private static final int GL_CULL_FACE = 0x0B44;
    private static final int GL_SCISSOR_TEST = 0x0C11;
    private static final int GL_LIGHTING = 0x0B50;
    private static final int GL_FOG = 0x0B60;
    private static final int GL_ALPHA_TEST = 0x0BC0;
    private static final int GL_SRC_ALPHA = 0x0302;
    private static final int GL_ONE_MINUS_SRC_ALPHA = 0x0303;
    private static final int GL_VIEWPORT = 0x0BA2;
    private static final int GL_VERSION = 0x1F02;

    private static final int GL_KEY_LSHIFT = 42;
    private static final int GL_KEY_RSHIFT = 54;
    private static final int GL_KEY_TAB = 15;
    private static final int GL_KEY_ESCAPE = 1;

    private int texture;
    private boolean savedGrabbed;
    private String glVersion = "OpenGL";
    private String glRenderer = "未知";

    private final IntBuffer viewportScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private FloatBuffer positionBuffer;
    private FloatBuffer uvBuffer;
    private FloatBuffer colorBuffer;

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
        texture = GL11.glGenTextures();
        GL11.glBindTexture(GL_TEXTURE_2D, texture);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MIN_FILTER, GL_LINEAR);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_MAG_FILTER, GL_LINEAR);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_S, GL_CLAMP_TO_EDGE);
        GL11.glTexParameteri(GL_TEXTURE_2D, GL_TEXTURE_WRAP_T, GL_CLAMP_TO_EDGE);
        GL11.glPixelStorei(GL_UNPACK_ALIGNMENT, 1);
        GL11.glTexImage2D(GL_TEXTURE_2D, 0, GL_RGBA, atlas.texWidth, atlas.texHeight,
                0, GL_RGBA, GL_UNSIGNED_BYTE, atlas.pixels);
        GL11.glBindTexture(GL_TEXTURE_2D, 0);
    }

    @Override
    public int[] framebufferSize(long window) {
        // 优先取游戏留在 GL 里的视口尺寸：它就是帧缓冲像素尺寸。
        viewportScratch.clear();
        GL11.glGetInteger(GL_VIEWPORT, viewportScratch);
        int width = viewportScratch.get(2);
        int height = viewportScratch.get(3);
        if (width > 0 && height > 0) {
            return new int[]{width, height};
        }
        try {
            width = Display.getWidth();
            height = Display.getHeight();
            if (width > 0 && height > 0) {
                return new int[]{width, height};
            }
        } catch (Throwable ignored) {
            // Display 尚未创建时退回 null，由运行时跳过本帧。
        }
        return null;
    }

    @Override
    public boolean isKeyDown(long window, String keyToken) {
        try {
            if ("Shift".equals(keyToken)) {
                return Keyboard.isKeyDown(GL_KEY_LSHIFT) || Keyboard.isKeyDown(GL_KEY_RSHIFT);
            }
            if ("Ctrl".equals(keyToken)) {
                return Keyboard.isKeyDown(29) || Keyboard.isKeyDown(157);
            }
            if ("Alt".equals(keyToken)) {
                return Keyboard.isKeyDown(56) || Keyboard.isKeyDown(184);
            }
            int code = lwjgl2KeyCode(keyToken);
            return code >= 0 && Keyboard.isKeyDown(code);
        } catch (Throwable ignored) {
            return false;
        }
    }

    private static int lwjgl2KeyCode(String token) {
        if (token == null || token.isEmpty()) {
            return -1;
        }
        if (token.length() == 1) {
            char c = token.charAt(0);
            if (c >= 'A' && c <= 'Z') {
                return 30 + (c - 'A');
            }
            if (c >= '1' && c <= '9') {
                return 1 + (c - '1');
            }
            if (c == '0') {
                return 11;
            }
            switch (c) {
                case '-': return 12;
                case '=': return 13;
                case '[': return 26;
                case ']': return 27;
                case '\\': return 43;
                case ';': return 39;
                case '\'': return 40;
                case '`': return 41;
                case ',': return 51;
                case '.': return 52;
                case '/': return 53;
                default: return -1;
            }
        }
        if ("Tab".equals(token)) return GL_KEY_TAB;
        if ("Space".equals(token)) return 57;
        if ("Enter".equals(token)) return 28;
        if (token.length() >= 2 && token.charAt(0) == 'F') {
            try {
                int number = Integer.parseInt(token.substring(1));
                if (number >= 1 && number <= 12) {
                    return 58 + (number - 1);
                }
            } catch (NumberFormatException ignored) {
                return -1;
            }
        }
        return -1;
    }

    @Override
    public int pollKeys(long window) {
        try {
            int keys = 0;
            if (Keyboard.isKeyDown(GL_KEY_LSHIFT) || Keyboard.isKeyDown(GL_KEY_RSHIFT)) {
                keys |= BIT_SHIFT;
            }
            if (Keyboard.isKeyDown(GL_KEY_TAB)) {
                keys |= BIT_TAB;
            }
            if (Keyboard.isKeyDown(GL_KEY_ESCAPE)) {
                keys |= BIT_ESCAPE;
            }
            return keys;
        } catch (Throwable ignored) {
            // Keyboard 尚未创建（主菜单/加载阶段）时不可查询，按无按键处理。
            return 0;
        }
    }

    @Override
    public int[] pollMouse(long window, int fbWidth, int fbHeight) {
        try {
            if (!Mouse.isCreated()) {
                return null;
            }
            int winWidth = Display.getWidth();
            int winHeight = Display.getHeight();
            if (winWidth <= 0 || winHeight <= 0) {
                return null;
            }
            // LWJGL2 的 Mouse.getX/getY 是窗口坐标、原点在左下角；换算成帧缓冲像素、左上角原点。
            int rawX = Mouse.getX();
            int rawY = Mouse.getY();
            int x = (int) (rawX * (long) fbWidth / winWidth);
            int y = (int) ((1f - rawY / (float) winHeight) * fbHeight);
            int buttons = Mouse.isButtonDown(0) ? 1 : 0;
            return new int[]{x, y, buttons};
        } catch (Throwable ignored) {
            return null;
        }
    }

    @Override
    public void setInputCaptured(long window, boolean captured) {
        try {
            if (!Mouse.isCreated()) {
                return;
            }
            if (captured) {
                // 记住打开前的抓取状态：游戏中是抓取，GuiScreen 下可能本来就没抓取。
                savedGrabbed = Mouse.isGrabbed();
                if (savedGrabbed) {
                    Mouse.setGrabbed(false);
                }
            } else if (savedGrabbed) {
                savedGrabbed = false;
                if (Display.isActive()) {
                    Mouse.setGrabbed(true);
                }
            }
        } catch (Throwable ignored) {
            // 输入抓取失败不应影响覆盖层继续绘制。
        }
    }

    @Override
    public boolean requiresReinitOnWindowChange() {
        // LWJGL2 的 Display 只有一个全局窗口与上下文，不存在早期窗口切主窗口的重建。
        return false;
    }

    @Override
    public void draw(VertexBatch batch, int width, int height) {
        int vertexCount = batch.vertices;
        if (texture == 0 || vertexCount == 0) {
            return;
        }
        ensureBuffers(vertexCount);
        positionBuffer.clear();
        uvBuffer.clear();
        colorBuffer.clear();
        float[] data = batch.data;
        for (int i = 0; i < vertexCount; i++) {
            int offset = i * VertexBatch.FLOATS_PER_VERTEX;
            positionBuffer.put(data[offset]).put(data[offset + 1]);
            uvBuffer.put(data[offset + 2]).put(data[offset + 3]);
            colorBuffer.put(data[offset + 4]).put(data[offset + 5])
                    .put(data[offset + 6]).put(data[offset + 7]);
        }
        positionBuffer.flip();
        uvBuffer.flip();
        colorBuffer.flip();

        GL11.glPushAttrib(GL11.GL_ENABLE_BIT | GL11.GL_COLOR_BUFFER_BIT | GL11.GL_CURRENT_BIT
                | GL11.GL_TEXTURE_BIT | GL11.GL_TRANSFORM_BIT | GL11.GL_LIGHTING_BIT);
        GL11.glMatrixMode(GL11.GL_PROJECTION);
        GL11.glPushMatrix();
        GL11.glLoadIdentity();
        GL11.glOrtho(0, width, height, 0, -1, 1);
        GL11.glMatrixMode(GL11.GL_MODELVIEW);
        GL11.glPushMatrix();
        GL11.glLoadIdentity();
        try {
            GL11.glDisable(GL_DEPTH_TEST);
            GL11.glDisable(GL_CULL_FACE);
            GL11.glDisable(GL_SCISSOR_TEST);
            GL11.glDisable(GL_LIGHTING);
            GL11.glDisable(GL_FOG);
            GL11.glDisable(GL_ALPHA_TEST);
            GL11.glEnable(GL_BLEND);
            GL11.glBlendFunc(GL_SRC_ALPHA, GL_ONE_MINUS_SRC_ALPHA);
            GL11.glEnable(GL_TEXTURE_2D);
            GL11.glBindTexture(GL_TEXTURE_2D, texture);
            GL11.glEnableClientState(GL11.GL_VERTEX_ARRAY);
            GL11.glEnableClientState(GL11.GL_TEXTURE_COORD_ARRAY);
            GL11.glEnableClientState(GL11.GL_COLOR_ARRAY);
            GL11.glVertexPointer(2, 0, positionBuffer);
            GL11.glTexCoordPointer(2, 0, uvBuffer);
            GL11.glColorPointer(4, 0, colorBuffer);
            GL11.glDrawArrays(GL11.GL_TRIANGLES, 0, vertexCount);
        } finally {
            GL11.glDisableClientState(GL11.GL_COLOR_ARRAY);
            GL11.glDisableClientState(GL11.GL_TEXTURE_COORD_ARRAY);
            GL11.glDisableClientState(GL11.GL_VERTEX_ARRAY);
            GL11.glMatrixMode(GL11.GL_MODELVIEW);
            GL11.glPopMatrix();
            GL11.glMatrixMode(GL11.GL_PROJECTION);
            GL11.glPopMatrix();
            GL11.glPopAttrib();
        }
    }

    private void ensureBuffers(int vertexCount) {
        int positionFloats = vertexCount * 2;
        int colorFloats = vertexCount * 4;
        if (positionBuffer == null || positionBuffer.capacity() < positionFloats) {
            positionBuffer = allocateFloats(positionFloats);
            uvBuffer = allocateFloats(positionFloats);
            colorBuffer = allocateFloats(colorFloats);
        }
    }

    private static FloatBuffer allocateFloats(int count) {
        return ByteBuffer.allocateDirect(count * 4).order(ByteOrder.nativeOrder()).asFloatBuffer();
    }

    @Override
    public String gpu() {
        return glRenderer;
    }

    @Override
    public String describe() {
        return "OpenGL " + glVersion + " · LWJGL2";
    }
}