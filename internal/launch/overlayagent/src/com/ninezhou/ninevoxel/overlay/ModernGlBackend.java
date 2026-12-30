package com.ninezhou.ninevoxel.overlay;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.DoubleBuffer;
import java.nio.IntBuffer;

import org.lwjgl.glfw.GLFW;

/**
 * LWJGL3 / OpenGL Core Profile 渲染后端（Minecraft 1.13 到 26.2 走 GLFW 窗口的默认路径）。
 *
 * <p>绘制部分由 {@link AbstractModernGlBackend} 提供；这里只负责 GLFW 的窗口尺寸、
 * 按键/鼠标轮询与光标模式切换。</p>
 */
final class ModernGlBackend extends AbstractModernGlBackend {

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
    public boolean isKeyDown(long window, String keyToken) {
        if ("Shift".equals(keyToken)) {
            return GLFW.glfwGetKey(window, GLFW.GLFW_KEY_LEFT_SHIFT) != 0
                    || GLFW.glfwGetKey(window, GLFW.GLFW_KEY_RIGHT_SHIFT) != 0;
        }
        if ("Ctrl".equals(keyToken)) {
            return GLFW.glfwGetKey(window, GLFW.GLFW_KEY_LEFT_CONTROL) != 0
                    || GLFW.glfwGetKey(window, GLFW.GLFW_KEY_RIGHT_CONTROL) != 0;
        }
        if ("Alt".equals(keyToken)) {
            return GLFW.glfwGetKey(window, GLFW.GLFW_KEY_LEFT_ALT) != 0
                    || GLFW.glfwGetKey(window, GLFW.GLFW_KEY_RIGHT_ALT) != 0;
        }
        int code = glfwKeyCode(keyToken);
        return code >= 0 && GLFW.glfwGetKey(window, code) != 0;
    }

    private static int glfwKeyCode(String token) {
        if (token == null || token.isEmpty()) {
            return -1;
        }
        if (token.length() == 1) {
            char c = token.charAt(0);
            if ((c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
                return (int) c;
            }
            switch (c) {
                case '`': return GLFW.GLFW_KEY_GRAVE_ACCENT;
                case '-': return GLFW.GLFW_KEY_MINUS;
                case '=': return GLFW.GLFW_KEY_EQUAL;
                case '[': return GLFW.GLFW_KEY_LEFT_BRACKET;
                case ']': return GLFW.GLFW_KEY_RIGHT_BRACKET;
                case ';': return GLFW.GLFW_KEY_SEMICOLON;
                case '\'': return GLFW.GLFW_KEY_APOSTROPHE;
                case ',': return GLFW.GLFW_KEY_COMMA;
                case '.': return GLFW.GLFW_KEY_PERIOD;
                case '/': return GLFW.GLFW_KEY_SLASH;
                case '\\': return GLFW.GLFW_KEY_BACKSLASH;
                default: return -1;
            }
        }
        if ("Tab".equals(token)) return GLFW.GLFW_KEY_TAB;
        if ("Space".equals(token)) return GLFW.GLFW_KEY_SPACE;
        if ("Enter".equals(token)) return GLFW.GLFW_KEY_ENTER;
        if (token.length() >= 2 && token.charAt(0) == 'F') {
            try {
                int number = Integer.parseInt(token.substring(1));
                if (number >= 1 && number <= 12) {
                    return GLFW.GLFW_KEY_F1 + (number - 1);
                }
            } catch (NumberFormatException ignored) {
                return -1;
            }
        }
        return -1;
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
    public String describe() {
        return "OpenGL " + glVersion + " · LWJGL3/GLFW";
    }
}
