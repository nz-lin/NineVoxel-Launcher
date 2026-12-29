package com.ninezhou.ninevoxel;

import java.awt.Dimension;
import java.awt.EventQueue;
import java.awt.Frame;
import java.awt.Insets;
import java.util.Locale;

/**
 * 为忽略 --width/--height、但必须保留 LaunchWrapper/FML 启动链的旧版加载器
 * 调整 AWT 游戏窗口的客户区尺寸（例如 Forge 1.5.2）。
 *
 * <p>游戏入口会创建固定 854×480 的窗口；修改窗口后，Minecraft 的绘制循环会
 * 读取 Canvas 的新尺寸并重新设置 DisplayMode，因此无需改动游戏类或 options.txt。
 * 只调整标题包含 Minecraft 的可见 Frame，并在独立守护线程上观察，避免阻塞
 * 实际游戏主类的调用。</p>
 */
final class LegacyWindowResizer {
    private static final long WATCH_MILLIS = 60000L;
    private static final String TITLE_KEYWORD = "minecraft";

    private LegacyWindowResizer() {
    }

    static void start(final int width, final int height, final boolean maximized) {
        if (width <= 0 || height <= 0) {
            return;
        }
        Thread watcher = new Thread(new Runnable() {
            @Override
            public void run() {
                watch(width, height, maximized);
            }
        }, "ninevoxel-legacy-window-resizer");
        watcher.setDaemon(true);
        watcher.start();
    }

    private static void watch(int width, int height, boolean maximized) {
        long deadline = System.currentTimeMillis() + WATCH_MILLIS;
        while (System.currentTimeMillis() < deadline) {
            boolean requested = false;
            Frame[] frames = Frame.getFrames();
            for (int index = 0; index < frames.length; index++) {
                final Frame frame = frames[index];
                if (!frame.isDisplayable() || !frame.isVisible()) {
                    continue;
                }
                String title = frame.getTitle();
                if (title == null || !title.toLowerCase(Locale.ROOT).contains(TITLE_KEYWORD)) {
                    continue;
                }
                if (maximized) {
                    if ((frame.getExtendedState() & Frame.MAXIMIZED_BOTH) != Frame.MAXIMIZED_BOTH) {
                        EventQueue.invokeLater(new Runnable() {
                            @Override
                            public void run() {
                                frame.setExtendedState(frame.getExtendedState() | Frame.MAXIMIZED_BOTH);
                            }
                        });
                        requested = true;
                    }
                    continue;
                }
                Dimension content = contentArea(frame);
                if (content.width == width && content.height == height) {
                    continue;
                }
                if (content.width <= 0 || content.height <= 0) {
                    continue;
                }
                final int deltaWidth = width - content.width;
                final int deltaHeight = height - content.height;
                EventQueue.invokeLater(new Runnable() {
                    @Override
                    public void run() {
                        frame.setSize(frame.getWidth() + deltaWidth, frame.getHeight() + deltaHeight);
                        frame.validate();
                    }
                });
                requested = true;
            }
            try {
                Thread.sleep(requested ? 200L : 100L);
            } catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
                return;
            }
        }
    }

    private static Dimension contentArea(Frame frame) {
        Insets insets = frame.getInsets();
        return new Dimension(
                frame.getWidth() - insets.left - insets.right,
                frame.getHeight() - insets.top - insets.bottom);
    }
}
