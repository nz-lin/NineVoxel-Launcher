package com.ninezhou.ninevoxel.overlay;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.InputStreamReader;
import java.lang.management.GarbageCollectorMXBean;
import java.lang.management.ManagementFactory;
import java.lang.management.MemoryUsage;
import java.net.URLDecoder;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Base64;
import java.util.List;
import java.util.Locale;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

/**
 * 覆盖层运行时：每帧由 LWJGL 呈现钩子驱动，负责快捷键切换、输入抓取、鼠标交互、
 * 性能采样、日志弹窗数据、快捷操作与绘制编排。
 *
 * <p>线程模型：所有调用都发生在游戏渲染线程上（呈现点本身就在该线程），GL 资源
 * 因此天然与游戏共享同一上下文，不需要额外的线程同步。</p>
 *
 * <p>失败策略：任何异常都只在本地计数并打印有限次数日志，连续失败超过阈值后整个
 * 覆盖层自禁用并释放输入抓取，保证绝不影响游戏正常运行。</p>
 */
final class OverlayRuntime {

    /** 初始就绪提示条展示时长（纳秒）。 */
    private static final long READY_TOAST_NANOS = 6000L * 1000000L;

    /** 操作反馈提示条展示时长（纳秒）。 */
    private static final long ACTION_TOAST_NANOS = 3500000000L;

    /** 收起面板后“按快捷键重新打开”提示展示时长（纳秒）。 */
    private static final long CLOSED_HINT_NANOS = 4000000000L;

    /** 连续失败多少次后自禁用。 */
    private static final int MAX_FAILURES = 6;

    /** 性能样本：10Hz，保留最近 60 秒。 */
    private static final int SAMPLE_CAPACITY = 600;

    private static final int LOG_MAX_LINES = 400;

    /** 呈现钩子来源：LWJGL2 Display.swapBuffers。 */
    static final int PLATFORM_LEGACY = 0;
    /** 呈现钩子来源：LWJGL3 GLFW.glfwSwapBuffers（Minecraft 1.13 到 26.2 的默认路径）。 */
    static final int PLATFORM_GLFW = 1;
    /** 呈现钩子来源：LWJGL3 SDLVideo.SDL_GL_SwapWindow（Minecraft 26.3+ 的 OpenGL 路径）。 */
    static final int PLATFORM_SDL = 2;
    /** 帧末钩子：GameRenderer.render() 返回前，经 RenderPearl 公共 API 录制覆盖层（Minecraft 26.4+）。 */
    static final int PLATFORM_RENDERPEARL = 3;

    private static final String MODERN_GLFW_BACKEND = "com.ninezhou.ninevoxel.overlay.ModernGlBackend";
    private static final String MODERN_SDL_BACKEND = "com.ninezhou.ninevoxel.overlay.SdlGlBackend";
    private static final String RENDERPEARL_BACKEND = "com.ninezhou.ninevoxel.overlay.RenderPearlBackend";
    private static final String LEGACY_BACKEND = "com.ninezhou.ninevoxel.overlay.LegacyGlBackend";

    private static OverlayBackend backend;
    private static int platform = PLATFORM_LEGACY;
    private static boolean backendReady;
    /** 最近一次成功初始化 OpenGL 资源时的窗口句柄，用于识别上下文重建。 */
    private static long backendWindow;
    /** 连续只收到 RenderPearl 帧末钩子、没有任何 GL 交换帧的次数。 */
    private static int renderPearlStreak;
    /** 连续多少个纯 RenderPearl 帧后才切换到 RenderPearl 后端（避开 26.3 这类双钩子并存的情况）。 */
    private static final int RENDER_PEARL_STREAK_SWITCH = 3;
    private static boolean disabled;
    private static int failures;

    private static FontAtlas atlas;
    private static final VertexBatch batch = new VertexBatch();
    private static final OverlayUi.Data uiData = new OverlayUi.Data();

    private static boolean visible;
    private static boolean previousHotkeyDown;
    private static boolean previousEscapeDown;
    private static long currentWindow;

    /** 是否已通知后端抓取输入；由 LWJGL 输入过滤钩子读取。 */
    private static boolean inputCaptured;

    // ===== 界面状态 =====

    private static int activeTab = OverlayUi.TAB_OVERVIEW;
    private static int chartWindowSec = 30;
    private static boolean hudEnabled = true;
    private static int hudPos = OverlayUi.HUD_POS_TOP_LEFT;
    private static int hudItemMask = OverlayUi.HUD_ITEM_FRAMETIME | OverlayUi.HUD_ITEM_MEMORY;
    private static boolean infoHudEnabled = true;
    private static int infoHudPos = OverlayUi.HUD_POS_BOTTOM_LEFT;
    private static int infoHudItemMask = OverlayUi.INFO_ITEM_COORDS
            | OverlayUi.INFO_ITEM_DIMENSION | OverlayUi.INFO_ITEM_FACING;
    private static final MinecraftAccess.Snapshot gameSnapshot = new MinecraftAccess.Snapshot();
    private static long lastGameInfoPollNanos;
    private static int panelAlpha = 92;
    private static int uiScaleIndex = 1;

    static {
        // 从启动器数据目录恢复上次保存的「覆盖设置」；文件缺失或损坏时保持默认值。
        OverlayConfig saved = OverlayConfig.load();
        hudEnabled = saved.hudEnabled;
        hudPos = saved.hudPos;
        hudItemMask = saved.hudItemMask;
        infoHudEnabled = saved.infoHudEnabled;
        infoHudPos = saved.infoHudPos;
        infoHudItemMask = saved.infoHudItemMask;
        panelAlpha = saved.panelAlpha;
        uiScaleIndex = saved.uiScaleIndex;
    }

    private static boolean previousMouseDown;
    private static boolean sliderDragging;
    private static long closedHintUntilNanos;

    // ===== 轻提示 =====

    private static String toastText;
    private static boolean toastWarn;
    private static long toastUntilNanos;
    private static boolean initialToastShown;

    // ===== 性能采样 =====

    private static final long STARTED_AT_MS = System.currentTimeMillis();
    private static final long START_NANOS = System.nanoTime();

    private static long firstFrameNanos;
    private static long lastSampleNanos;
    private static int framesSinceSample;
    private static final float[] samples = new float[SAMPLE_CAPACITY];
    private static int sampleCount;
    private static float frameMs;
    private static float avgFrameMs;
    private static int fps;
    private static int low1;

    private static long lastMemoryPollNanos;
    private static float memUsedGb;
    private static float memMaxGb;
    private static int memPercent;
    private static long initialGcTotal = -1L;
    private static int gcCount;
    private static long lastGcAtNanos;
    private static long lastGcSec;

    private static long lastCountsRefreshNanos;
    private static int lastFbWidth = 854;
    private static int lastFbHeight = 480;

    // ===== 元数据 =====

    private static boolean metadataLoaded;
    private static File gameDir = new File(".");
    private static String instanceName = "Minecraft 实例";
    private static String mcVersion = "";
    private static String loaderLabel = "原版";
    private static String accountName = "离线玩家";
    private static String accountType = "离线账号";
    /** 真实皮肤脸部像素（8×8 RGBA，256 字节）；启动器未提供或解码失败时为 null。 */
    private static byte[] skinFace;
    /** 真实皮肤帽子层像素（8×8 RGBA，256 字节）；没有帽子层时为 null。 */
    private static byte[] skinHat;
    private static String platformTag = "LWJGL 3";
    private static String backendLabel = "LWJGL3";
    private static String hookLabel = "";
    private static String inputCheckDesc = "";
    private static boolean inputCheckOk = false;
    private static String javaVersion = "unknown";
    private static String maxHeapLabel = "";
    private static String gcCollector = "GC";
    private static String jvmArgs = "";
    private static int pid;
    private static String shotsDesc = "尚无截图";
    private static String crashDesc = "无";

    // ===== 日志 / 崩溃报告弹窗 =====

    private static boolean modalOpen;
    private static boolean modalCrash;
    private static int modalFilter;
    private static File modalFile;
    private static String modalPath = "";
    private static final ArrayList<String> modalLines = new ArrayList<String>();
    private static int modalFirstLine;
    private static boolean modalFollowTail;
    private static long modalLastReloadNanos;

    // ===== 启动参数 =====

    private static final String VERSION = property("ninevoxel.overlay.version", "dev");
    private static final OverlayHotkey HOTKEY = initHotkey();

    private OverlayRuntime() {
    }

    /**
     * 供注入到 LWJGL2 输入方法里的过滤器查询：覆盖层打开时屏蔽游戏的鼠标/键盘事件。
     */
    static boolean isInputCaptured() {
        return inputCaptured && !disabled;
    }

    /**
     * Minecraft 26.4+ / RenderPearl 路径：由 {@code GameRenderer.render()} 末尾钩子调用。
     *
     * <p>26.3 等版本虽然也带有 RenderPearl API、能装上帧末钩子，实际仍走 OpenGL +
     * {@code SDL_GL_SwapWindow}。此时在 render() 返回处直接 GL 绘制会画到当时的离屏
     * 目标（随后被游戏覆盖或根本不呈现），表现为按键能打开/拦截输入但画面不显示；
     * 因此这里只有在连续多个帧末钩子之间都没有任何 GL 交换帧时，才认定进入纯
     * RenderPearl 呈现路径并切换后端，否则继续由 GL 交换钩子绘制。</p>
     */
    static void onRenderPearlFrame() {
        if (platform != PLATFORM_RENDERPEARL) {
            renderPearlStreak++;
            if (renderPearlStreak < RENDER_PEARL_STREAK_SWITCH) {
                return;
            }
            try {
                switchToRenderPearlBackend();
            } catch (Throwable failure) {
                renderPearlStreak = 0;
                failures++;
                if (failures <= 3) {
                    System.err.println("[ninevoxel-overlay] switch to RenderPearl failed: " + failure);
                }
                if (failures >= MAX_FAILURES) {
                    disabled = true;
                    applyCapture(false);
                    System.err.println("[ninevoxel-overlay] disabled after repeated errors");
                }
                return;
            }
        }
        onFrame(0L, PLATFORM_RENDERPEARL);
    }

    /**
     * 每个呈现帧调用一次（由 AgentHooks 转入）。
     *
     * @param window       窗口句柄（GLFW 或 SDL 窗口指针；LWJGL2 路径忽略）
     * @param platformKind 呈现钩子来源，取 {@link #PLATFORM_LEGACY} / {@link #PLATFORM_GLFW} /
     *                     {@link #PLATFORM_SDL} / {@link #PLATFORM_RENDERPEARL}
     */
    static void onFrame(long window, int platformKind) {
        if (disabled) {
            return;
        }
        try {
            if (platformKind != PLATFORM_RENDERPEARL) {
                // 只要有 GL 交换帧到达，就说明游戏仍在走 OpenGL 呈现，清零纯 RenderPearl 计数。
                renderPearlStreak = 0;
                // 每个 GL 交换帧都要更新窗口句柄：Forge/NeoForge 的早期显示窗口与游戏主窗口
                // 句柄不同，若只在创建后端时赋值，主窗口阶段会继续拿着已销毁的早期窗口句柄
                // （framebufferSize 返回 null 直接跳过绘制，也无法触发窗口变化后的上下文重建）。
                if (window != 0L) {
                    currentWindow = window;
                }
                if (platform == PLATFORM_RENDERPEARL && backend != null) {
                    // 之前按 RenderPearl 帧末钩子驱动，现在又出现 GL 交换帧：切回对应 GL 后端。
                    backend = null;
                    backendReady = false;
                    backendWindow = 0L;
                    inputCaptured = false;
                    platform = platformKind;
                    System.err.println("[ninevoxel-overlay] switching to "
                            + platformLogName(platformKind) + " swap hook backend");
                }
            }
            if (platformKind == PLATFORM_RENDERPEARL) {
                if (window == 0L) {
                    window = resolveRenderPearlWindowHandle();
                }
                if (window != 0L) {
                    currentWindow = window;
                }
            }
            if (backend == null) {
                platform = platformKind;
                backend = createBackend(platformKind);
                currentWindow = window;
                configurePlatformLabels();
                System.err.println("[ninevoxel-overlay] frame hook active: " + platformLogName(platformKind));
            }

            long now = System.nanoTime();
            if (firstFrameNanos == 0L) {
                firstFrameNanos = now;
                lastSampleNanos = now;
                lastCountsRefreshNanos = now;
            }
            if (!metadataLoaded) {
                loadMetadata();
            }
            if (!initialToastShown) {
                initialToastShown = true;
                toastText = "NineVoxel 覆盖层已就绪，按 " + HOTKEY.label() + " 打开";
                toastWarn = false;
                toastUntilNanos = now + READY_TOAST_NANOS;
            }

            updatePerformance(now);
            if (visible || infoHudEnabled) {
                updateGameInfo(now);
            }
            refreshCountsIfDue(now);
            if (pid == 0) {
                pid = readPid();
            }

            // 快捷键与 Esc：都按上升沿触发，避免按住时反复开关。
            int keys = backend.pollKeys(currentWindow);
            boolean escapeDown = (keys & OverlayBackend.BIT_ESCAPE) != 0;
            boolean hotkeyDown = HOTKEY.matches(backend, currentWindow);
            if (hotkeyDown && !previousHotkeyDown) {
                if (!visible) {
                    openOverlay();
                } else {
                    closeOverlay("hotkey", now);
                }
            }
            previousHotkeyDown = hotkeyDown;

            if (visible && escapeDown && !previousEscapeDown) {
                if (modalOpen) {
                    modalOpen = false;
                    System.err.println("[ninevoxel-overlay] log modal closed (esc)");
                } else {
                    closeOverlay("esc", now);
                }
            }
            previousEscapeDown = escapeDown;
            applyCapture(visible);

            boolean toastActive = toastText != null && now < toastUntilNanos;
            boolean hintActive = !visible && now < closedHintUntilNanos;
            boolean needRender = visible || hudEnabled || infoHudEnabled || toastActive || hintActive;
            if (!needRender) {
                return;
            }

            if (atlas == null) {
                try {
                    atlas = FontAtlas.load();
                } catch (Throwable loadFailure) {
                    disabled = true;
                    applyCapture(false);
                    System.err.println("[ninevoxel-overlay] font atlas unavailable, overlay disabled: " + loadFailure);
                    return;
                }
            }
            // Forge/NeoForge 会先创建早期显示窗口（加载界面），之后才创建游戏主窗口与
            // 新的 OpenGL 上下文。旧上下文里创建的 program/VAO/VBO/纹理名称在新上下文
            // 全部无效，继续使用会每帧触发 GL_INVALID_VALUE / GL_INVALID_OPERATION 调试
            // 错误且画不出任何内容，因此窗口句柄变化时必须重建绘制资源。
            if (backendReady && backend.requiresReinitOnWindowChange()) {
                boolean windowChanged = backendWindow != currentWindow;
                boolean resourcesLost = !windowChanged && !backend.resourcesValid();
                if (windowChanged || resourcesLost) {
                    backendReady = false;
                    if (windowChanged) {
                        System.err.println("[ninevoxel-overlay] window changed (" + backendWindow
                                + " -> " + currentWindow + "), rebuilding renderer resources");
                    } else {
                        System.err.println("[ninevoxel-overlay] GL context changed while window handle "
                                + currentWindow + " was reused, rebuilding renderer resources");
                    }
                }
            }
            if (!backendReady) {
                backend.init(atlas);
                backendReady = true;
                backendWindow = currentWindow;
                System.err.println("[ninevoxel-overlay] renderer ready: " + backend.describe());
            }

            int[] size = backend.framebufferSize(currentWindow);
            if (size == null || size[0] <= 0 || size[1] <= 0) {
                return;
            }
            int fbWidth = size[0];
            int fbHeight = size[1];
            lastFbWidth = fbWidth;
            lastFbHeight = fbHeight;

            int mouseX = Integer.MIN_VALUE;
            int mouseY = Integer.MIN_VALUE;
            if (visible) {
                int[] mouse = backend.pollMouse(currentWindow, fbWidth, fbHeight);
                boolean down = false;
                if (mouse != null) {
                    mouseX = mouse[0];
                    mouseY = mouse[1];
                    down = (mouse[2] & 1) != 0;
                }
                if (down && !previousMouseDown) {
                    int[] hit = OverlayUi.hitTest(mouseX, mouseY);
                    if (hit != null) {
                        handleAction(hit[0], hit[1], mouseX, now);
                    }
                }
                if (sliderDragging) {
                    if (down) {
                        int alpha = OverlayUi.alphaFromMouseX(mouseX);
                        if (alpha >= OverlayUi.ALPHA_MIN) {
                            panelAlpha = alpha;
                        }
                    } else {
                        sliderDragging = false;
                        persistOverlaySettings();
                    }
                }
                previousMouseDown = down;
            } else {
                previousMouseDown = false;
                sliderDragging = false;
            }

            if (visible && modalOpen) {
                refreshModal(now, fbWidth, fbHeight);
            }

            packUiData(now, fbWidth, fbHeight, visible ? mouseX : Integer.MIN_VALUE,
                    visible ? mouseY : Integer.MIN_VALUE);

            batch.reset();
            if (visible) {
                OverlayUi.build(batch, atlas, fbWidth, fbHeight, uiData);
            } else {
                if (hudEnabled || infoHudEnabled) {
                    OverlayUi.buildHud(batch, atlas, fbWidth, fbHeight, uiData);
                }
                if (hintActive) {
                    OverlayUi.buildClosedHint(batch, atlas, fbWidth, fbHeight, uiData);
                }
            }
            if (toastActive) {
                OverlayUi.buildToast(batch, atlas, fbWidth, fbHeight, toastText, toastWarn);
            }
            if (batch.vertices > 0) {
                backend.draw(batch, fbWidth, fbHeight);
            }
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

    // ===== 开关与输入抓取 =====

    private static void openOverlay() {
        visible = true;
        closedHintUntilNanos = 0L;
        System.err.println("[ninevoxel-overlay] overlay opened");
    }

    private static void closeOverlay(String reason, long now) {
        visible = false;
        modalOpen = false;
        sliderDragging = false;
        previousMouseDown = false;
        closedHintUntilNanos = now + CLOSED_HINT_NANOS;
        applyCapture(false);
        System.err.println("[ninevoxel-overlay] overlay closed (" + reason + ")");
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

    /** 连续多个 RenderPearl 帧末钩子之间都没有 GL 交换帧：切换到 RenderPearl 后端。 */
    private static void switchToRenderPearlBackend() throws Exception {
        if (backend != null && inputCaptured) {
            try {
                backend.setInputCaptured(currentWindow, false);
            } catch (Throwable ignored) {
                // 旧后端释放输入失败不影响切换。
            }
        }
        inputCaptured = false;
        platform = PLATFORM_RENDERPEARL;
        backend = createBackend(PLATFORM_RENDERPEARL);
        backendReady = false;
        backendWindow = 0L;
        renderPearlStreak = 0;
        configurePlatformLabels();
        System.err.println("[ninevoxel-overlay] switching to RenderPearl frame hook backend");
    }

    private static OverlayBackend createBackend(int platformKind) throws Exception {
        String className;
        if (platformKind == PLATFORM_GLFW) {
            className = MODERN_GLFW_BACKEND;
        } else if (platformKind == PLATFORM_SDL) {
            className = MODERN_SDL_BACKEND;
        } else if (platformKind == PLATFORM_RENDERPEARL) {
            className = RENDERPEARL_BACKEND;
        } else {
            className = LEGACY_BACKEND;
        }
        Object instance = Class.forName(className).newInstance();
        return (OverlayBackend) instance;
    }

    private static void configurePlatformLabels() {
        if (platform == PLATFORM_RENDERPEARL) {
            platformTag = "LWJGL 3 · 新渲染";
            backendLabel = "游戏画面合成";
            hookLabel = "画面帧结束时绘制";
            inputCheckOk = true;
            inputCheckDesc = "已接管鼠标键盘，操作面板时不会影响游戏";
        } else if (platform == PLATFORM_SDL) {
            platformTag = "LWJGL 3 · SDL3";
            backendLabel = "SDL3 画面";
            hookLabel = "画面交换时绘制";
            inputCheckOk = true;
            inputCheckDesc = "已接管鼠标键盘，操作面板时不会影响游戏";
        } else if (platform == PLATFORM_GLFW) {
            platformTag = "LWJGL 3 · GLFW";
            backendLabel = "GLFW 画面";
            hookLabel = "画面交换时绘制";
            inputCheckOk = false;
            inputCheckDesc = "已释放系统光标；部分情况下游戏仍可能收到按键";
        } else {
            platformTag = "LWJGL 2 · Display";
            backendLabel = "旧版画面";
            hookLabel = "画面交换时绘制";
            inputCheckOk = true;
            inputCheckDesc = "已接管鼠标键盘，操作面板时不会影响游戏";
        }
    }

    // ===== 交互动作 =====

    private static void handleAction(int action, int param, int mouseX, long now) {
        sliderDragging = false;
        switch (action) {
            case OverlayUi.ACTION_TAB:
                if (!modalOpen) {
                    activeTab = clampInt(param, OverlayUi.TAB_OVERVIEW, OverlayUi.TAB_ABOUT);
                }
                break;
            case OverlayUi.ACTION_CLOSE:
                closeOverlay("button", now);
                break;
            case OverlayUi.ACTION_QUICK:
                handleQuickAction(param);
                break;
            case OverlayUi.ACTION_GC:
                System.gc();
                showToast(String.format(Locale.ROOT, "已请求回收内存（当前已用约 %.2f GB）", memUsedGb));
                break;
            case OverlayUi.ACTION_CHART_WINDOW:
                chartWindowSec = param == 60 ? 60 : 30;
                break;
            case OverlayUi.ACTION_HUD_TOGGLE:
                if (param == OverlayUi.HUD_MODULE_GAME_INFO) {
                    infoHudEnabled = !infoHudEnabled;
                } else {
                    hudEnabled = !hudEnabled;
                }
                persistOverlaySettings();
                break;
            case OverlayUi.ACTION_HUD_POS:
                int module = param / 8;
                int pos = clampInt(param % 8, OverlayUi.HUD_POS_TOP_LEFT,
                        OverlayUi.HUD_POS_BOTTOM_RIGHT);
                if (module == OverlayUi.HUD_MODULE_GAME_INFO) {
                    infoHudPos = pos;
                } else {
                    hudPos = pos;
                }
                persistOverlaySettings();
                break;
            case OverlayUi.ACTION_HUD_ITEM:
                hudItemMask ^= param;
                persistOverlaySettings();
                break;
            case OverlayUi.ACTION_INFO_HUD_ITEM:
                infoHudItemMask ^= param;
                persistOverlaySettings();
                break;
            case OverlayUi.ACTION_ALPHA_SLIDER:
                int alpha = OverlayUi.alphaFromMouseX(mouseX);
                if (alpha >= OverlayUi.ALPHA_MIN) {
                    panelAlpha = clampInt(alpha, OverlayUi.ALPHA_MIN, OverlayUi.ALPHA_MAX);
                }
                sliderDragging = true;
                break;
            case OverlayUi.ACTION_UI_SCALE:
                uiScaleIndex = clampInt(param, 0, OverlayUi.UI_SCALE_VALUES.length - 1);
                persistOverlaySettings();
                break;
            case OverlayUi.ACTION_MODAL_CLOSE:
                modalOpen = false;
                System.err.println("[ninevoxel-overlay] log modal closed");
                break;
            case OverlayUi.ACTION_MODAL_FILTER:
                modalFilter = clampInt(param, 0, 3);
                modalFollowTail = !modalCrash;
                modalFirstLine = 0;
                reloadLogFile(true);
                break;
            case OverlayUi.ACTION_MODAL_UP:
                scrollModal(-1);
                break;
            case OverlayUi.ACTION_MODAL_DOWN:
                scrollModal(1);
                break;
            case OverlayUi.ACTION_MODAL_COPY:
                copyModalLog();
                break;
            default:
                break;
        }
    }

    private static void handleQuickAction(int quick) {
        switch (quick) {
            case OverlayUi.QUICK_SCREENSHOTS:
                File shotsDir = new File(gameDir, "screenshots");
                if (shotsDir.isDirectory()) {
                    if (openPath(shotsDir)) {
                        showToast("已打开截图目录");
                    } else {
                        showToast("无法调用系统打开截图目录", true);
                    }
                } else {
                    showToast("尚未生成截图目录（screenshots）", true);
                }
                refreshCounts();
                break;
            case OverlayUi.QUICK_LOG:
                openLogModal(false);
                break;
            case OverlayUi.QUICK_CRASH:
                openLogModal(true);
                break;
            case OverlayUi.QUICK_RELOAD:
                showToast("请在游戏内按 F3+T 重载资源包");
                break;
            case OverlayUi.QUICK_COPY_LOG:
                copyLatestLog();
                break;
            case OverlayUi.QUICK_GAME_DIR:
                if (openPath(gameDir)) {
                    showToast("已打开游戏目录");
                } else {
                    showToast("无法调用系统打开游戏目录", true);
                }
                break;
            default:
                break;
        }
    }

    private static boolean openPath(File target) {
        if (target == null || !target.exists()) {
            return false;
        }
        try {
            String os = System.getProperty("os.name", "").toLowerCase(Locale.ROOT);
            ProcessBuilder builder;
            if (os.contains("win")) {
                builder = new ProcessBuilder("explorer.exe", target.getAbsolutePath());
            } else if (os.contains("mac")) {
                builder = new ProcessBuilder("open", target.getAbsolutePath());
            } else {
                builder = new ProcessBuilder("xdg-open", target.getAbsolutePath());
            }
            builder.start();
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    // ===== 日志 / 崩溃报告弹窗 =====

    private static void openLogModal(boolean crash) {
        if (crash) {
            File latestCrash = findLatestCrash();
            if (latestCrash == null) {
                showToast("未找到崩溃报告文件", true);
                return;
            }
            modalCrash = true;
            modalFile = latestCrash;
            modalPath = "crash-reports/" + latestCrash.getName();
            modalFilter = 0;
            modalFirstLine = 0;
            modalFollowTail = false;
        } else {
            File latestLog = new File(gameDir, "logs/latest.log");
            if (!latestLog.isFile()) {
                showToast("未找到最新日志文件（logs/latest.log）", true);
                return;
            }
            modalCrash = false;
            modalFile = latestLog;
            modalPath = "logs/latest.log";
            modalFilter = 0;
            modalFirstLine = 0;
            modalFollowTail = true;
        }
        modalOpen = true;
        reloadLogFile(true);
    }

    private static File findLatestCrash() {
        File dir = new File(gameDir, "crash-reports");
        File[] files = dir.listFiles();
        if (files == null) {
            return null;
        }
        File latest = null;
        for (int i = 0; i < files.length; i++) {
            File file = files[i];
            if (!file.isFile() || !file.getName().endsWith(".txt")) {
                continue;
            }
            if (latest == null || file.lastModified() > latest.lastModified()) {
                latest = file;
            }
        }
        return latest;
    }

    /** 日志行级别标签：匹配 `[线程/LEVEL]` 与 `[LEVEL]` 两种 log4j 前缀写法。 */
    private static final Pattern GAME_LOG_LEVEL_PATTERN = Pattern.compile(
            "\\[(?:[^\\[\\]\\r\\n]*/)?(TRACE|DEBUG|INFO|WARN|ERROR|FATAL)\\]");

    /** 只解析行首前缀，避免消息正文里的方括号被误判成级别标签。 */
    private static final int GAME_LOG_LEVEL_PREFIX_LIMIT = 160;

    /**
     * 解析 Minecraft 日志行前缀中的级别标签；识别不到返回空串。
     *
     * <p>Minecraft 的 log4j 默认把 INFO/WARN/ERROR/FATAL 全部写到 stdout，行格式是
     * {@code [12:34:56] [Render thread/ERROR]: ...}，级别和线程名共用一对方括号，
     * 因此不能按 {@code [ERROR]} 整段匹配。TRACE 归入 DEBUG 展示。</p>
     */
    static String gameLogLevel(String line) {
        if (line == null || line.length() == 0) {
            return "";
        }
        Matcher matcher = GAME_LOG_LEVEL_PATTERN.matcher(line);
        if (matcher.find() && matcher.start() < GAME_LOG_LEVEL_PREFIX_LIMIT) {
            String level = matcher.group(1);
            if ("TRACE".equals(level)) {
                return "DEBUG";
            }
            return level;
        }
        return "";
    }

    /**
     * 判断日志行是否属于当前级别筛选：0 全部、1 INFO、2 WARN、3 ERROR（含 FATAL）。
     *
     * <p>级别优先取日志行自身的标签；没有标签的行（堆栈续行等）在筛选时不计入
     * INFO/WARN/ERROR，避免把异常堆栈误当成普通信息。</p>
     */
    private static boolean matchesLogFilter(String line, int filter) {
        if (filter <= 0) {
            return true;
        }
        String level = gameLogLevel(line);
        if (filter == 1) {
            return "INFO".equals(level);
        }
        if (filter == 2) {
            return "WARN".equals(level);
        }
        return "ERROR".equals(level) || "FATAL".equals(level);
    }

    private static void reloadLogFile(boolean resetFollow) {
        if (modalFile == null || !modalFile.isFile()) {
            modalLines.clear();
            return;
        }
        List<String> raw = readLogLines(modalFile, !modalCrash, LOG_MAX_LINES);
        modalLines.clear();
        if (!modalCrash && modalFilter > 0) {
            for (int i = 0; i < raw.size(); i++) {
                String line = raw.get(i);
                if (matchesLogFilter(line, modalFilter)) {
                    modalLines.add(line);
                }
            }
        } else {
            modalLines.addAll(raw);
        }
        if (resetFollow) {
            modalFollowTail = !modalCrash;
            modalFirstLine = 0;
        }
        if (modalCrash) {
            modalFirstLine = clampInt(modalFirstLine, 0, Math.max(0, modalLines.size() - 1));
        } else if (modalFollowTail) {
            modalFirstLine = Math.max(0,
                    modalLines.size() - OverlayUi.logLineCapacity(lastFbWidth, lastFbHeight));
        }
        modalLastReloadNanos = System.nanoTime();
    }

    private static void refreshModal(long now, int fbWidth, int fbHeight) {
        if (!modalOpen) {
            return;
        }
        if (!modalCrash && modalFile != null && now - modalLastReloadNanos >= 500000000L) {
            reloadLogFile(false);
        }
        if (modalFollowTail) {
            modalFirstLine = Math.max(0,
                    modalLines.size() - OverlayUi.logLineCapacity(fbWidth, fbHeight));
        }
        modalFirstLine = clampInt(modalFirstLine, 0, Math.max(0, modalLines.size() - 1));
    }

    private static void scrollModal(int direction) {
        int capacity = OverlayUi.logLineCapacity(lastFbWidth, lastFbHeight);
        int maxFirst = Math.max(0, modalLines.size() - capacity);
        int page = Math.max(1, capacity - 2);
        if (direction < 0) {
            modalFollowTail = false;
            modalFirstLine = Math.max(0, modalFirstLine - page);
        } else {
            modalFirstLine = Math.min(maxFirst, modalFirstLine + page);
            if (!modalCrash && modalFirstLine >= maxFirst) {
                modalFollowTail = true;
            }
        }
    }

    private static List<String> readLogLines(File file, boolean tail, int maxLines) {
        ArrayList<String> lines = new ArrayList<String>();
        BufferedReader reader = null;
        try {
            reader = new BufferedReader(new InputStreamReader(new FileInputStream(file), StandardCharsets.UTF_8));
            if (tail) {
                ArrayDeque<String> deque = new ArrayDeque<String>();
                String line;
                while ((line = reader.readLine()) != null) {
                    if (deque.size() >= maxLines) {
                        deque.removeFirst();
                    }
                    deque.addLast(line);
                }
                lines.addAll(deque);
            } else {
                String line;
                while ((line = reader.readLine()) != null && lines.size() < maxLines) {
                    lines.add(line);
                }
            }
        } catch (Throwable ignored) {
            // 读取失败时返回已读到的部分；弹窗会显示空状态。
        } finally {
            if (reader != null) {
                try {
                    reader.close();
                } catch (Throwable ignored) {
                    // 关闭失败无需处理。
                }
            }
        }
        return lines;
    }

    private static void copyModalLog() {
        if (modalLines.isEmpty()) {
            showToast("没有可复制的日志内容", true);
            return;
        }
        StringBuilder builder = new StringBuilder();
        for (int i = 0; i < modalLines.size(); i++) {
            if (i > 0) {
                builder.append('\n');
            }
            builder.append(modalLines.get(i));
        }
        boolean ok = copyTextToClipboard(builder.toString());
        if (ok) {
            showToast(modalCrash ? "已复制崩溃报告" : "已复制当前日志");
        } else {
            showToast("复制失败：系统剪贴板不可用", true);
        }
    }

    private static void copyLatestLog() {
        File latestLog = new File(gameDir, "logs/latest.log");
        if (!latestLog.isFile()) {
            showToast("未找到最新日志文件（logs/latest.log）", true);
            return;
        }
        List<String> lines = readLogLines(latestLog, true, 80);
        StringBuilder builder = new StringBuilder();
        for (int i = 0; i < lines.size(); i++) {
            if (i > 0) {
                builder.append('\n');
            }
            builder.append(lines.get(i));
        }
        if (copyTextToClipboard(builder.toString())) {
            showToast("已复制最新日志（最后 " + lines.size() + " 行）");
        } else {
            showToast("复制失败：系统剪贴板不可用", true);
        }
    }

    private static boolean copyTextToClipboard(String text) {
        try {
            java.awt.datatransfer.StringSelection selection =
                    new java.awt.datatransfer.StringSelection(text);
            java.awt.Toolkit.getDefaultToolkit().getSystemClipboard().setContents(selection, selection);
            return true;
        } catch (Throwable ignored) {
            return false;
        }
    }

    // ===== 性能采样 =====

    private static void updatePerformance(long now) {
        framesSinceSample++;
        long elapsed = now - lastSampleNanos;
        if (elapsed >= 100000000L) {
            float ms = (float) ((elapsed / 1000000.0) / Math.max(1, framesSinceSample));
            if (ms < 0.1f) {
                ms = 0.1f;
            }
            if (ms > 500f) {
                ms = 500f;
            }
            frameMs = ms;
            pushSample(ms);
            framesSinceSample = 0;
            lastSampleNanos = now;
            recomputeStats();
        }
        if (lastMemoryPollNanos == 0L || now - lastMemoryPollNanos >= 250000000L) {
            pollMemoryAndGc(now);
            lastMemoryPollNanos = now;
        }
    }

    /** 把「覆盖设置」页的当前值写入启动器数据目录，供下次启动恢复。 */
    private static void persistOverlaySettings() {
        try {
            OverlayConfig config = new OverlayConfig();
            config.hudEnabled = hudEnabled;
            config.hudPos = hudPos;
            config.hudItemMask = hudItemMask;
            config.infoHudEnabled = infoHudEnabled;
            config.infoHudPos = infoHudPos;
            config.infoHudItemMask = infoHudItemMask;
            config.panelAlpha = panelAlpha;
            config.uiScaleIndex = uiScaleIndex;
            OverlayConfig.save(config);
        } catch (Throwable error) {
            System.err.println("[ninevoxel-overlay] persist settings failed: " + error);
        }
    }

    /** 游戏信息采样：10Hz，反射读取当前玩家/世界状态，未进入世界时标记为不可用。 */
    private static void updateGameInfo(long now) {
        if (lastGameInfoPollNanos != 0L && now - lastGameInfoPollNanos < 100000000L) {
            return;
        }
        lastGameInfoPollNanos = now;
        try {
            MinecraftAccess.read(gameSnapshot);
        } catch (Throwable ignored) {
            gameSnapshot.available = false;
        }
    }

    private static void pushSample(float ms) {
        if (sampleCount < samples.length) {
            samples[sampleCount++] = ms;
        } else {
            System.arraycopy(samples, 1, samples, 0, samples.length - 1);
            samples[samples.length - 1] = ms;
        }
    }

    private static void recomputeStats() {
        if (sampleCount <= 0) {
            return;
        }
        int window50 = Math.min(sampleCount, 50);
        float sum50 = 0f;
        for (int i = sampleCount - window50; i < sampleCount; i++) {
            sum50 += samples[i];
        }
        float avg50 = sum50 / window50;
        fps = avg50 > 0f ? Math.round(1000f / avg50) : 0;

        int window150 = Math.min(sampleCount, 150);
        float sum150 = 0f;
        float[] copy = new float[window150];
        for (int i = 0; i < window150; i++) {
            float value = samples[sampleCount - window150 + i];
            copy[i] = value;
            sum150 += value;
        }
        avgFrameMs = sum150 / window150;
        Arrays.sort(copy);
        int percentileIndex = (int) Math.ceil(window150 * 0.99) - 1;
        if (percentileIndex < 0) {
            percentileIndex = 0;
        }
        if (percentileIndex >= window150) {
            percentileIndex = window150 - 1;
        }
        float p99 = copy[percentileIndex];
        low1 = p99 > 0f ? Math.round(1000f / p99) : 0;
    }

    private static void pollMemoryAndGc(long now) {
        long used;
        long max;
        try {
            MemoryUsage heap = ManagementFactory.getMemoryMXBean().getHeapMemoryUsage();
            used = heap.getUsed();
            max = heap.getMax();
            if (used < 0L) {
                used = 0L;
            }
            if (max <= 0L) {
                max = Runtime.getRuntime().maxMemory();
            }
        } catch (Throwable ignored) {
            Runtime runtime = Runtime.getRuntime();
            used = runtime.totalMemory() - runtime.freeMemory();
            max = runtime.maxMemory();
        }
        float gb = 1024f * 1024f * 1024f;
        memUsedGb = Math.max(0f, used / gb);
        memMaxGb = Math.max(0.1f, max / gb);
        memPercent = max > 0L ? Math.round(used * 100f / max) : 0;

        long total = totalGcCollections();
        if (total >= 0L) {
            if (initialGcTotal < 0L) {
                initialGcTotal = total;
                lastGcAtNanos = now;
            }
            long session = Math.max(0L, total - initialGcTotal);
            if (session > gcCount) {
                lastGcAtNanos = now;
            }
            gcCount = (int) Math.min(Integer.MAX_VALUE, session);
            lastGcSec = Math.max(0L, (now - lastGcAtNanos) / 1000000000L);
        }
    }

    private static long totalGcCollections() {
        try {
            long total = 0L;
            long count = 0L;
            List<GarbageCollectorMXBean> beans = ManagementFactory.getGarbageCollectorMXBeans();
            for (int i = 0; i < beans.size(); i++) {
                long value = beans.get(i).getCollectionCount();
                if (value >= 0L) {
                    total += value;
                    count++;
                }
            }
            return count > 0L ? total : -1L;
        } catch (Throwable ignored) {
            return -1L;
        }
    }

    // ===== 元数据与文件统计 =====

    private static void loadMetadata() {
        metadataLoaded = true;
        try {
            gameDir = new File(property("user.dir", "."));
            try {
                gameDir = gameDir.getCanonicalFile();
            } catch (Throwable ignored) {
                gameDir = gameDir.getAbsoluteFile();
            }
            String instanceId = decodeProperty("ninevoxel.overlay.instanceId", "");
            String versionId = decodeProperty("ninevoxel.overlay.versionId", "");

            File manifest = findInstanceManifest(gameDir);
            String json = manifest != null ? readTextFile(manifest, 131072) : "";
            String name = jsonStringField(json, "name");
            String version = jsonStringField(json, "mcVersion");
            if (version.isEmpty()) {
                version = jsonStringField(json, "versionId");
            }
            if (version.isEmpty()) {
                version = versionId;
            }
            String loader = jsonStringField(json, "loader");
            String loaderVersion = jsonStringField(json, "loaderVersion");

            if (name.isEmpty()) {
                if (!instanceId.isEmpty()) {
                    name = instanceId;
                } else if (gameDir.getName() != null && !".minecraft".equals(gameDir.getName())) {
                    name = gameDir.getName();
                } else {
                    name = "Minecraft 实例";
                }
            }
            instanceName = name;
            mcVersion = version == null ? "" : version;
            loaderLabel = formatLoaderLabel(loader, loaderVersion);

            String decodedAccount = decodeProperty("ninevoxel.overlay.account", "");
            accountName = decodedAccount.isEmpty() ? "离线玩家" : decodedAccount;
            String rawType = decodeProperty("ninevoxel.overlay.accountType", "").toLowerCase(Locale.ROOT);
            // 注意：启动器里离线账号的 userType 是 legacy（见 account.UserTypeLegacy），
            // 只有微软/Mojang 的在线账号才算正版，不能把 legacy 误判为正版。
            if ("msa".equals(rawType) || "mojang".equals(rawType)
                    || "microsoft".equals(rawType) || "premium".equals(rawType)) {
                accountType = "正版账号";
            } else {
                accountType = "离线账号";
            }

            // 真实皮肤头像像素：由启动器裁剪后通过属性传入，缺失时界面退回占位头像。
            skinFace = decodePixelProperty("ninevoxel.overlay.skinFace");
            skinHat = decodePixelProperty("ninevoxel.overlay.skinHat");

            javaVersion = System.getProperty("java.version", "unknown");
            long max = Runtime.getRuntime().maxMemory();
            maxHeapLabel = (max / (1024L * 1024L)) + " MB";
            try {
                List<String> arguments = ManagementFactory.getRuntimeMXBean().getInputArguments();
                StringBuilder argsBuilder = new StringBuilder();
                for (int i = 0; i < arguments.size(); i++) {
                    if (i > 0) {
                        argsBuilder.append(' ');
                    }
                    argsBuilder.append(arguments.get(i));
                }
                jvmArgs = argsBuilder.toString();
            } catch (Throwable ignored) {
                jvmArgs = "";
            }
            gcCollector = detectGcCollector();
            pid = readPid();
            refreshCounts();
        } catch (Throwable ignored) {
            // 元数据失败时保持默认值，界面仍可正常使用。
        }
    }

    private static File findInstanceManifest(File dir) {
        File current = dir;
        for (int depth = 0; depth < 3 && current != null; depth++) {
            File candidate = new File(current, "instance.json");
            if (candidate.isFile()) {
                return candidate;
            }
            current = current.getParentFile();
        }
        return null;
    }

    private static String formatLoaderLabel(String loader, String loaderVersion) {
        if (loader == null || loader.trim().isEmpty()) {
            return "原版";
        }
        String normalized = loader.trim();
        String lower = normalized.toLowerCase(Locale.ROOT);
        if ("vanilla".equals(lower) || "official".equals(lower) || "原版".equals(normalized)) {
            return "原版";
        }
        String pretty;
        if ("fabric".equals(lower)) {
            pretty = "Fabric";
        } else if ("neoforge".equals(lower)) {
            pretty = "NeoForge";
        } else if ("forge".equals(lower)) {
            pretty = "Forge";
        } else if ("quilt".equals(lower)) {
            pretty = "Quilt";
        } else {
            pretty = normalized;
        }
        if (loaderVersion != null && !loaderVersion.trim().isEmpty()) {
            return pretty + " " + loaderVersion.trim();
        }
        return pretty;
    }

    private static String detectGcCollector() {
        try {
            List<GarbageCollectorMXBean> beans = ManagementFactory.getGarbageCollectorMXBeans();
            String first = null;
            for (int i = 0; i < beans.size(); i++) {
                String name = beans.get(i).getName();
                if (name == null || name.isEmpty()) {
                    continue;
                }
                if (first == null) {
                    first = name;
                }
                String lower = name.toLowerCase(Locale.ROOT);
                if (lower.contains("g1")) {
                    return "G1GC";
                }
                if (lower.contains("zgc")) {
                    return "ZGC";
                }
                if (lower.contains("shenandoah")) {
                    return "Shenandoah";
                }
                if (lower.contains("parallel")) {
                    return "ParallelGC";
                }
                if (lower.contains("cms")) {
                    return "CMS";
                }
            }
            return first != null ? first : "GC";
        } catch (Throwable ignored) {
            return "GC";
        }
    }

    private static int readPid() {
        try {
            String name = ManagementFactory.getRuntimeMXBean().getName();
            int at = name.indexOf('@');
            if (at > 0) {
                return Integer.parseInt(name.substring(0, at));
            }
        } catch (Throwable ignored) {
            // 无法解析 PID 时显示 0。
        }
        return 0;
    }

    private static void refreshCountsIfDue(long now) {
        if (now - lastCountsRefreshNanos < 3000000000L) {
            return;
        }
        lastCountsRefreshNanos = now;
        refreshCounts();
    }

    private static void refreshCounts() {
        int screenshots = countFiles(new File(gameDir, "screenshots"), ".png");
        shotsDesc = screenshots > 0 ? screenshots + " 张截图" : "尚无截图";
        int crashes = countFiles(new File(gameDir, "crash-reports"), ".txt");
        crashDesc = crashes > 0 ? crashes + " 份" : "无";
    }

    private static int countFiles(File dir, String suffix) {
        File[] files = dir.listFiles();
        if (files == null) {
            return 0;
        }
        int count = 0;
        for (int i = 0; i < files.length; i++) {
            if (files[i].isFile() && files[i].getName().endsWith(suffix)) {
                count++;
            }
        }
        return count;
    }

    private static String readTextFile(File file, int maxBytes) {
        FileInputStream input = null;
        try {
            input = new FileInputStream(file);
            byte[] buffer = new byte[(int) Math.min(maxBytes, Math.max(0L, file.length()))];
            int offset = 0;
            while (offset < buffer.length) {
                int read = input.read(buffer, offset, buffer.length - offset);
                if (read < 0) {
                    break;
                }
                offset += read;
            }
            return new String(buffer, 0, offset, StandardCharsets.UTF_8);
        } catch (Throwable ignored) {
            return "";
        } finally {
            if (input != null) {
                try {
                    input.close();
                } catch (Throwable ignored) {
                    // 关闭失败无需处理。
                }
            }
        }
    }

    private static String jsonStringField(String json, String key) {
        if (json == null || json.isEmpty()) {
            return "";
        }
        try {
            Pattern pattern = Pattern.compile("\"" + Pattern.quote(key)
                    + "\"\\s*:\\s*\"((?:[^\"\\\\]|\\\\.)*)\"");
            Matcher matcher = pattern.matcher(json);
            if (matcher.find()) {
                return unescapeJson(matcher.group(1));
            }
        } catch (Throwable ignored) {
            // 正则失败按缺失处理。
        }
        return "";
    }

    private static String unescapeJson(String value) {
        if (value == null || value.indexOf('\\') < 0) {
            return value == null ? "" : value;
        }
        StringBuilder builder = new StringBuilder();
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            if (c != '\\' || i + 1 >= value.length()) {
                builder.append(c);
                continue;
            }
            char next = value.charAt(++i);
            switch (next) {
                case '"': builder.append('"'); break;
                case '\\': builder.append('\\'); break;
                case '/': builder.append('/'); break;
                case 'n': builder.append('\n'); break;
                case 'r': builder.append('\r'); break;
                case 't': builder.append('\t'); break;
                case 'u':
                    if (i + 4 < value.length()) {
                        try {
                            builder.append((char) Integer.parseInt(value.substring(i + 1, i + 5), 16));
                            i += 4;
                        } catch (NumberFormatException ignored) {
                            builder.append("\\u");
                        }
                    } else {
                        builder.append("\\u");
                    }
                    break;
                default:
                    builder.append(next);
                    break;
            }
        }
        return builder.toString();
    }

    private static void packUiData(long now, int fbWidth, int fbHeight, int mouseX, int mouseY) {
        uiData.version = VERSION;
        uiData.hotkeyLabel = HOTKEY.label();
        uiData.instanceName = instanceName;
        uiData.mcVersion = mcVersion;
        uiData.loaderLabel = loaderLabel;
        uiData.platformLabel = platformTag;
        uiData.backendLabel = backendLabel;
        uiData.hookLabel = hookLabel;
        uiData.inputCheckDesc = inputCheckDesc;
        uiData.inputCheckOk = inputCheckOk;
        uiData.glDescription = backend != null && backendReady ? backend.describe() : platformTag;
        uiData.gpu = backend != null && backendReady ? backend.gpu() : "未知";
        uiData.javaVersion = javaVersion;
        uiData.maxHeapLabel = maxHeapLabel;
        uiData.gcCollector = gcCollector;
        uiData.jvmArgs = jvmArgs;
        uiData.accountName = accountName;
        uiData.accountType = accountType;
        uiData.skinFace = skinFace;
        uiData.skinHat = skinHat;
        uiData.shotsDesc = shotsDesc;
        uiData.crashDesc = crashDesc;
        uiData.pid = pid;

        uiData.fps = fps;
        uiData.low1 = low1;
        uiData.gcCount = gcCount;
        uiData.memPercent = memPercent;
        uiData.frameMs = frameMs;
        uiData.avgFrameMs = avgFrameMs;
        uiData.memUsedGb = memUsedGb;
        uiData.memMaxGb = memMaxGb;
        uiData.uptimeSeconds = Math.max(0L, (now - START_NANOS) / 1000000000L);
        uiData.startedAtMs = STARTED_AT_MS;
        uiData.lastGcSec = lastGcSec;
        uiData.samples = samples;
        uiData.sampleCount = sampleCount;
        uiData.chartWindowSec = chartWindowSec;

        uiData.activeTab = activeTab;
        uiData.mouseX = mouseX;
        uiData.mouseY = mouseY;

        uiData.hudEnabled = hudEnabled;
        uiData.hudPos = hudPos;
        uiData.hudItemMask = hudItemMask;
        uiData.infoHudEnabled = infoHudEnabled;
        uiData.infoHudPos = infoHudPos;
        uiData.infoHudItemMask = infoHudItemMask;
        uiData.gameAvailable = gameSnapshot.available;
        uiData.gameMode = gameSnapshot.gameMode;
        uiData.gameX = gameSnapshot.x;
        uiData.gameY = gameSnapshot.y;
        uiData.gameZ = gameSnapshot.z;
        uiData.gameDimension = gameSnapshot.dimension;
        uiData.gameFacing = gameSnapshot.facing;
        uiData.gameHealth = gameSnapshot.health;
        uiData.gameMaxHealth = gameSnapshot.maxHealth;
        uiData.gameFood = gameSnapshot.food;
        uiData.gameXp = gameSnapshot.xpLevel;
        uiData.panelAlpha = panelAlpha;
        uiData.uiScaleIndex = uiScaleIndex;

        uiData.modalOpen = modalOpen;
        uiData.modalCrash = modalCrash;
        uiData.modalFilter = modalFilter;
        uiData.modalPath = modalPath;
        uiData.modalLines = modalLines;
        uiData.modalFirstLine = modalFirstLine;
    }

    // ===== 轻提示与工具 =====

    private static void showToast(String text) {
        showToast(text, false);
    }

    private static void showToast(String text, boolean warn) {
        toastText = text;
        toastWarn = warn;
        toastUntilNanos = System.nanoTime() + ACTION_TOAST_NANOS;
    }

    private static OverlayHotkey initHotkey() {
        try {
            String raw = rawProperty("ninevoxel.overlay.hotkey");
            if (raw != null) {
                String decoded;
                try {
                    decoded = URLDecoder.decode(raw.trim(), "UTF-8");
                } catch (Throwable ignored) {
                    decoded = raw.trim();
                }
                OverlayHotkey parsed = OverlayHotkey.parse(decoded);
                if (parsed == null) {
                    parsed = OverlayHotkey.parse(raw.trim());
                }
                if (parsed != null) {
                    return parsed;
                }
            }
        } catch (Throwable ignored) {
            // 回退默认快捷键。
        }
        OverlayHotkey fallback = OverlayHotkey.parse(OverlayHotkey.DEFAULT);
        if (fallback == null) {
            throw new IllegalStateException("invalid default overlay hotkey");
        }
        return fallback;
    }

    private static String platformLogName(int platformKind) {
        if (platformKind == PLATFORM_RENDERPEARL) {
            return "renderpearl-game-renderer";
        }
        if (platformKind == PLATFORM_GLFW) {
            return "lwjgl3-glfw";
        }
        if (platformKind == PLATFORM_SDL) {
            return "lwjgl3-sdl";
        }
        return "lwjgl2-display";
    }

    // ===== RenderPearl 窗口句柄解析 =====

    private static java.lang.reflect.Method rpGetInstance;
    private static java.lang.reflect.Method rpGetWindow;
    private static java.lang.reflect.Method rpWindowHandle;

    private static long resolveRenderPearlWindowHandle() {
        try {
            if (rpGetInstance == null) {
                Class<?> mcClass = loadGameClass("net.minecraft.client.Minecraft");
                Class<?> windowClass = loadGameClass("com.mojang.blaze3d.platform.Window");
                rpGetInstance = mcClass.getMethod("getInstance");
                rpGetWindow = mcClass.getMethod("getWindow");
                rpWindowHandle = windowClass.getMethod("handle");
            }
            Object mc = rpGetInstance.invoke(null);
            if (mc == null) {
                return 0L;
            }
            Object window = rpGetWindow.invoke(mc);
            if (window == null) {
                return 0L;
            }
            return ((Long) rpWindowHandle.invoke(window)).longValue();
        } catch (Throwable ignored) {
            return 0L;
        }
    }

    private static Class<?> loadGameClass(String name) throws ClassNotFoundException {
        ClassLoader loader = Thread.currentThread().getContextClassLoader();
        if (loader != null) {
            try {
                return Class.forName(name, false, loader);
            } catch (ClassNotFoundException ignored) {
                // 回退到当前类加载器。
            }
        }
        return Class.forName(name);
    }

    private static String rawProperty(String key) {
        try {
            return System.getProperty(key);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static String property(String key, String fallback) {
        String value = rawProperty(key);
        if (value == null || value.trim().isEmpty()) {
            return fallback;
        }
        return value.trim();
    }

    private static String decodeProperty(String key, String fallback) {
        String value = rawProperty(key);
        if (value == null || value.trim().isEmpty()) {
            return fallback;
        }
        String trimmed = value.trim();
        try {
            return URLDecoder.decode(trimmed, "UTF-8");
        } catch (Throwable ignored) {
            return trimmed;
        }
    }

    /**
     * 解码启动器传入的 8×8 RGBA 像素：属性值是 URL 编码的 Base64，解码后必须正好 256 字节。
     *
     * @param key 系统属性名
     * @return 256 字节像素；缺失、解码失败或长度不符时返回 null（界面退回占位头像）
     */
    private static byte[] decodePixelProperty(String key) {
        String encoded = decodeProperty(key, "");
        if (encoded.isEmpty()) {
            return null;
        }
        try {
            byte[] decoded = Base64.getDecoder().decode(encoded);
            return decoded.length == 8 * 8 * 4 ? decoded : null;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static int clampInt(int value, int min, int max) {
        if (value < min) {
            return min;
        }
        if (value > max) {
            return max;
        }
        return value;
    }
}
