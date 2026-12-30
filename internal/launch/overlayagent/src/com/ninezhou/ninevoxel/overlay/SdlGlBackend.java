package com.ninezhou.ninevoxel.overlay;

import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;

import org.lwjgl.sdl.SDLKeyboard;
import org.lwjgl.sdl.SDLMouse;
import org.lwjgl.sdl.SDLScancode;
import org.lwjgl.sdl.SDLVideo;

/**
 * LWJGL3 / SDL3 渲染后端（Minecraft 26.3+ 的 OpenGL 呈现路径）。
 *
 * <p>Minecraft 26.3 起窗口创建与呈现从 GLFW 换成 SDL3（LWJGL 的 org.lwjgl.sdl.* 绑定），
 * 版本库清单里已不再包含 lwjgl-glfw；呈现点为 {@code SDLVideo.SDL_GL_SwapWindow(long)}。
 * 因此窗口尺寸、按键/鼠标轮询与光标抓取都必须走 SDL，不能引用 GLFW 的类。</p>
 *
 * <p>绘制部分由 {@link AbstractModernGlBackend} 提供。</p>
 */
final class SdlGlBackend extends AbstractModernGlBackend {

    private final IntBuffer widthScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer heightScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final FloatBuffer cursorXScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asFloatBuffer();
    private final FloatBuffer cursorYScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asFloatBuffer();
    private final IntBuffer windowWidthScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer windowHeightScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private boolean savedRelativeMouseMode;
    private boolean cursorModeSaved;

    @Override
    public int[] framebufferSize(long window) {
        widthScratch.clear();
        heightScratch.clear();
        if (!SDLVideo.SDL_GetWindowSizeInPixels(window, widthScratch, heightScratch)) {
            return null;
        }
        return new int[]{widthScratch.get(0), heightScratch.get(0)};
    }

    @Override
    public int pollKeys(long window) {
        // SDL 返回按 scancode 索引的 512 字节按键状态数组，与窗口句柄无关（全局键盘状态）。
        ByteBuffer state = SDLKeyboard.SDL_GetKeyboardState();
        if (state == null) {
            return 0;
        }
        int keys = 0;
        if (pressed(state, SDLScancode.SDL_SCANCODE_LSHIFT)
                || pressed(state, SDLScancode.SDL_SCANCODE_RSHIFT)) {
            keys |= BIT_SHIFT;
        }
        if (pressed(state, SDLScancode.SDL_SCANCODE_TAB)) {
            keys |= BIT_TAB;
        }
        if (pressed(state, SDLScancode.SDL_SCANCODE_ESCAPE)) {
            keys |= BIT_ESCAPE;
        }
        return keys;
    }

    private static boolean pressed(ByteBuffer state, int scancode) {
        return scancode >= 0 && scancode < state.limit() && state.get(scancode) != 0;
    }

    @Override
    public boolean isKeyDown(long window, String keyToken) {
        ByteBuffer state = SDLKeyboard.SDL_GetKeyboardState();
        if (state == null) {
            return false;
        }
        if ("Shift".equals(keyToken)) {
            return pressed(state, 225) || pressed(state, 229);
        }
        if ("Ctrl".equals(keyToken)) {
            return pressed(state, 224) || pressed(state, 228);
        }
        if ("Alt".equals(keyToken)) {
            return pressed(state, 226) || pressed(state, 230);
        }
        int scancode = sdlScancode(keyToken);
        return scancode >= 0 && pressed(state, scancode);
    }

    /** SDL3 标准 scancode（不依赖常量名，直接使用 USB HID 规范值）。 */
    private static int sdlScancode(String token) {
        if (token == null || token.isEmpty()) {
            return -1;
        }
        if (token.length() == 1) {
            char c = token.charAt(0);
            if (c >= 'A' && c <= 'Z') {
                return 4 + (c - 'A');
            }
            if (c >= '1' && c <= '9') {
                return 30 + (c - '1');
            }
            if (c == '0') {
                return 39;
            }
            switch (c) {
                case '-': return 45;
                case '=': return 46;
                case '[': return 47;
                case ']': return 48;
                case '\\': return 49;
                case ';': return 51;
                case '\'': return 52;
                case '`': return 53;
                case ',': return 54;
                case '.': return 55;
                case '/': return 56;
                default: return -1;
            }
        }
        if ("Enter".equals(token)) return 40;
        if ("Tab".equals(token)) return 43;
        if ("Space".equals(token)) return 44;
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
    public int[] pollMouse(long window, int fbWidth, int fbHeight) {
        try {
            cursorXScratch.clear();
            cursorYScratch.clear();
            int buttons = SDLMouse.SDL_GetMouseState(cursorXScratch, cursorYScratch);
            windowWidthScratch.clear();
            windowHeightScratch.clear();
            if (!SDLVideo.SDL_GetWindowSize(window, windowWidthScratch, windowHeightScratch)) {
                return null;
            }
            int winWidth = windowWidthScratch.get(0);
            int winHeight = windowHeightScratch.get(0);
            if (winWidth <= 0 || winHeight <= 0) {
                return null;
            }
            // SDL 坐标为逻辑窗口坐标（点），除以窗口尺寸再换算到帧缓冲像素坐标。
            float cursorX = cursorXScratch.get(0);
            float cursorY = cursorYScratch.get(0);
            int x = (int) (cursorX * fbWidth / winWidth);
            int y = (int) (cursorY * fbHeight / winHeight);
            int left = (buttons & SDLMouse.SDL_BUTTON_LMASK) != 0 ? 1 : 0;
            return new int[]{x, y, left};
        } catch (Throwable ignored) {
            return null;
        }
    }

    @Override
    public void setInputCaptured(long window, boolean captured) {
        try {
            if (captured) {
                if (window == 0L || cursorModeSaved) {
                    return;
                }
                // 游戏中 SDL 处于相对鼠标模式（光标隐藏并锁定）；打开覆盖层时解除相对模式并
                // 确保系统光标可见，关闭时恢复进入前的相对模式。
                savedRelativeMouseMode = SDLMouse.SDL_GetWindowRelativeMouseMode(window);
                cursorModeSaved = true;
                SDLMouse.SDL_SetWindowRelativeMouseMode(window, false);
                SDLMouse.SDL_ShowCursor();
            } else if (cursorModeSaved) {
                SDLMouse.SDL_SetWindowRelativeMouseMode(window, savedRelativeMouseMode);
                cursorModeSaved = false;
            }
        } catch (Throwable ignored) {
            // 光标模式切换失败不影响覆盖层绘制。
        }
    }

    @Override
    public String describe() {
        return "OpenGL " + glVersion + " · LWJGL3/SDL";
    }
}
