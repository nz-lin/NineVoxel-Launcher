package com.ninezhou.ninevoxel.overlay;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.InputStream;
import java.io.OutputStream;
import java.net.URLDecoder;
import java.nio.file.AtomicMoveNotSupportedException;
import java.nio.file.Files;
import java.nio.file.StandardCopyOption;
import java.util.Properties;

/**
 * 覆盖层设置的持久化：把「覆盖设置」页里的 HUD 开关、位置、字段、面板透明度与界面缩放
 * 保存到启动器数据目录下的 overlay-settings.properties，下次启动游戏时自动恢复。
 *
 * <p>文件路径由启动器通过 {@code -Dninevoxel.overlay.config} 传入（URL 编码）；
 * 未传入时退回到用户主目录下的 {@code .ninevoxel-launcher/overlay-settings.properties}。
 * 加载与保存失败都只记录有限次数日志，绝不影响游戏与覆盖层本身。</p>
 */
final class OverlayConfig {

    /** 所有可持久化的界面偏好；默认值与 OverlayRuntime 的默认行为一致。 */
    boolean hudEnabled = true;
    int hudPos = OverlayUi.HUD_POS_TOP_LEFT;
    int hudItemMask = OverlayUi.HUD_ITEM_FRAMETIME | OverlayUi.HUD_ITEM_MEMORY;
    boolean infoHudEnabled = true;
    int infoHudPos = OverlayUi.HUD_POS_BOTTOM_LEFT;
    int infoHudItemMask = OverlayUi.INFO_ITEM_COORDS
            | OverlayUi.INFO_ITEM_DIMENSION | OverlayUi.INFO_ITEM_FACING;
    int panelAlpha = 92;
    int uiScaleIndex = 1;

    private static final String FILE_NAME = "overlay-settings.properties";
    private static boolean saveFailureLogged;

    OverlayConfig() {
    }

    /** 从磁盘读取设置；文件不存在或损坏时返回默认值。 */
    static OverlayConfig load() {
        OverlayConfig config = new OverlayConfig();
        File file = resolveFile();
        if (file == null || !file.isFile()) {
            return config;
        }
        Properties props = new Properties();
        InputStream in = null;
        try {
            in = new FileInputStream(file);
            props.load(in);
        } catch (Throwable ignored) {
            return config;
        } finally {
            closeQuietly(in);
        }
        config.hudEnabled = readBool(props, "hud.enabled", config.hudEnabled);
        config.hudPos = clamp(readInt(props, "hud.pos", config.hudPos),
                OverlayUi.HUD_POS_TOP_LEFT, OverlayUi.HUD_POS_BOTTOM_RIGHT);
        config.hudItemMask = readInt(props, "hud.items", config.hudItemMask) & 0x0F;
        config.infoHudEnabled = readBool(props, "infoHud.enabled", config.infoHudEnabled);
        config.infoHudPos = clamp(readInt(props, "infoHud.pos", config.infoHudPos),
                OverlayUi.HUD_POS_TOP_LEFT, OverlayUi.HUD_POS_BOTTOM_RIGHT);
        config.infoHudItemMask = readInt(props, "infoHud.items", config.infoHudItemMask) & 0x0F;
        config.panelAlpha = clamp(readInt(props, "panel.alpha", config.panelAlpha),
                OverlayUi.ALPHA_MIN, OverlayUi.ALPHA_MAX);
        config.uiScaleIndex = clamp(readInt(props, "ui.scaleIndex", config.uiScaleIndex),
                0, OverlayUi.UI_SCALE_VALUES.length - 1);
        return config;
    }

    /** 原子写入设置文件；目录不存在时自动创建。 */
    static void save(OverlayConfig config) {
        File file = resolveFile();
        if (file == null) {
            return;
        }
        try {
            File parent = file.getParentFile();
            if (parent != null && !parent.isDirectory() && !parent.mkdirs() && !parent.isDirectory()) {
                logSaveFailure(file, null);
                return;
            }
            Properties props = new Properties();
            props.setProperty("hud.enabled", String.valueOf(config.hudEnabled));
            props.setProperty("hud.pos", String.valueOf(config.hudPos));
            props.setProperty("hud.items", String.valueOf(config.hudItemMask));
            props.setProperty("infoHud.enabled", String.valueOf(config.infoHudEnabled));
            props.setProperty("infoHud.pos", String.valueOf(config.infoHudPos));
            props.setProperty("infoHud.items", String.valueOf(config.infoHudItemMask));
            props.setProperty("panel.alpha", String.valueOf(config.panelAlpha));
            props.setProperty("ui.scaleIndex", String.valueOf(config.uiScaleIndex));

            File temp = new File(parent, FILE_NAME + ".tmp");
            OutputStream out = null;
            try {
                out = new FileOutputStream(temp);
                props.store(out, "NineVoxel overlay settings");
                out.flush();
            } finally {
                closeQuietly(out);
            }
            try {
                Files.move(temp.toPath(), file.toPath(),
                        StandardCopyOption.REPLACE_EXISTING, StandardCopyOption.ATOMIC_MOVE);
            } catch (AtomicMoveNotSupportedException ignored) {
                Files.move(temp.toPath(), file.toPath(), StandardCopyOption.REPLACE_EXISTING);
            }
        } catch (Throwable error) {
            logSaveFailure(file, error);
        }
    }

    private static File resolveFile() {
        String raw = null;
        try {
            raw = System.getProperty("ninevoxel.overlay.config");
        } catch (Throwable ignored) {
            // 属性不可读时走默认目录。
        }
        if (raw != null && !raw.trim().isEmpty()) {
            String trimmed = raw.trim();
            String decoded;
            try {
                decoded = URLDecoder.decode(trimmed, "UTF-8");
            } catch (Throwable ignored) {
                decoded = trimmed;
            }
            return new File(decoded);
        }
        String home = null;
        try {
            home = System.getProperty("user.home");
        } catch (Throwable ignored) {
            // 下面兜底。
        }
        if (home == null || home.trim().isEmpty()) {
            return null;
        }
        return new File(new File(home.trim(), ".ninevoxel-launcher"), FILE_NAME);
    }

    private static boolean readBool(Properties props, String key, boolean fallback) {
        String value = props.getProperty(key);
        if (value == null) {
            return fallback;
        }
        String trimmed = value.trim();
        if ("true".equalsIgnoreCase(trimmed)) {
            return true;
        }
        if ("false".equalsIgnoreCase(trimmed)) {
            return false;
        }
        return fallback;
    }

    private static int readInt(Properties props, String key, int fallback) {
        String value = props.getProperty(key);
        if (value == null) {
            return fallback;
        }
        try {
            return Integer.parseInt(value.trim());
        } catch (Throwable ignored) {
            return fallback;
        }
    }

    private static int clamp(int value, int min, int max) {
        if (value < min) {
            return min;
        }
        if (value > max) {
            return max;
        }
        return value;
    }

    private static void closeQuietly(java.io.Closeable closeable) {
        if (closeable == null) {
            return;
        }
        try {
            closeable.close();
        } catch (Throwable ignored) {
            // 忽略关闭失败。
        }
    }

    private static void logSaveFailure(File file, Throwable error) {
        if (saveFailureLogged) {
            return;
        }
        saveFailureLogged = true;
        System.err.println("[ninevoxel-overlay] failed to save settings to " + file + ": " + error);
    }
}
