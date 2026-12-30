package com.ninezhou.ninevoxel.overlay;

import org.lwjgl.sdl.SDL_Event;
import org.lwjgl.sdl.SDLEvents;

/**
 * Minecraft 26.3+（SDL3 窗口后端）的输入事件过滤钩子。
 *
 * <p>26.3 的输入不再经过 GLFW 回调，而是由 {@code SDLEventHandler.pollEvents()} 每帧调用
 * {@code SDLEvents.SDL_PollEvent(SDL_Event)} 取出事件，再分发到键盘/鼠标处理器。
 * 转换器把这一处调用重定向到本类：覆盖层打开时，把键盘、文本、鼠标移动、按键、滚轮事件
 * 直接丢弃（仍由 SDL 更新其内部按键状态，供覆盖层自己轮询），只把窗口焦点/尺寸/关闭等
 * 非输入事件交还给游戏，从而阻止点击与按键穿透。覆盖层关闭后恢复原样。</p>
 *
 * <p>注意：本类由转换器在 SDLEventHandler 首次执行时加载；老版本 Minecraft 没有
 * {@code org.lwjgl.sdl.*}，不能在任何共享路径上提前引用本类。</p>
 */
public final class SdlInputFilter {

    private SdlInputFilter() {
    }

    /**
     * 替代 {@code SDLEvents.SDL_PollEvent(SDL_Event)} 的轮询入口。
     */
    public static boolean pollEvent(SDL_Event event) {
        boolean captured;
        try {
            captured = OverlayRuntime.isInputCaptured();
        } catch (Throwable ignored) {
            captured = false;
        }
        if (!captured) {
            return SDLEvents.SDL_PollEvent(event);
        }
        try {
            // 捕获期间一次排空所有输入事件，避免关闭覆盖层后一次性灌回游戏。
            while (SDLEvents.SDL_PollEvent(event)) {
                int type = event.type();
                if (!isBlockedInputEvent(type)) {
                    return true;
                }
            }
            return false;
        } catch (Throwable ignored) {
            return false;
        }
    }

    /**
     * 判断 SDL 事件是否属于需要屏蔽的游戏输入事件。
     *
     * <p>数值直接对应 SDL3 的 SDL_EventType 枚举值，避免依赖 LWJGL 常量类是否重定位：
     * 768–772 为键盘/文本输入与键位映射变化，1024–1027 为鼠标移动/按下/抬起/滚轮。</p>
     */
    private static boolean isBlockedInputEvent(int type) {
        return (type >= 768 && type <= 772) || (type >= 1024 && type <= 1027);
    }
}
