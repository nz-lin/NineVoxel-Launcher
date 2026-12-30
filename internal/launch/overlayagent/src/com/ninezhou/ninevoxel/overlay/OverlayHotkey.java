package com.ninezhou.ninevoxel.overlay;

import java.util.ArrayList;
import java.util.List;

/**
 * 覆盖层快捷键解析与匹配。
 *
 * <p>格式与启动器设置页、Go 侧 {@code settings.IsValidOverlayHotkey} 保持一致：
 * 修饰键按 Ctrl、Alt、Shift 的顺序排列（可省略但至少一个），最后是主键，
 * 例如 {@code Shift+Tab}、{@code Ctrl+Alt+O}。主键 token 与前端 KeyboardEvent.code
 * 映射结果一致；各窗口后端负责把 token 映射成自己的键码。</p>
 */
final class OverlayHotkey {

    /** 默认快捷键，与启动器设置默认值一致。 */
    static final String DEFAULT = "Shift+Tab";

    private final boolean ctrl;
    private final boolean alt;
    private final boolean shift;
    private final String keyToken;
    private final String label;

    private OverlayHotkey(boolean ctrl, boolean alt, boolean shift, String keyToken) {
        this.ctrl = ctrl;
        this.alt = alt;
        this.shift = shift;
        this.keyToken = keyToken;
        List<String> parts = new ArrayList<String>(4);
        if (ctrl) {
            parts.add("Ctrl");
        }
        if (alt) {
            parts.add("Alt");
        }
        if (shift) {
            parts.add("Shift");
        }
        parts.add(keyToken);
        StringBuilder builder = new StringBuilder();
        for (int i = 0; i < parts.size(); i++) {
            if (i > 0) {
                builder.append('+');
            }
            builder.append(parts.get(i));
        }
        this.label = builder.toString();
    }

    /**
     * 解析快捷键字符串；非法时返回 null，由调用方回退到默认值。
     */
    static OverlayHotkey parse(String text) {
        if (text == null) {
            return null;
        }
        text = text.trim();
        if (text.isEmpty()) {
            return null;
        }
        String[] parts = text.split("\\+", -1);
        if (parts.length < 2) {
            return null;
        }
        boolean ctrl = false;
        boolean alt = false;
        boolean shift = false;
        int stage = 0;
        for (int i = 0; i < parts.length - 1; i++) {
            String mod = parts[i];
            if ("Ctrl".equals(mod)) {
                if (stage != 0) {
                    return null;
                }
                ctrl = true;
                stage = 1;
            } else if ("Alt".equals(mod)) {
                if (stage > 1) {
                    return null;
                }
                alt = true;
                stage = 2;
            } else if ("Shift".equals(mod)) {
                if (stage > 2) {
                    return null;
                }
                shift = true;
                stage = 3;
            } else {
                return null;
            }
        }
        String token = parts[parts.length - 1];
        if (!isValidKeyToken(token)) {
            return null;
        }
        return new OverlayHotkey(ctrl, alt, shift, token);
    }

    static boolean isValidKeyToken(String token) {
        if (token == null || token.isEmpty()) {
            return false;
        }
        if (token.length() == 1) {
            char c = token.charAt(0);
            return (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
                    || "`-=[];',./\\".indexOf(c) >= 0;
        }
        if ("Tab".equals(token) || "Space".equals(token) || "Enter".equals(token)) {
            return true;
        }
        if (token.length() == 2 && token.charAt(0) == 'F') {
            char n = token.charAt(1);
            return n >= '1' && n <= '9';
        }
        if (token.length() == 3 && token.startsWith("F1")) {
            char n = token.charAt(2);
            return n >= '0' && n <= '2';
        }
        return false;
    }

    /**
     * 当前帧是否精确匹配该快捷键组合（要求修饰键状态完全一致）。
     */
    boolean matches(OverlayBackend backend, long window) {
        if (backend == null) {
            return false;
        }
        boolean currentShift = backend.isKeyDown(window, "Shift");
        boolean currentCtrl = backend.isKeyDown(window, "Ctrl");
        boolean currentAlt = backend.isKeyDown(window, "Alt");
        if (currentShift != shift || currentCtrl != ctrl || currentAlt != alt) {
            return false;
        }
        return backend.isKeyDown(window, keyToken);
    }

    /** 规范化的快捷键展示文本，如 Ctrl+Shift+O。 */
    String label() {
        return label;
    }
}
