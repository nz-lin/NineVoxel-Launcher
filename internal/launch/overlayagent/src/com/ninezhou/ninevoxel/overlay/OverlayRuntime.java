package com.ninezhou.ninevoxel.overlay;

/**
 * 覆盖层运行时：每帧由 LWJGL 呈现钩子驱动，负责热键切换、输入抓取、鼠标交互、
 * FPS/运行时长统计与绘制编排。
 *
 * <p>线程模型：所有调用都发生在游戏渲染线程上（呈现点本身就在该线程），GL 资源
 * 因此天然与游戏共享同一上下文，不需要额外的线程同步。</p>
 *
 * <p>失败策略：任何异常都只在本地计数并打印有限次数日志，连续失败超过阈值后整个
 * 覆盖层自禁用并释放输入抓取，保证绝不影响游戏正常运行。</p>
 */
final class OverlayRuntime {

    /** 就绪提示条展示时长（纳秒）。 */
    private static final long TOAST_NANOS = 6000L * 1000000L;

    /** 连续失败多少次后自禁用。 */
    private static final int MAX_FAILURES = 6;

    private static final String MODERN_BACKEND = "com.ninezhou.ninevoxel.overlay.ModernGlBackend";
    private static final String LEGACY_BACKEND = "com.ninezhou.ninevoxel.overlay.LegacyGlBackend";

    private static OverlayBackend backend;
    private static boolean legacyMode;
    private static boolean backendReady;
    private static boolean disabled;
    private static int failures;

    private static FontAtlas atlas;
    private static final VertexBatch batch = new VertexBatch();

    private static boolean visible;
    private static boolean previousTabDown;
    private static long currentWindow;

    /** 是否已通知后端抓取输入；由 LWJGL 输入过滤钩子读取。 */
    private static boolean inputCaptured;

    /** 当前左侧导航选中的页签（0 游戏会话 / 1 状态 / 2 关于）。 */
    private static int activeTab;
    private static boolean previousMouseDown;

    private static long startNanos = System.nanoTime();
    private static long firstFrameNanos;
    private static long fpsWindowStart = System.nanoTime();
    private static int fpsFrames;
    private static double fps;

    private static final String VERSION = property("ninevoxel.overlay.version", "unknown");
    private static final String JAVA_VERSION = property("java.version", "unknown");

    private OverlayRuntime() {
    }

    /**
     * 供注入到 LWJGL2 输入方法里的过滤器查询：覆盖层打开时屏蔽游戏的鼠标/键盘事件。
     */
    static boolean isInputCaptured() {
        return inputCaptured && !disabled;
    }

    /**
     * 每个呈现帧调用一次（由 AgentHooks 转入）。
     *
     * @param glfwWindow  GLFW 窗口句柄（LWJGL3 路径有效）
     * @param glfw        是否为 LWJGL3/GLFW 路径
     */
    static void onFrame(long glfwWindow, boolean glfw) {
        if (disabled) {
            return;
        }
        try {
            if (backend == null) {
                legacyMode = !glfw;
                backend = createBackend(glfw);
                currentWindow = glfwWindow;
                System.err.println("[ninevoxel-overlay] frame hook active: "
                        + (glfw ? "lwjgl3-glfw" : "lwjgl2-display"));
            }

            long now = System.nanoTime();
            if (firstFrameNanos == 0L) {
                firstFrameNanos = now;
            }
            fpsFrames++;
            long elapsed = now - fpsWindowStart;
            if (elapsed >= 500000000L) {
                fps = fpsFrames * 1000000000.0 / elapsed;
                fpsFrames = 0;
                fpsWindowStart = now;
            }

            int keys = backend.pollKeys(currentWindow);
            boolean shiftDown = (keys & OverlayBackend.BIT_SHIFT) != 0;
            boolean tabDown = (keys & OverlayBackend.BIT_TAB) != 0;
            boolean escapeDown = (keys & OverlayBackend.BIT_ESCAPE) != 0;
            if (tabDown && shiftDown && !previousTabDown) {
                visible = !visible;
                System.err.println("[ninevoxel-overlay] overlay " + (visible ? "opened" : "closed"));
            }
            previousTabDown = tabDown;
            if (visible && escapeDown) {
                visible = false;
                System.err.println("[ninevoxel-overlay] overlay closed (esc)");
            }
            applyCapture(visible);

            boolean showToast = !visible && (now - firstFrameNanos) < TOAST_NANOS;
            if (!visible && !showToast) {
                return;
            }

            if (atlas == null) {
                try {
                    atlas = FontAtlas.load();
                } catch (Throwable loadFailure) {
                    // 字体资源加载失败（例如精简 JRE 缺少 java.desktop）时直接停用，
                    // 不进入逐帧重试，避免刷屏日志。
                    disabled = true;
                    applyCapture(false);
                    System.err.println("[ninevoxel-overlay] font atlas unavailable, overlay disabled: " + loadFailure);
                    return;
                }
            }
            if (!backendReady) {
                // 只初始化一次绘制资源；失败会走下方异常分支计数。
                backend.init(atlas);
                backendReady = true;
                System.err.println("[ninevoxel-overlay] renderer ready: " + backend.describe());
            }

            int[] size = backend.framebufferSize(currentWindow);
            if (size == null || size[0] <= 0 || size[1] <= 0) {
                return;
            }

            int mouseX = Integer.MIN_VALUE;
            int mouseY = Integer.MIN_VALUE;
            if (visible) {
                int[] mouse = backend.pollMouse(currentWindow, size[0], size[1]);
                boolean down = false;
                if (mouse != null) {
                    mouseX = mouse[0];
                    mouseY = mouse[1];
                    down = (mouse[2] & 1) != 0;
                }
                if (down && !previousMouseDown) {
                    int action = OverlayUi.hitTest(size[0], size[1], mouseX, mouseY);
                    if (action == OverlayUi.ACTION_CLOSE) {
                        visible = false;
                        applyCapture(false);
                        previousMouseDown = false;
                        System.err.println("[ninevoxel-overlay] overlay closed (button)");
                        return;
                    }
                    if (action >= OverlayUi.ACTION_TAB_SESSION && action <= OverlayUi.ACTION_TAB_ABOUT) {
                        activeTab = action - OverlayUi.ACTION_TAB_SESSION;
                    }
                }
                previousMouseDown = down;
            } else {
                previousMouseDown = false;
            }

            batch.reset();
            if (visible) {
                OverlayUi.buildFull(batch, atlas, size[0], size[1],
                        VERSION, formatFps(fps), formatDuration(now - startNanos),
                        JAVA_VERSION, backend.describe(), legacyMode ? "LWJGL2" : "LWJGL3",
                        activeTab, mouseX, mouseY);
            } else {
                OverlayUi.buildToast(batch, atlas, size[0], size[1]);
            }
            backend.draw(batch, size[0], size[1]);
        } catch (Throwable failure) {
            failures++;
            if (failures <= 3) {
                System.err.println("[ninevoxel-overlay] frame error: " + failure);
                failure.printStackTrace();
            }
            if (failures >= MAX_FAILURES) {
                disabled = true;
                applyCapture(false);
                System.err.println("[ninevoxel-overlay] disabled after repeated errors");
            }
        }
    }

    /** 把「是否抓取输入」同步给后端，状态不变时不重复调用。 */
    private static void applyCapture(boolean captured) {
        if (inputCaptured == captured || backend == null) {
            return;
        }
        try {
            backend.setInputCaptured(currentWindow, captured);
        } catch (Throwable ignored) {
            // 输入抓取只是体验增强，失败也不能影响绘制。
        }
        inputCaptured = captured;
    }

    private static OverlayBackend createBackend(boolean glfw) throws Exception {
        // 通过字符串反射实例化后端，避免验证器在当前模式加载另一种 LWJGL 版本的类。
        String className = glfw ? MODERN_BACKEND : LEGACY_BACKEND;
        Object instance = Class.forName(className).newInstance();
        return (OverlayBackend) instance;
    }

    private static String property(String key, String fallback) {
        try {
            String value = System.getProperty(key);
            if (value == null || value.trim().isEmpty()) {
                return fallback;
            }
            return value.trim();
        } catch (Throwable ignored) {
            return fallback;
        }
    }

    private static String formatFps(double value) {
        if (value <= 0.0) {
            return "--";
        }
        return String.format(java.util.Locale.ROOT, "%.1f FPS", Double.valueOf(value));
    }

    private static String formatDuration(long nanos) {
        long seconds = nanos / 1000000000L;
        if (seconds < 0L) {
            seconds = 0L;
        }
        long hours = seconds / 3600L;
        long minutes = (seconds % 3600L) / 60L;
        long remain = seconds % 60L;
        StringBuilder builder = new StringBuilder();
        if (hours > 0L) {
            builder.append(hours).append(':');
            appendTwoDigits(builder, minutes);
        } else {
            builder.append(minutes);
        }
        builder.append(':');
        appendTwoDigits(builder, remain);
        return builder.toString();
    }

    private static void appendTwoDigits(StringBuilder builder, long value) {
        if (value < 10L) {
            builder.append('0');
        }
        builder.append(value);
    }
}