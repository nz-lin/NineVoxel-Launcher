package com.ninezhou.ninevoxel.overlay;

import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Date;
import java.util.List;
import java.util.Locale;

/**
 * 覆盖层界面：按已确认的原型实现四个页签（会话概览 / 性能状态 / 覆盖设置 / 关于与诊断）、
 * 常驻 HUD、日志 / 崩溃报告弹窗与轻提示。
 *
 * <p>绘制全部翻译成 {@link VertexBatch} 的纯色矩形/线段/三角形与字体图集字形，
 * 不依赖任何 GUI 框架，因此可以在游戏渲染线程里直接构建。界面坐标使用 1000x588
 * 的逻辑面板坐标，由 {@link Painter} 统一换算到当前帧缓冲像素与界面缩放。</p>
 *
 * <p>交互不再在界面里重复计算命中区域：绘制时把可点击矩形登记到 {@link #HITS}，
 * 运行时通过 {@link #hitTest(int, int)} 与 {@link #alphaFromMouseX(int)} 读取上一帧结果，
 * 保证画面与点击区域完全一致。</p>
 *
 * <p>新增中文文案后无需手动维护字符集：构建脚本会把源码里出现的字符自动收进字体图集。</p>
 */
final class OverlayUi {

    // ===== 交互动作编码（与 OverlayRuntime 约定）=====

    static final int ACTION_NONE = 0;
    static final int ACTION_TAB = 1;
    static final int ACTION_CLOSE = 2;
    static final int ACTION_QUICK = 3;
    static final int ACTION_GC = 4;
    static final int ACTION_CHART_WINDOW = 5;
    static final int ACTION_HUD_TOGGLE = 6;
    static final int ACTION_HUD_POS = 7;
    static final int ACTION_HUD_ITEM = 8;
    static final int ACTION_INFO_HUD_ITEM = 16;
    static final int ACTION_ALPHA_SLIDER = 9;
    static final int ACTION_UI_SCALE = 10;
    static final int ACTION_MODAL_CLOSE = 11;
    static final int ACTION_MODAL_FILTER = 12;
    static final int ACTION_MODAL_UP = 13;
    static final int ACTION_MODAL_DOWN = 14;
    static final int ACTION_MODAL_COPY = 15;

    // ===== 页签 / 快捷操作 / HUD 配置 =====

    static final int TAB_OVERVIEW = 0;
    static final int TAB_PERFORMANCE = 1;
    static final int TAB_SETTINGS = 2;
    static final int TAB_ABOUT = 3;

    static final int QUICK_SCREENSHOTS = 0;
    static final int QUICK_LOG = 1;
    static final int QUICK_CRASH = 2;
    static final int QUICK_RELOAD = 3;
    static final int QUICK_COPY_LOG = 4;
    static final int QUICK_GAME_DIR = 5;

    static final int HUD_POS_TOP_LEFT = 0;
    static final int HUD_POS_TOP = 1;
    static final int HUD_POS_TOP_RIGHT = 2;
    static final int HUD_POS_LEFT = 3;
    static final int HUD_POS_RIGHT = 4;
    static final int HUD_POS_BOTTOM_LEFT = 5;
    static final int HUD_POS_BOTTOM = 6;
    static final int HUD_POS_BOTTOM_RIGHT = 7;

    static final int HUD_ITEM_FRAMETIME = 1 << 0;
    static final int HUD_ITEM_LOW1 = 1 << 1;
    static final int HUD_ITEM_MEMORY = 1 << 2;
    static final int HUD_ITEM_UPTIME = 1 << 3;

    static final int INFO_ITEM_COORDS = 1 << 0;
    static final int INFO_ITEM_DIMENSION = 1 << 1;
    static final int INFO_ITEM_FACING = 1 << 2;
    static final int INFO_ITEM_VITALS = 1 << 3;

    static final int HUD_MODULE_PERFORMANCE = 0;
    static final int HUD_MODULE_GAME_INFO = 1;

    static final int[] UI_SCALE_VALUES = {90, 100, 112};
    static final int ALPHA_MIN = 65;
    static final int ALPHA_MAX = 100;

    private static final String[] HUD_POS_LABELS = {
            "左上", "上", "右上", "左", "右", "左下", "下", "右下"
    };

    // ===== 基准配色 =====

    private static final float ACCENT_R = 0.376f;
    private static final float ACCENT_G = 0.690f;
    private static final float ACCENT_B = 1.000f;
    private static final float TEXT_R = 0.965f;
    private static final float TEXT_G = 0.976f;
    private static final float TEXT_B = 0.996f;
    private static final float MUTED_R = 0.788f;
    private static final float MUTED_G = 0.843f;
    private static final float MUTED_B = 0.922f;
    private static final float DIM_R = 0.620f;
    private static final float DIM_G = 0.690f;
    private static final float DIM_B = 0.800f;
    private static final float GREEN_R = 0.478f;
    private static final float GREEN_G = 0.937f;
    private static final float GREEN_B = 0.678f;
    private static final float AMBER_R = 1.000f;
    private static final float AMBER_G = 0.788f;
    private static final float AMBER_B = 0.278f;
    private static final float RED_R = 1.000f;
    private static final float RED_G = 0.522f;
    private static final float RED_B = 0.522f;
    /** 游戏信息 HUD 强调色（紫罗兰），与性能 HUD 的蓝色区分。 */
    private static final float INFO_R = 0.650f;
    private static final float INFO_G = 0.540f;
    private static final float INFO_B = 1.000f;

    private static final String LOG_ELLIPSIS = "...";

    private OverlayUi() {
    }

    // ===== 运行时数据快照 =====

    static final class Data {
        String version = "dev";
        String hotkeyLabel = OverlayHotkey.DEFAULT;
        String instanceName = "Minecraft 实例";
        String mcVersion = "";
        String loaderLabel = "原版";
        String platformLabel = "未识别";
        String backendLabel = "未知";
        String hookLabel = "画面刷新";
        String glDescription = "未知";
        String gpu = "未知";
        String javaVersion = "";
        String maxHeapLabel = "";
        String gcCollector = "GC";
        String jvmArgs = "";
        String accountName = "离线玩家";
        String accountType = "离线账号";
        /** 真实皮肤脸部像素（8×8 RGBA，256 字节）；为 null 时画占位头像。 */
        byte[] skinFace;
        /** 真实皮肤帽子层像素（8×8 RGBA，256 字节）；可为 null。 */
        byte[] skinHat;
        String shotsDesc = "尚无截图";
        String crashDesc = "无";
        boolean inputCheckOk = false;
        String inputCheckDesc = "";
        int pid;

        int fps;
        int low1;
        int gcCount;
        int memPercent;
        float frameMs;
        float avgFrameMs;
        float memUsedGb;
        float memMaxGb;
        long uptimeSeconds;
        long startedAtMs;
        long lastGcSec;
        float[] samples = new float[0];
        int sampleCount;
        int chartWindowSec = 30;

        int activeTab;
        int mouseX = Integer.MIN_VALUE;
        int mouseY = Integer.MIN_VALUE;

        boolean hudEnabled = true;
        int hudPos = HUD_POS_TOP_LEFT;
        int hudItemMask = HUD_ITEM_FRAMETIME | HUD_ITEM_MEMORY;
        boolean infoHudEnabled = true;
        int infoHudPos = HUD_POS_BOTTOM_LEFT;
        int infoHudItemMask = INFO_ITEM_COORDS | INFO_ITEM_DIMENSION | INFO_ITEM_FACING;
        boolean gameAvailable;
        String gameMode = "--";
        double gameX;
        double gameY;
        double gameZ;
        String gameDimension = "";
        String gameFacing = "";
        float gameHealth;
        float gameMaxHealth;
        int gameFood;
        int gameXp;
        int panelAlpha = 92;
        int uiScaleIndex = 1;

        boolean modalOpen;
        boolean modalCrash;
        int modalFilter;
        String modalPath = "";
        List<String> modalLines = new ArrayList<String>();
        int modalFirstLine;
    }

    // ===== 命中区域登记 =====

    private static final class HitTarget {
        final float x;
        final float y;
        final float w;
        final float h;
        final int action;
        final int param;

        HitTarget(float x, float y, float w, float h, int action, int param) {
            this.x = x;
            this.y = y;
            this.w = w;
            this.h = h;
            this.action = action;
            this.param = param;
        }
    }

    private static final ArrayList<HitTarget> HITS = new ArrayList<HitTarget>();
    private static float sliderScreenX;
    private static float sliderScreenW;

    /**
     * 返回鼠标位置对应的 {action, param}；没有命中时返回 null。
     *
     * <p>读取的是上一帧绘制时登记的区域（同一尺寸下布局完全一致）。</p>
     */
    static int[] hitTest(int mouseX, int mouseY) {
        for (int i = HITS.size() - 1; i >= 0; i--) {
            HitTarget hit = HITS.get(i);
            if (mouseX >= hit.x && mouseX <= hit.x + hit.w
                    && mouseY >= hit.y && mouseY <= hit.y + hit.h) {
                return new int[]{hit.action, hit.param};
            }
        }
        return null;
    }

    /** 把透明度滑块上的鼠标横坐标换算成 65-100 的百分比；无效时返回 -1。 */
    static int alphaFromMouseX(int mouseX) {
        if (sliderScreenW <= 0f) {
            return -1;
        }
        float ratio = (mouseX - sliderScreenX) / sliderScreenW;
        if (ratio < 0f) {
            ratio = 0f;
        }
        if (ratio > 1f) {
            ratio = 1f;
        }
        return ALPHA_MIN + Math.round(ratio * (ALPHA_MAX - ALPHA_MIN));
    }

    // ===== Painter：逻辑坐标 -> 实际像素 =====

    private static final class Painter {
        final VertexBatch batch;
        final FontAtlas atlas;
        final float scale;
        float originX;
        float originY;
        final float whiteU;
        final float whiteV;
        boolean interactive = true;

        Painter(VertexBatch batch, FontAtlas atlas, float scale, float originX, float originY) {
            this.batch = batch;
            this.atlas = atlas;
            this.scale = scale;
            this.originX = originX;
            this.originY = originY;
            this.whiteU = atlas.whiteU;
            this.whiteV = atlas.whiteV;
        }

        void setOrigin(float x, float y) {
            this.originX = x;
            this.originY = y;
        }

        float sx(float x) {
            return originX + x * scale;
        }

        float sy(float y) {
            return originY + y * scale;
        }

        void rect(float x, float y, float w, float h, float r, float g, float b, float a) {
            if (w <= 0f || h <= 0f || a <= 0f) {
                return;
            }
            batch.rect(sx(x), sy(y), w * scale, h * scale, r, g, b, a, whiteU, whiteV);
        }

        void border(float x, float y, float w, float h, float thickness,
                    float r, float g, float b, float a) {
            float t = Math.max(0.75f, thickness);
            rect(x, y, w, t, r, g, b, a);
            rect(x, y + h - t, w, t, r, g, b, a);
            rect(x, y + t, t, h - t * 2f, r, g, b, a);
            rect(x + w - t, y + t, t, h - t * 2f, r, g, b, a);
        }

        void card(float x, float y, float w, float h, float bgAlpha, float borderAlpha) {
            // 使用不透明感更强的浅色卡片底，避免在深色面板上几乎看不出层次。
            rect(x, y, w, h, 0.125f, 0.170f, 0.238f, Math.min(1f, 0.78f + bgAlpha * 3f));
            border(x, y, w, h, 1f, 1f, 1f, 1f, Math.min(0.5f, 0.13f + borderAlpha));
        }

        float textWidth(String text, float fontSize) {
            if (text == null || text.isEmpty()) {
                return 0f;
            }
            return atlas.textWidth(text, fontSize / atlas.lineHeight);
        }

        void text(float x, float y, float fontSize, float r, float g, float b, float a, String text) {
            if (text == null || text.isEmpty()) {
                return;
            }
            float glyphScale = (fontSize * scale) / atlas.lineHeight;
            float penX = sx(x);
            float top = sy(y);
            float invWidth = 1f / atlas.texWidth;
            float invHeight = 1f / atlas.texHeight;
            for (int i = 0; i < text.length(); ) {
                int cp = text.codePointAt(i);
                i += Character.charCount(cp);
                FontAtlas.Glyph glyph = atlas.glyph(cp);
                if (glyph == null) {
                    continue;
                }
                if (glyph.w > 0 && glyph.h > 0) {
                    float u0 = glyph.x * invWidth;
                    float v0 = glyph.y * invHeight;
                    float u1 = (glyph.x + glyph.w) * invWidth;
                    float v1 = (glyph.y + glyph.h) * invHeight;
                    batch.texturedRect(penX, top, glyph.w * glyphScale, glyph.h * glyphScale,
                            u0, v0, u1, v1, r, g, b, a);
                }
                penX += glyph.advance * glyphScale;
            }
        }

        void textRight(float rightX, float y, float fontSize, float r, float g, float b, float a,
                       String text) {
            text(rightX - textWidth(text, fontSize), y, fontSize, r, g, b, a, text);
        }

        void textCentered(float centerX, float y, float fontSize, float r, float g, float b,
                          float a, String text) {
            text(centerX - textWidth(text, fontSize) / 2f, y, fontSize, r, g, b, a, text);
        }

        String fit(String text, float fontSize, float maxWidth) {
            if (text == null) {
                return "";
            }
            if (textWidth(text, fontSize) <= maxWidth) {
                return text;
            }
            float ellipsisWidth = textWidth(LOG_ELLIPSIS, fontSize);
            if (maxWidth <= ellipsisWidth) {
                return LOG_ELLIPSIS;
            }
            float width = 0f;
            StringBuilder builder = new StringBuilder();
            for (int i = 0; i < text.length(); ) {
                int cp = text.codePointAt(i);
                i += Character.charCount(cp);
                FontAtlas.Glyph glyph = atlas.glyph(cp);
                float advance = glyph == null ? 0f : glyph.advance * fontSize / atlas.lineHeight;
                if (width + advance + ellipsisWidth > maxWidth) {
                    break;
                }
                builder.appendCodePoint(cp);
                width += advance;
            }
            return builder.append(LOG_ELLIPSIS).toString();
        }

        void textFit(float x, float y, float fontSize, float maxWidth,
                     float r, float g, float b, float a, String text) {
            text(x, y, fontSize, r, g, b, a, fit(text, fontSize, maxWidth));
        }

        void line(float x1, float y1, float x2, float y2, float thickness,
                  float r, float g, float b, float a) {
            batch.line(sx(x1), sy(y1), sx(x2), sy(y2), Math.max(1f, thickness * scale),
                    r, g, b, a, whiteU, whiteV);
        }

        void triangle(float x1, float y1, float x2, float y2, float x3, float y3,
                      float r, float g, float b, float a) {
            batch.triangle(sx(x1), sy(y1), sx(x2), sy(y2), sx(x3), sy(y3),
                    r, g, b, a, whiteU, whiteV);
        }

        void hit(float x, float y, float w, float h, int action, int param) {
            if (!interactive) {
                return;
            }
            HITS.add(new HitTarget(sx(x), sy(y), w * scale, h * scale, action, param));
        }

        boolean isInside(float logicalX, float logicalY, float x, float y, float w, float h) {
            return logicalX >= x && logicalX <= x + w && logicalY >= y && logicalY <= y + h;
        }

        float toLogicalX(int screenX) {
            return (screenX - originX) / scale;
        }

        float toLogicalY(int screenY) {
            return (screenY - originY) / scale;
        }
    }

    // ===== 外部入口 =====

    /**
     * 构建完整面板；若日志弹窗打开，则在面板之上继续绘制弹窗并屏蔽面板点击。
     */
    static void build(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight, Data d) {
        HITS.clear();
        sliderScreenX = 0f;
        sliderScreenW = 0f;

        float userScale = UI_SCALE_VALUES[clampIndex(d.uiScaleIndex)] / 100f;
        float scale = clamp(fbHeight / 720f, 0.65f, 3f) * userScale;
        float fitScale = Math.min((fbWidth - 16f) / 1000f, (fbHeight - 16f) / 588f);
        if (scale > fitScale) {
            scale = fitScale;
        }
        if (scale < 0.45f) {
            scale = 0.45f;
        }
        float panelW = 1000f * scale;
        float panelH = 588f * scale;
        float panelX = (fbWidth - panelW) / 2f;
        float panelY = (fbHeight - panelH) / 2f;

        // 全屏遮罩：适度压暗游戏画面，保证面板文字对比度又不会让整体发黑。
        batch.rect(0f, 0f, fbWidth, fbHeight, 0.02f, 0.03f, 0.05f, 0.28f,
                atlas.whiteU, atlas.whiteV);

        Painter p = new Painter(batch, atlas, scale, panelX, panelY);
        p.interactive = !d.modalOpen;

        float panelAlpha = clampInt(d.panelAlpha, ALPHA_MIN, ALPHA_MAX) / 100f;
        drawPanelChrome(p, d, panelAlpha);
        drawSidebar(p, d);
        switch (d.activeTab) {
            case TAB_OVERVIEW:
                drawOverviewTab(p, d);
                break;
            case TAB_PERFORMANCE:
                drawPerformanceTab(p, d);
                break;
            case TAB_SETTINGS:
                drawSettingsTab(p, d);
                break;
            case TAB_ABOUT:
                drawAboutTab(p, d);
                break;
            default:
                drawOverviewTab(p, d);
                break;
        }

        if (d.modalOpen) {
            drawLogModal(batch, atlas, fbWidth, fbHeight, d);
        }
    }

    /** 常驻 HUD 卡片高度与屏幕边距（逻辑像素）。 */
    private static final float HUD_HEIGHT = 28f;
    private static final float HUD_MARGIN = 14f;
    private static final float HUD_GAP = 6f;
    private static final float HUD_FONT_SIZE = 11.5f;

    /** 构建收起主面板后的常驻 HUD（性能 HUD 与游戏信息 HUD 可独立开关与定位）。 */
    static void buildHud(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight, Data d) {
        boolean showPerf = d.hudEnabled;
        /** 未进入世界（拿不到玩家）时游戏信息 HUD 整体隐藏，不占位也不参与同锚点堆叠。 */
        boolean showInfo = d.infoHudEnabled && d.gameAvailable;
        if (!showPerf && !showInfo) {
            return;
        }
        float userScale = UI_SCALE_VALUES[clampIndex(d.uiScaleIndex)] / 100f;
        float scale = clamp(fbHeight / 720f, 0.75f, 2.5f) * userScale;
        Painter p = new Painter(batch, atlas, scale, 0f, 0f);
        float logicalW = fbWidth / scale;
        float logicalH = fbHeight / scale;

        float perfW = showPerf ? hudWidth(p, d, HUD_FONT_SIZE) : 0f;
        float infoW = showInfo ? infoHudWidth(p, d, HUD_FONT_SIZE) : 0f;
        int perfPos = clampInt(d.hudPos, HUD_POS_TOP_LEFT, HUD_POS_BOTTOM_RIGHT);
        int infoPos = clampInt(d.infoHudPos, HUD_POS_TOP_LEFT, HUD_POS_BOTTOM_RIGHT);

        if (showPerf && showInfo && perfPos == infoPos) {
            // 同一锚点：顶部/底部竖排，左侧/右侧横排；顺序固定为性能 → 游戏信息。
            if (perfPos == HUD_POS_LEFT || perfPos == HUD_POS_RIGHT) {
                float totalW = perfW + HUD_GAP + infoW;
                float startX = perfPos == HUD_POS_LEFT ? HUD_MARGIN : logicalW - HUD_MARGIN - totalW;
                float y = (logicalH - HUD_HEIGHT) / 2f;
                drawHudModuleAt(p, d, true, startX, y, perfW, logicalW, logicalH);
                drawHudModuleAt(p, d, false, startX + perfW + HUD_GAP, y, infoW, logicalW, logicalH);
            } else {
                float totalH = HUD_HEIGHT * 2f + HUD_GAP;
                boolean bottom = isBottomAnchor(perfPos);
                float perfY = bottom ? logicalH - HUD_MARGIN - totalH : HUD_MARGIN;
                float infoY = perfY + HUD_HEIGHT + HUD_GAP;
                drawHudModuleAt(p, d, true, anchorX(perfPos, perfW, logicalW), perfY, perfW, logicalW, logicalH);
                drawHudModuleAt(p, d, false, anchorX(perfPos, infoW, logicalW), infoY, infoW, logicalW, logicalH);
            }
            return;
        }
        if (showPerf) {
            drawHudModuleAt(p, d, true, anchorX(perfPos, perfW, logicalW),
                    anchorY(perfPos, HUD_HEIGHT, logicalH), perfW, logicalW, logicalH);
        }
        if (showInfo) {
            drawHudModuleAt(p, d, false, anchorX(infoPos, infoW, logicalW),
                    anchorY(infoPos, HUD_HEIGHT, logicalH), infoW, logicalW, logicalH);
        }
    }

    private static boolean isTopAnchor(int pos) {
        return pos == HUD_POS_TOP_LEFT || pos == HUD_POS_TOP || pos == HUD_POS_TOP_RIGHT;
    }

    private static boolean isBottomAnchor(int pos) {
        return pos == HUD_POS_BOTTOM_LEFT || pos == HUD_POS_BOTTOM || pos == HUD_POS_BOTTOM_RIGHT;
    }

    private static float anchorX(int pos, float width, float logicalW) {
        if (pos == HUD_POS_TOP_LEFT || pos == HUD_POS_LEFT || pos == HUD_POS_BOTTOM_LEFT) {
            return HUD_MARGIN;
        }
        if (pos == HUD_POS_TOP_RIGHT || pos == HUD_POS_RIGHT || pos == HUD_POS_BOTTOM_RIGHT) {
            return logicalW - HUD_MARGIN - width;
        }
        return (logicalW - width) / 2f;
    }

    private static float anchorY(int pos, float height, float logicalH) {
        if (isTopAnchor(pos)) {
            return HUD_MARGIN;
        }
        if (isBottomAnchor(pos)) {
            return logicalH - HUD_MARGIN - height;
        }
        return (logicalH - height) / 2f;
    }

    private static void drawHudModuleAt(Painter p, Data d, boolean performance,
                                        float x, float y, float width, float logicalW, float logicalH) {
        if (x < 0f) {
            x = 0f;
        }
        if (x + width > logicalW) {
            x = Math.max(0f, logicalW - width);
        }
        if (y < 0f) {
            y = 0f;
        }
        if (y + HUD_HEIGHT > logicalH) {
            y = Math.max(0f, logicalH - HUD_HEIGHT);
        }
        p.setOrigin(x * p.scale, y * p.scale);
        if (performance) {
            drawHudStrip(p, d, 0f, 0f, width, HUD_HEIGHT, 1f, HUD_FONT_SIZE);
        } else {
            drawInfoHudStrip(p, d, 0f, 0f, width, HUD_HEIGHT, 1f, HUD_FONT_SIZE);
        }
    }

    /** 构建覆盖层收起后的短暂提示（不接收鼠标点击，仅键盘重新打开）。 */
    static void buildClosedHint(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight,
                                Data d) {
        float scale = clamp(fbHeight / 720f, 0.75f, 2.5f);
        Painter p = new Painter(batch, atlas, scale, 0f, 0f);
        String prefix = "覆盖层已收起 · 按 ";
        String suffix = " 重新打开";
        float fontSize = 11.5f;
        float width = p.textWidth(prefix, fontSize) + p.textWidth(d.hotkeyLabel, fontSize)
                + p.textWidth(suffix, fontSize) + 28f;
        float height = 30f;
        float logicalW = fbWidth / scale;
        float logicalH = fbHeight / scale;
        float x = (logicalW - width) / 2f;
        float y = logicalH - 94f;
        p.setOrigin(x * scale, y * scale);
        p.rect(0f, 0f, width, height, 0.070f, 0.095f, 0.135f, 0.94f);
        p.border(0f, 0f, width, height, 1f, 1f, 1f, 1f, 0.22f);
        float penX = 14f;
        p.text(penX, 7.5f, fontSize, MUTED_R, MUTED_G, MUTED_B, 1f, prefix);
        penX += p.textWidth(prefix, fontSize);
        p.text(penX, 7.5f, fontSize, ACCENT_R, ACCENT_G, ACCENT_B, 1f, d.hotkeyLabel);
        penX += p.textWidth(d.hotkeyLabel, fontSize);
        p.text(penX, 7.5f, fontSize, MUTED_R, MUTED_G, MUTED_B, 1f, suffix);
    }

    /** 构建顶部轻提示条。 */
    static void buildToast(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight,
                           String text, boolean warn) {
        if (text == null || text.isEmpty()) {
            return;
        }
        float scale = clamp(fbHeight / 720f, 0.75f, 2.5f);
        Painter p = new Painter(batch, atlas, scale, 0f, 0f);
        float logicalW = fbWidth / scale;
        float fontSize = 12f;
        String shown = p.fit(text, fontSize, logicalW - 60f);
        float width = p.textWidth(shown, fontSize) + 32f;
        float height = 32f;
        float x = (logicalW - width) / 2f;
        float y = 18f;
        p.setOrigin(x * scale, y * scale);
        p.rect(0f, 0f, width, height, 0.075f, 0.100f, 0.145f, 0.96f);
        p.border(0f, 0f, width, height, 1f, 1f, 1f, 1f, 0.22f);
        p.rect(0f, 0f, 3f, height, warn ? AMBER_R : ACCENT_R, warn ? AMBER_G : ACCENT_G,
                warn ? AMBER_B : ACCENT_B, 1f);
        p.text(15f, 8f, fontSize, TEXT_R, TEXT_G, TEXT_B, 1f, shown);
    }

    // ===== 面板外框 / 侧栏 =====

    private static void drawPanelChrome(Painter p, Data d, float panelAlpha) {
        p.rect(0f, 0f, 1000f, 588f, 0.086f, 0.116f, 0.168f, panelAlpha);
        p.rect(0f, 0f, 1000f, 2f, ACCENT_R, ACCENT_G, ACCENT_B, 0.70f);
        p.border(0f, 0f, 1000f, 588f, 1f, 1f, 1f, 1f, 0.22f);

        // 顶栏。
        p.rect(0f, 0f, 1000f, 56f, 0.054f, 0.074f, 0.106f, 0.62f);
        p.rect(0f, 55f, 1000f, 1f, 1f, 1f, 1f, 0.14f);
        drawLogo(p, 20f, 15f, 26f);

        String title = "NineVoxel 覆盖层";
        p.text(58f, 16f, 16f, TEXT_R, TEXT_G, TEXT_B, 1f, title);
        float titleWidth = p.textWidth(title, 16f);
        drawTag(p, 58f + titleWidth + 10f, 14.5f, "v" + d.version, ACCENT_R, ACCENT_G, ACCENT_B,
                10.5f, 20f);

        // 关闭按钮。
        float closeW = 132f;
        float closeX = 1000f - 18f - closeW;
        boolean closeHover = p.isInside(p.toLogicalX(d.mouseX), p.toLogicalY(d.mouseY),
                closeX, 12f, closeW, 32f);
        p.rect(closeX, 12f, closeW, 32f, 1f, 1f, 1f, closeHover ? 0.10f : 0.045f);
        p.border(closeX, 12f, closeW, 32f, 1f, 1f, 1f, 1f, closeHover ? 0.24f : 0.12f);
        p.textCentered(closeX + closeW / 2f, 21.5f, 11.5f, TEXT_R, TEXT_G, TEXT_B, 1f,
                "关闭覆盖层  Esc");
        p.hit(closeX, 12f, closeW, 32f, ACTION_CLOSE, 0);

        // 运行状态胶囊。
        String liveText = "游戏运行中 · PID " + d.pid;
        float liveW = p.textWidth(liveText, 10.5f) + 26f;
        float liveX = closeX - 10f - liveW;
        p.rect(liveX, 16f, liveW, 24f, GREEN_R, GREEN_G, GREEN_B, 0.08f);
        p.border(liveX, 16f, liveW, 24f, 1f, GREEN_R, GREEN_G, GREEN_B, 0.22f);
        p.rect(liveX + 10f, 26f, 5f, 5f, GREEN_R, GREEN_G, GREEN_B, 1f);
        p.text(liveX + 20f, 22f, 10.5f, GREEN_R, GREEN_G, GREEN_B, 0.95f, liveText);
    }

    private static void drawLogo(Painter p, float x, float y, float size) {
        p.rect(x, y, size, size, ACCENT_R, ACCENT_G, ACCENT_B, 0.16f);
        p.border(x, y, size, size, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.55f);
        float unit = size / 26f;
        p.rect(x + 5f * unit, y + 5f * unit, 4f * unit, 16f * unit,
                ACCENT_R, ACCENT_G, ACCENT_B, 1f);
        p.rect(x + 17f * unit, y + 5f * unit, 4f * unit, 16f * unit,
                ACCENT_R, ACCENT_G, ACCENT_B, 1f);
        p.rect(x + 9f * unit, y + 8f * unit, 4f * unit, 4f * unit,
                ACCENT_R, ACCENT_G, ACCENT_B, 0.9f);
        p.rect(x + 13f * unit, y + 12.5f * unit, 4f * unit, 4f * unit,
                ACCENT_R, ACCENT_G, ACCENT_B, 0.9f);
    }

    private static void drawTag(Painter p, float x, float y, String label,
                                float r, float g, float b, float fontSize, float height) {
        float w = p.textWidth(label, fontSize) + 14f;
        p.rect(x, y, w, height, r, g, b, 0.11f);
        p.border(x, y, w, height, 1f, r, g, b, 0.26f);
        p.text(x + 7f, y + (height - fontSize) / 2f - 0.5f, fontSize, r, g, b, 1f, label);
    }

    private static void drawSidebar(Painter p, Data d) {
        p.rect(0f, 56f, 202f, 532f, 0.064f, 0.088f, 0.128f, 0.62f);
        p.rect(201f, 56f, 1f, 532f, 1f, 1f, 1f, 0.13f);
        p.text(22f, 72f, 9.5f, DIM_R, DIM_G, DIM_B, 1f, "NINEVOXEL");

        String[] menu = {"会话概览", "性能状态", "覆盖设置", "关于与诊断"};
        float logicalMouseX = p.toLogicalX(d.mouseX);
        float logicalMouseY = p.toLogicalY(d.mouseY);
        for (int i = 0; i < menu.length; i++) {
            float rowY = 92f + i * 44f;
            float rowX = 12f;
            float rowW = 178f;
            float rowH = 40f;
            boolean active = d.activeTab == i;
            boolean hover = p.isInside(logicalMouseX, logicalMouseY, rowX, rowY, rowW, rowH);
            if (active) {
                p.rect(rowX, rowY, rowW, rowH, ACCENT_R, ACCENT_G, ACCENT_B, 0.22f);
                p.border(rowX, rowY, rowW, rowH, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.42f);
                p.rect(0f, rowY, 3f, rowH, ACCENT_R, ACCENT_G, ACCENT_B, 1f);
            } else if (hover) {
                p.rect(rowX, rowY, rowW, rowH, 1f, 1f, 1f, 0.085f);
            }
            float markR = active ? ACCENT_R : DIM_R;
            float markG = active ? ACCENT_G : DIM_G;
            float markB = active ? ACCENT_B : DIM_B;
            p.rect(rowX + 12f, rowY + 16f, 7f, 7f, markR, markG, markB, active ? 1f : 0.85f);
            p.text(rowX + 28f, rowY + 12f, 13f,
                    active ? TEXT_R : MUTED_R, active ? TEXT_G : MUTED_G,
                    active ? TEXT_B : MUTED_B, 1f, menu[i]);
            if (i == TAB_PERFORMANCE) {
                p.textRight(rowX + rowW - 10f, rowY + 14f, 10f, GREEN_R, GREEN_G, GREEN_B,
                        0.95f, String.valueOf(d.fps));
            } else if (i == TAB_SETTINGS) {
                boolean anyHud = d.hudEnabled || d.infoHudEnabled;
                p.rect(rowX + rowW - 17f, rowY + 16f, 7f, 7f,
                        anyHud ? GREEN_R : DIM_R, anyHud ? GREEN_G : DIM_G,
                        anyHud ? GREEN_B : DIM_B, 0.95f);
            }
            p.hit(rowX, rowY, rowW, rowH, ACTION_TAB, i);
        }

        // 底部快捷键与鼠标状态。
        float boxX = 12f;
        float boxY = 512f;
        float boxW = 178f;
        float boxH = 64f;
        p.rect(boxX, boxY, boxW, boxH, 1f, 1f, 1f, 0.055f);
        p.border(boxX, boxY, boxW, boxH, 1f, 1f, 1f, 1f, 0.15f);
        p.text(boxX + 10f, boxY + 10f, 10.5f, DIM_R, DIM_G, DIM_B, 1f, "开关面板");
        p.textRight(boxX + boxW - 10f, boxY + 9f, 10.5f, ACCENT_R, ACCENT_G, ACCENT_B, 1f,
                p.fit(d.hotkeyLabel, 10.5f, 104f));
        p.rect(boxX + 10f, boxY + 31f, boxW - 20f, 1f, 1f, 1f, 1f, 0.12f);
        p.text(boxX + 10f, boxY + 40f, 10.5f, DIM_R, DIM_G, DIM_B, 1f, "鼠标状态");
        p.textRight(boxX + boxW - 10f, boxY + 40f, 10.5f, GREEN_R, GREEN_G, GREEN_B, 1f,
                "已释放");
    }

    // ===== 页签一：会话概览 =====

    private static void drawOverviewTab(Painter p, Data d) {
        float x = 224f;
        float y = 74f;
        float w = 752f;

        // 实例横幅。
        float bannerH = 76f;
        p.rect(x, y, w, bannerH, 0.145f, 0.215f, 0.330f, 0.78f);
        p.border(x, y, w, bannerH, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.36f);
        p.rect(x, y, 3f, bannerH, ACCENT_R, ACCENT_G, ACCENT_B, 0.95f);
        drawInstanceCube(p, x + 18f, y + 16f, 44f);

        String name = p.fit(d.instanceName, 17f, w - 76f - 190f);
        p.text(x + 76f, y + 13f, 17f, TEXT_R, TEXT_G, TEXT_B, 1f, name);
        drawTag(p, x + 76f + p.textWidth(name, 17f) + 8f, y + 15f, "隔离核心",
                ACCENT_R, ACCENT_G, ACCENT_B, 10f, 19f);

        float metaX = x + 76f;
        metaX += drawSmallTag(p, metaX, y + 43f,
                d.mcVersion.isEmpty() ? "版本未知" : "MC " + d.mcVersion);
        metaX += 6f + drawSmallTag(p, metaX + 6f, y + 43f, d.loaderLabel);
        drawSmallTag(p, metaX + 6f, y + 43f, d.platformLabel);

        // 账号区域。
        float avatarX = x + w - 18f - 36f;
        drawAvatar(p, avatarX, y + 20f, 36f, d);
        p.textRight(avatarX - 10f, y + 21f, 12.5f, TEXT_R, TEXT_G, TEXT_B, 1f,
                p.fit(d.accountName, 12.5f, 118f));
        boolean online = d.accountType.indexOf("正版") >= 0;
        p.textRight(avatarX - 10f, y + 41f, 10.5f,
                online ? GREEN_R : AMBER_R, online ? GREEN_G : AMBER_G, online ? GREEN_B : AMBER_B,
                1f, d.accountType);

        // 指标卡片。
        float metricsY = y + bannerH + 12f;
        float gap = 12f;
        float w2 = (w - gap * 2f) / 3.2f;
        float w1 = w2 * 1.2f;
        float w3 = w - gap * 2f - w1 - w2;
        float metricsH = 112f;
        drawFpsCard(p, d, x, metricsY, w1, metricsH);
        drawMemoryCard(p, d, x + w1 + gap, metricsY, w2, metricsH);
        drawUptimeCard(p, d, x + w1 + w2 + gap * 2f, metricsY, w3, metricsH);

        // 快捷操作。
        float titleY = metricsY + metricsH + 16f;
        p.text(x, titleY, 14f, TEXT_R, TEXT_G, TEXT_B, 1f, "快捷操作");
        p.textRight(x + w, titleY + 3f, 10.5f, DIM_R, DIM_G, DIM_B, 1f, "点击不会穿透到游戏画面");

        String[] labels = {"截图目录", "查看实时日志", "崩溃报告", "重载资源包", "复制最新日志", "打开游戏目录"};
        String[] descs = {
                "screenshots · " + d.shotsDesc,
                "latest.log · 实时跟踪",
                "crash-reports · " + d.crashDesc,
                "在游戏内按 F3+T",
                "粘贴到聊天或工单",
                ".minecraft",
        };
        String[] icons = {"截", "志", "崩", "刷", "复", "开"};
        float gridY = titleY + 26f;
        float gapX = 10f;
        float tileW = (w - gapX * 2f) / 3f;
        float tileH = 54f;
        float gapY = 10f;
        float logicalMouseX = p.toLogicalX(d.mouseX);
        float logicalMouseY = p.toLogicalY(d.mouseY);
        for (int i = 0; i < 6; i++) {
            int col = i % 3;
            int row = i / 3;
            float tx = x + col * (tileW + gapX);
            float ty = gridY + row * (tileH + gapY);
            boolean hover = p.isInside(logicalMouseX, logicalMouseY, tx, ty, tileW, tileH);
            p.rect(tx, ty, tileW, tileH, hover ? ACCENT_R : 0.145f, hover ? ACCENT_G : 0.190f,
                    hover ? ACCENT_B : 0.260f, hover ? 0.30f : 0.70f);
            p.border(tx, ty, tileW, tileH, 1f, hover ? ACCENT_R : 1f,
                    hover ? ACCENT_G : 1f, hover ? ACCENT_B : 1f, hover ? 0.62f : 0.16f);
            p.rect(tx + 10f, ty + 11f, 32f, 32f, 1f, 1f, 1f, 0.075f);
            p.border(tx + 10f, ty + 11f, 32f, 32f, 1f, 1f, 1f, 1f, 0.18f);
            p.textCentered(tx + 26f, ty + 19f, 13f, ACCENT_R, ACCENT_G, ACCENT_B, 1f, icons[i]);
            p.text(tx + 52f, ty + 10f, 12f, TEXT_R, TEXT_G, TEXT_B, 1f, labels[i]);
            p.textFit(tx + 52f, ty + 29f, 9.8f, tileW - 60f, DIM_R, DIM_G, DIM_B, 1f, descs[i]);
            p.hit(tx, ty, tileW, tileH, ACTION_QUICK, i);
        }

        p.textFit(x, gridY + tileH * 2f + gapY + 16f, 10.5f, w,
                DIM_R, DIM_G, DIM_B, 1f,
                "常驻信息可在「覆盖设置」中调整；快捷键在启动器设置里修改。");
    }

    private static float drawSmallTag(Painter p, float x, float y, String label) {
        float fs = 10.5f;
        float h = 20f;
        float w = p.textWidth(label, fs) + 14f;
        p.rect(x, y, w, h, 1f, 1f, 1f, 0.08f);
        p.border(x, y, w, h, 1f, 1f, 1f, 1f, 0.20f);
        p.text(x + 7f, y + 5f, fs, MUTED_R, MUTED_G, MUTED_B, 1f, label);
        return w;
    }

    private static void drawInstanceCube(Painter p, float x, float y, float size) {
        p.rect(x, y, size, size, 0.16f, 0.20f, 0.27f, 1f);
        p.border(x, y, size, size, 1f, 1f, 1f, 1f, 0.22f);
        float pad = 4f;
        float inner = size - pad * 2f;
        float topH = inner * 0.30f;
        float leftW = inner * 0.55f;
        p.rect(x + pad, y + pad, inner, topH, 0.35f, 0.68f, 0.32f, 1f);
        p.rect(x + pad, y + pad + topH, leftW, inner - topH, 0.43f, 0.30f, 0.20f, 1f);
        p.rect(x + pad + leftW, y + pad + topH, inner - leftW, inner - topH,
                0.53f, 0.38f, 0.25f, 1f);
        p.rect(x + pad, y + pad + topH, inner, 2f, 0f, 0f, 0f, 0.22f);
    }

    private static void drawAvatar(Painter p, float x, float y, float size, Data d) {
        p.rect(x, y, size, size, 0.18f, 0.28f, 0.38f, 1f);
        if (d != null && d.skinFace != null && d.skinFace.length == 8 * 8 * 4) {
            // 启动器已裁剪好当前账号的真实皮肤像素：先画基础脸部，再叠帽子层。
            drawSkinLayer(p, x, y, size, d.skinFace);
            if (d.skinHat != null && d.skinHat.length == 8 * 8 * 4) {
                drawSkinLayer(p, x, y, size, d.skinHat);
            }
            p.border(x, y, size, size, 1f, 1f, 1f, 1f, 0.22f);
            return;
        }
        // 无皮肤数据（离线账号或抓取失败）：保留原像素占位头像。
        p.border(x, y, size, size, 1f, 1f, 1f, 1f, 0.22f);
        float u = size / 12f;
        p.rect(x + 2f * u, y + 1f * u, 8f * u, 3f * u, 0.16f, 0.12f, 0.10f, 1f);
        p.rect(x + 3f * u, y + 5f * u, 1.6f * u, 1.6f * u, 0.10f, 0.14f, 0.20f, 1f);
        p.rect(x + 7.4f * u, y + 5f * u, 1.6f * u, 1.6f * u, 0.10f, 0.14f, 0.20f, 1f);
        p.rect(x + 4.5f * u, y + 8.5f * u, 3f * u, 0.9f * u, 0.12f, 0.18f, 0.24f, 1f);
    }

    /**
     * 把一层 8×8 RGBA 像素按格绘制到 size×size 区域。
     *
     * <p>像素按非预乘 RGBA 解释（与启动器裁剪输出一致）；全透明像素直接跳过，
     * 半透明像素以 alpha 参与混合，因此帽子层能正确叠在脸部之上。</p>
     */
    private static void drawSkinLayer(Painter p, float x, float y, float size, byte[] pixels) {
        float cell = size / 8f;
        for (int row = 0; row < 8; row++) {
            for (int col = 0; col < 8; col++) {
                int offset = (row * 8 + col) * 4;
                int alpha = pixels[offset + 3] & 0xFF;
                if (alpha == 0) {
                    continue;
                }
                float r = (pixels[offset] & 0xFF) / 255f;
                float g = (pixels[offset + 1] & 0xFF) / 255f;
                float b = (pixels[offset + 2] & 0xFF) / 255f;
                p.rect(x + col * cell, y + row * cell, cell, cell, r, g, b, alpha / 255f);
            }
        }
    }

    private static void drawFpsCard(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 12f, y + 11f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "实时帧率");
        p.textRight(x + w - 12f, y + 12f, 10f, DIM_R, DIM_G, DIM_B, 1f, "实时");

        String fpsText = String.valueOf(d.fps);
        p.text(x + 12f, y + 30f, 30f, GREEN_R, GREEN_G, GREEN_B, 1f, fpsText);
        p.text(x + 12f + p.textWidth(fpsText, 30f) + 5f, y + 48f, 11f,
                DIM_R, DIM_G, DIM_B, 1f, "FPS");

        float plotX = x + 12f;
        float plotY = y + 66f;
        float plotW = w - 24f;
        float plotH = 22f;
        drawSparkline(p, d, plotX, plotY, plotW, plotH);

        p.text(x + 12f, y + 94f, 10.5f, DIM_R, DIM_G, DIM_B, 1f,
                String.format(Locale.ROOT, "%.1f ms / 帧", d.frameMs));
        boolean spiky = d.frameMs > 16.7f || d.avgFrameMs > 16.7f;
        p.textRight(x + w - 12f, y + 94f, 10.5f,
                spiky ? AMBER_R : GREEN_R, spiky ? AMBER_G : GREEN_G, spiky ? AMBER_B : GREEN_B,
                1f, spiky ? "偶发卡顿" : "画面稳定");
    }

    private static void drawSparkline(Painter p, Data d, float x, float y, float w, float h) {
        p.rect(x, y, w, h, 1f, 1f, 1f, 0.03f);
        int count = Math.min(d.sampleCount, 70);
        if (count < 2) {
            return;
        }
        float maxMs = 16.7f;
        int start = d.sampleCount - count;
        for (int i = 0; i < count; i++) {
            float value = d.samples[(start + i) % d.samples.length];
            if (value > maxMs) {
                maxMs = value;
            }
        }
        maxMs = Math.max(maxMs * 1.15f, 20f);
        float stepX = w / (count - 1);
        float prevX = x;
        float prevY = y + h - clampFloat(d.samples[start % d.samples.length] / maxMs, 0f, 1f) * h;
        for (int i = 1; i < count; i++) {
            float value = d.samples[(start + i) % d.samples.length];
            float px = x + i * stepX;
            float py = y + h - clampFloat(value / maxMs, 0f, 1f) * h;
            p.triangle(prevX, prevY, px, py, px, y + h, ACCENT_R, ACCENT_G, ACCENT_B, 0.16f);
            p.triangle(prevX, prevY, px, y + h, prevX, y + h, ACCENT_R, ACCENT_G, ACCENT_B, 0.16f);
            p.line(prevX, prevY, px, py, 1.2f, ACCENT_R, ACCENT_G, ACCENT_B, 0.92f);
            prevX = px;
            prevY = py;
        }
    }

    private static void drawMemoryCard(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 12f, y + 11f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "游戏内存");

        String gcLabel = "回收内存";
        float gcW = p.textWidth(gcLabel, 10f) + 14f;
        float gcX = x + w - 12f - gcW;
        boolean hover = p.isInside(p.toLogicalX(d.mouseX), p.toLogicalY(d.mouseY), gcX, y + 7f, gcW, 20f);
        p.rect(gcX, y + 7f, gcW, 20f, ACCENT_R, ACCENT_G, ACCENT_B, hover ? 0.18f : 0.08f);
        p.border(gcX, y + 7f, gcW, 20f, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.30f);
        p.text(gcX + 7f, y + 12f, 10f, ACCENT_R, ACCENT_G, ACCENT_B, 1f, gcLabel);
        p.hit(gcX, y + 7f, gcW, 20f, ACTION_GC, 0);

        p.textFit(x + 12f, y + 32f, 19f, w - 24f, TEXT_R, TEXT_G, TEXT_B, 1f,
                String.format(Locale.ROOT, "%.2f / %.1f GB", d.memUsedGb, d.memMaxGb));
        float barX = x + 12f;
        float barY = y + 63f;
        float barW = w - 24f;
        float ratio = d.memMaxGb > 0f ? clampFloat(d.memUsedGb / d.memMaxGb, 0f, 1f) : 0f;
        p.rect(barX, barY, barW, 5f, 1f, 1f, 1f, 0.09f);
        p.rect(barX, barY, barW * ratio, 5f, ACCENT_R, ACCENT_G, ACCENT_B, 0.95f);

        boolean high = d.memPercent >= 85;
        p.textFit(x + 12f, y + 79f, 10f, w - 66f, DIM_R, DIM_G, DIM_B, 1f,
                d.gcCollector + " · " + d.lastGcSec + "s 前回收");
        p.textRight(x + w - 12f, y + 79f, 10f,
                high ? AMBER_R : GREEN_R, high ? AMBER_G : GREEN_G, high ? AMBER_B : GREEN_B,
                1f, d.memPercent + "%");
    }

    private static void drawUptimeCard(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 12f, y + 11f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "已运行时长");
        String elapsed = formatDuration(d.uptimeSeconds);
        p.textFit(x + 12f, y + 34f, 23f, w - 24f, TEXT_R, TEXT_G, TEXT_B, 1f, elapsed);
        String started = new SimpleDateFormat("HH:mm:ss", Locale.ROOT).format(new Date(d.startedAtMs));
        p.text(x + 12f, y + 82f, 10.5f, DIM_R, DIM_G, DIM_B, 1f, "启动于 " + started);
    }

    // ===== 页签二：性能状态 =====

    private static void drawPerformanceTab(Painter p, Data d) {
        float x = 224f;
        float y = 74f;
        float w = 752f;

        float gap = 10f;
        float cardW = (w - gap * 3f) / 4f;
        float statH = 60f;
        drawStatCard(p, x, y, cardW, statH, "当前 FPS", String.valueOf(d.fps),
                GREEN_R, GREEN_G, GREEN_B);
        drawStatCard(p, x + (cardW + gap), y, cardW, statH, "1% Low", String.valueOf(d.low1),
                TEXT_R, TEXT_G, TEXT_B);
        drawStatCard(p, x + (cardW + gap) * 2f, y, cardW, statH, "平均帧时间",
                String.format(Locale.ROOT, "%.1f ms", d.avgFrameMs), TEXT_R, TEXT_G, TEXT_B);
        drawStatCard(p, x + (cardW + gap) * 3f, y, cardW, statH, "GC 次数",
                String.valueOf(d.gcCount), ACCENT_R, ACCENT_G, ACCENT_B);

        float chartY = y + statH + 12f;
        float chartH = 226f;
        drawFrameChart(p, d, x, chartY, w, chartH);

        float detailY = chartY + chartH + 12f;
        float detailH = 568f - detailY;
        float detailW = (w - 12f) / 2f;
        drawRuntimeCard(p, d, x, detailY, detailW, detailH);
        drawRenderCard(p, d, x + detailW + 12f, detailY, detailW, detailH);
    }

    private static void drawStatCard(Painter p, float x, float y, float w, float h, String label,
                                     String value, float vr, float vg, float vb) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 12f, y + 10f, 10.5f, MUTED_R, MUTED_G, MUTED_B, 1f, label);
        p.textFit(x + 12f, y + 29f, 21f, w - 24f, vr, vg, vb, 1f, value);
    }

    private static void drawFrameChart(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 14f, y + 12f, 12.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "帧时间曲线");
        String windowLabel = (d.chartWindowSec == 60 ? "60" : "30") + " 秒";
        p.text(x + 14f + p.textWidth("帧时间曲线", 12.5f) + 10f, y + 14f, 10.5f,
                DIM_R, DIM_G, DIM_B, 1f,
                "近 " + windowLabel + " · 虚线为 60 FPS (16.7ms) 基准");

        // 30 秒 / 60 秒切换。
        float segW = 50f;
        float segH = 22f;
        float segY = y + 10f;
        float segX = x + w - 14f - (segW * 2f + 4f);
        drawSegmentButton(p, segX, segY, segW, segH, "30 秒", d.chartWindowSec != 60,
                ACTION_CHART_WINDOW, 30);
        drawSegmentButton(p, segX + segW + 4f, segY, segW, segH, "60 秒", d.chartWindowSec == 60,
                ACTION_CHART_WINDOW, 60);

        float plotX = x + 44f;
        float plotY = y + 44f;
        float plotW = w - 60f;
        float plotH = h - 72f;
        float plotBottom = plotY + plotH;
        float plotRight = plotX + plotW;
        float maxMs = 40f;

        // 绘制横纵网格与 Y 轴刻度。
        float[] gridValues = {0f, 8.3f, 16.7f, 25f, 33.3f, 40f};
        for (int i = 0; i < gridValues.length; i++) {
            float ms = gridValues[i];
            float gy = plotBottom - ms / maxMs * plotH;
            if (Math.abs(ms - 16.7f) < 0.05f) {
                drawDashedLine(p, plotX, gy, plotRight, gy, GREEN_R, GREEN_G, GREEN_B, 0.34f);
                p.textRight(plotX - 6f, gy - 5f, 9f, GREEN_R, GREEN_G, GREEN_B, 0.95f, "16.7");
            } else {
                p.rect(plotX, gy, plotW, 1f, 1f, 1f, 1f, 0.055f);
                if (ms == 0f) {
                    p.textRight(plotX - 6f, gy - 5f, 9f, DIM_R, DIM_G, DIM_B, 1f, "0");
                } else if (ms == 8.3f) {
                    p.textRight(plotX - 6f, gy - 5f, 9f, DIM_R, DIM_G, DIM_B, 1f, "8");
                } else if (ms == 33.3f) {
                    p.textRight(plotX - 6f, gy - 5f, 9f, DIM_R, DIM_G, DIM_B, 1f, "33");
                }
            }
        }

        // 数据区。
        int windowSamples = (d.chartWindowSec == 60 ? 60 : 30) * 10;
        int available = Math.min(d.sampleCount, windowSamples);
        int start = d.sampleCount - available;
        int baseSlot = windowSamples - available;
        float prevX = 0f;
        float prevY = 0f;
        boolean hasPrev = false;
        for (int i = 0; i < available; i++) {
            float ms = clampFloat(d.samples[(start + i) % d.samples.length], 0f, maxMs);
            float px = plotX + (float) (baseSlot + i) / (windowSamples - 1f) * plotW;
            float py = plotBottom - ms / maxMs * plotH;
            if (hasPrev) {
                p.triangle(prevX, prevY, px, py, px, plotBottom, ACCENT_R, ACCENT_G, ACCENT_B, 0.15f);
                p.triangle(prevX, prevY, px, plotBottom, prevX, plotBottom,
                        ACCENT_R, ACCENT_G, ACCENT_B, 0.15f);
                float peak = Math.max(ms, d.samples[(start + i - 1) % d.samples.length]);
                float lr = ACCENT_R;
                float lg = ACCENT_G;
                float lb = ACCENT_B;
                if (peak > 25f) {
                    lr = RED_R;
                    lg = RED_G;
                    lb = RED_B;
                } else if (peak > 16.7f) {
                    lr = AMBER_R;
                    lg = AMBER_G;
                    lb = AMBER_B;
                }
                p.line(prevX, prevY, px, py, 1.5f, lr, lg, lb, 0.95f);
            }
            prevX = px;
            prevY = py;
            hasPrev = true;
        }

        // X 轴时间标签。
        String[] labels = d.chartWindowSec == 60
                ? new String[]{"-60s", "-45s", "-30s", "-15s", "现在"}
                : new String[]{"-30s", "-20s", "-10s", "现在"};
        float labelY = plotBottom + 8f;
        for (int i = 0; i < labels.length; i++) {
            float fraction = (float) i / (labels.length - 1f);
            float lx = plotX + fraction * plotW;
            if (i == 0) {
                p.text(lx, labelY, 9f, DIM_R, DIM_G, DIM_B, 1f, labels[i]);
            } else if (i == labels.length - 1) {
                p.textRight(lx, labelY, 9f, DIM_R, DIM_G, DIM_B, 1f, labels[i]);
            } else {
                p.textCentered(lx, labelY, 9f, DIM_R, DIM_G, DIM_B, 1f, labels[i]);
            }
        }

        // 悬停十字线与提示。
        float mouseLX = p.toLogicalX(d.mouseX);
        float mouseLY = p.toLogicalY(d.mouseY);
        if (available > 1 && mouseLX >= plotX && mouseLX <= plotRight
                && mouseLY >= plotY && mouseLY <= plotBottom) {
            float fraction = (mouseLX - plotX) / plotW;
            int slot = Math.round(fraction * (windowSamples - 1));
            int sampleIndex = start + (slot - baseSlot);
            if (sampleIndex >= start && sampleIndex < d.sampleCount) {
                float ms = clampFloat(d.samples[sampleIndex % d.samples.length], 0f, maxMs);
                float hx = plotX + (float) (slot) / (windowSamples - 1f) * plotW;
                float hy = plotBottom - ms / maxMs * plotH;
                p.rect(hx, plotY, 1f, plotH, 1f, 1f, 1f, 0.22f);
                p.rect(hx - 3f, hy - 3f, 6f, 6f, ACCENT_R, ACCENT_G, ACCENT_B, 1f);
                String line1 = String.format(Locale.ROOT, "帧时间  %.1f ms", ms);
                String line2 = String.format(Locale.ROOT, "约 %d FPS · %.1f 秒前",
                        ms > 0.01f ? Math.round(1000f / ms) : 0,
                        (d.sampleCount - 1 - sampleIndex) / 10f);
                float tipW = 132f;
                float tipH = 42f;
                float tipX = hx + 10f;
                if (tipX + tipW > plotRight) {
                    tipX = hx - 10f - tipW;
                }
                float tipY = Math.max(plotY, Math.min(plotBottom - tipH, hy - tipH / 2f));
                p.rect(tipX, tipY, tipW, tipH, 0.075f, 0.100f, 0.145f, 0.98f);
                p.border(tipX, tipY, tipW, tipH, 1f, 1f, 1f, 1f, 0.28f);
                p.text(tipX + 9f, tipY + 8f, 10.5f, TEXT_R, TEXT_G, TEXT_B, 1f, line1);
                p.text(tipX + 9f, tipY + 24f, 9.5f, MUTED_R, MUTED_G, MUTED_B, 1f, line2);
            }
        }
    }

    private static void drawDashedLine(Painter p, float x1, float y1, float x2, float y2,
                                       float r, float g, float b, float a) {
        float x = x1;
        while (x < x2) {
            float end = Math.min(x2, x + 4.5f);
            p.line(x, y1, end, y2, 1.1f, r, g, b, a);
            x += 8f;
        }
    }

    private static void drawSegmentButton(Painter p, float x, float y, float w, float h,
                                          String label, boolean active, int action, int param) {
        if (active) {
            p.rect(x, y, w, h, ACCENT_R, ACCENT_G, ACCENT_B, 0.24f);
            p.border(x, y, w, h, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.58f);
            p.textCentered(x + w / 2f, y + 6f, 10.5f, ACCENT_R, ACCENT_G, ACCENT_B, 1f, label);
        } else {
            p.rect(x, y, w, h, 1f, 1f, 1f, 0.07f);
            p.border(x, y, w, h, 1f, 1f, 1f, 1f, 0.18f);
            p.textCentered(x + w / 2f, y + 6f, 10.5f, MUTED_R, MUTED_G, MUTED_B, 1f, label);
        }
        p.hit(x, y, w, h, action, param);
    }

    private static void drawRuntimeCard(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 14f, y + 12f, 12.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "Java 环境");

        String gcLabel = "回收内存";
        float gcW = p.textWidth(gcLabel, 10f) + 14f;
        p.rect(x + w - 14f - gcW, y + 8f, gcW, 20f, ACCENT_R, ACCENT_G, ACCENT_B, 0.08f);
        p.border(x + w - 14f - gcW, y + 8f, gcW, 20f, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.30f);
        p.text(x + w - 14f - gcW + 7f, y + 13f, 10f, ACCENT_R, ACCENT_G, ACCENT_B, 1f, gcLabel);
        p.hit(x + w - 14f - gcW, y + 8f, gcW, 20f, ACTION_GC, 0);

        float rowY = y + 40f;
        drawKeyValueRow(p, x, rowY, w, "Java 版本", d.javaVersion);
        drawKeyValueRow(p, x, rowY + 28f, w, "堆内存上限", d.maxHeapLabel);
        drawKeyValueRow(p, x, rowY + 56f, w, "内存回收方式", d.gcCollector);
        drawKeyValueRow(p, x, rowY + 84f, w, "运行参数", d.jvmArgs);
        p.text(x + 14f, y + h - 18f, 9.5f, DIM_R, DIM_G, DIM_B, 0.9f, "内存数据每 0.25 秒刷新");
    }

    private static void drawRenderCard(Painter p, Data d, float x, float y, float w, float h) {
        p.card(x, y, w, h, 0.032f, 0.08f);
        p.text(x + 14f, y + 12f, 12.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "画面与悬浮层");
        float rowY = y + 40f;
        drawKeyValueRow(p, x, rowY, w, "画面渲染", d.glDescription);
        drawKeyValueRow(p, x, rowY + 28f, w, "显示方式", d.backendLabel);
        drawKeyValueRow(p, x, rowY + 56f, w, "GPU", d.gpu);
        drawKeyValueRow(p, x, rowY + 84f, w, "运行方式", "启动器内置组件");
        p.text(x + 14f, y + h - 18f, 9.5f, DIM_R, DIM_G, DIM_B, 0.9f, "每帧绘制，不依赖 Forge / Fabric");
    }

    private static void drawKeyValueRow(Painter p, float x, float y, float w, String key, String value) {
        p.text(x + 14f, y, 10.5f, DIM_R, DIM_G, DIM_B, 1f, key);
        p.textFit(x + 112f, y, 10.5f, w - 126f, TEXT_R, TEXT_G, TEXT_B, 1f, value);
    }

    // ===== 页签三：覆盖设置 =====

    private static void drawSettingsTab(Painter p, Data d) {
        float x = 224f;
        float y = 74f;
        float w = 752f;
        float logicalMouseX = p.toLogicalX(d.mouseX);
        float logicalMouseY = p.toLogicalY(d.mouseY);

        // 卡片 1：常驻 HUD（性能 / 游戏信息）。
        float card1Y = y;
        float card1H = 238f;
        p.card(x, card1Y, w, card1H, 0.032f, 0.08f);
        p.text(x + 16f, card1Y + 12f, 13f, TEXT_R, TEXT_G, TEXT_B, 1f, "常驻 HUD");
        p.textFit(x + 16f, card1Y + 31f, 10.5f, w - 32f, DIM_R, DIM_G, DIM_B, 1f,
                "两个 HUD 可独立开关与选择位置；同位置时自动上下或左右排布；修改自动保存");

        // 性能 HUD。
        float perfHeaderY = card1Y + 52f;
        p.text(x + 16f, perfHeaderY, 11.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "性能 HUD");
        drawHudSwitch(p, logicalMouseX, logicalMouseY, x + w - 16f - 38f, perfHeaderY - 3f,
                d.hudEnabled, HUD_MODULE_PERFORMANCE);

        float perfPosY = card1Y + 77f;
        p.text(x + 16f, perfPosY + 4f, 11f, MUTED_R, MUTED_G, MUTED_B, 1f, "位置");
        drawHudPosSelector(p, x + w - 16f, perfPosY, d.hudPos, HUD_MODULE_PERFORMANCE);

        float perfItemsY = card1Y + 105f;
        p.text(x + 16f, perfItemsY + 4f, 11f, MUTED_R, MUTED_G, MUTED_B, 1f, "显示指标");
        drawChipRow(p, x, perfItemsY, w, logicalMouseX, logicalMouseY,
                new String[]{"FPS", "帧时间", "1% Low", "内存", "时长"},
                new int[]{0, HUD_ITEM_FRAMETIME, HUD_ITEM_LOW1, HUD_ITEM_MEMORY, HUD_ITEM_UPTIME},
                d.hudItemMask, ACTION_HUD_ITEM);

        p.rect(x + 16f, card1Y + 138f, w - 32f, 1f, 1f, 1f, 1f, 0.09f);

        // 游戏信息 HUD。
        float infoHeaderY = card1Y + 148f;
        p.text(x + 16f, infoHeaderY, 11.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "游戏信息 HUD");
        drawHudSwitch(p, logicalMouseX, logicalMouseY, x + w - 16f - 38f, infoHeaderY - 3f,
                d.infoHudEnabled, HUD_MODULE_GAME_INFO);

        float infoPosY = card1Y + 173f;
        p.text(x + 16f, infoPosY + 4f, 11f, MUTED_R, MUTED_G, MUTED_B, 1f, "位置");
        drawHudPosSelector(p, x + w - 16f, infoPosY, d.infoHudPos, HUD_MODULE_GAME_INFO);

        float infoItemsY = card1Y + 201f;
        p.text(x + 16f, infoItemsY + 4f, 11f, MUTED_R, MUTED_G, MUTED_B, 1f, "显示字段");
        drawChipRow(p, x, infoItemsY, w, logicalMouseX, logicalMouseY,
                new String[]{"模式", "坐标", "维度", "朝向", "状态"},
                new int[]{0, INFO_ITEM_COORDS, INFO_ITEM_DIMENSION, INFO_ITEM_FACING, INFO_ITEM_VITALS},
                d.infoHudItemMask, ACTION_INFO_HUD_ITEM);

        // 卡片 2：面板不透明度与界面缩放。
        float card2Y = card1Y + card1H + 12f;
        float card2H = 132f;
        p.card(x, card2Y, w, card2H, 0.032f, 0.08f);
        p.text(x + 16f, card2Y + 16f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "面板背景不透明度");
        String alphaLabel = d.panelAlpha + "%";
        p.textRight(x + w - 16f, card2Y + 15f, 11.5f, ACCENT_R, ACCENT_G, ACCENT_B, 1f, alphaLabel);
        float sliderW = 190f;
        float sliderX = x + w - 16f - 42f - 12f - sliderW;
        float sliderY = card2Y + 23f;
        float sliderRatio = (clampInt(d.panelAlpha, ALPHA_MIN, ALPHA_MAX) - ALPHA_MIN)
                / (float) (ALPHA_MAX - ALPHA_MIN);
        p.rect(sliderX, sliderY - 2f, sliderW, 4f, 1f, 1f, 1f, 0.13f);
        p.rect(sliderX, sliderY - 2f, sliderW * sliderRatio, 4f,
                ACCENT_R, ACCENT_G, ACCENT_B, 0.95f);
        float thumbX = sliderX + sliderW * sliderRatio;
        p.rect(thumbX - 5f, sliderY - 7f, 10f, 14f, ACCENT_R, ACCENT_G, ACCENT_B, 1f);
        p.border(thumbX - 5f, sliderY - 7f, 10f, 14f, 1f, 1f, 1f, 1f, 0.45f);
        p.hit(sliderX - 8f, sliderY - 14f, sliderW + 16f, 28f, ACTION_ALPHA_SLIDER, 0);
        sliderScreenX = p.sx(sliderX);
        sliderScreenW = sliderW * p.scale;

        float scaleRowY = card2Y + 74f;
        p.text(x + 16f, scaleRowY + 5f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "界面缩放");
        String[] scaleLabels = {"90%", "100%", "112%"};
        float scaleBtnW = 60f;
        float scaleGap = 4f;
        float scaleX = x + w - 16f - (scaleBtnW * 3f + scaleGap * 2f);
        for (int i = 0; i < 3; i++) {
            drawSegmentButton(p, scaleX + i * (scaleBtnW + scaleGap), scaleRowY, scaleBtnW, 24f,
                    scaleLabels[i], clampIndex(d.uiScaleIndex) == i, ACTION_UI_SCALE, i);
        }
        p.textFit(x + 16f, card2Y + card2H - 22f, 10f, w - 32f, DIM_R, DIM_G, DIM_B, 1f,
                "即时生效，修改会自动保存，下次启动游戏时恢复。");

        // 卡片 3：只读快捷键提示（绑定入口已移到启动器设置）。
        float card3Y = card2Y + card2H + 12f;
        float card3H = 86f;
        p.card(x, card3Y, w, card3H, 0.032f, 0.08f);
        p.text(x + 16f, card3Y + 13f, 11.5f, MUTED_R, MUTED_G, MUTED_B, 1f, "打开 / 收起覆盖层");
        float hotkeyW = p.textWidth(d.hotkeyLabel, 11f) + 18f;
        float hotkeyX = x + w - 16f - hotkeyW;
        p.rect(hotkeyX, card3Y + 9f, hotkeyW, 23f, 1f, 1f, 1f, 0.05f);
        p.border(hotkeyX, card3Y + 9f, hotkeyW, 23f, 1f, 1f, 1f, 1f, 0.14f);
        p.textCentered(hotkeyX + hotkeyW / 2f, card3Y + 15f, 11f, TEXT_R, TEXT_G, TEXT_B, 1f,
                d.hotkeyLabel);
        p.textFit(x + 16f, card3Y + 34f, 10f, w - 32f, DIM_R, DIM_G, DIM_B, 1f,
                "快捷键在启动器「设置 → 运行与启动 → 游戏内覆盖」中修改。");
        p.rect(x + 16f, card3Y + 55f, w - 32f, 1f, 1f, 1f, 1f, 0.06f);
        p.text(x + 16f, card3Y + 63f, 11f, MUTED_R, MUTED_G, MUTED_B, 1f,
                "关闭面板 / 退出日志弹窗");
        float escW = p.textWidth("Esc", 11f) + 18f;
        float escX = x + w - 16f - escW;
        p.rect(escX, card3Y + 57f, escW, 23f, 1f, 1f, 1f, 0.05f);
        p.border(escX, card3Y + 57f, escW, 23f, 1f, 1f, 1f, 1f, 0.14f);
        p.textCentered(escX + escW / 2f, card3Y + 63f, 11f, TEXT_R, TEXT_G, TEXT_B, 1f, "Esc");
    }

    private static void drawHudSwitch(Painter p, float logicalMouseX, float logicalMouseY,
                                      float x, float y, boolean on, int module) {
        boolean hover = p.isInside(logicalMouseX, logicalMouseY, x, y, 38f, 21f);
        p.rect(x, y, 38f, 21f,
                on ? ACCENT_R : 1f, on ? ACCENT_G : 1f, on ? ACCENT_B : 1f,
                on ? 0.85f : (hover ? 0.14f : 0.09f));
        p.border(x, y, 38f, 21f, 1f, 1f, 1f, 1f, on ? 0.28f : 0.16f);
        float knobX = x + (on ? 19f : 3f);
        p.rect(knobX, y + 3f, 15f, 15f, 1f, 1f, 1f, on ? 0.96f : 0.55f);
        p.hit(x, y, 38f, 21f, ACTION_HUD_TOGGLE, module);
    }

    private static void drawHudPosSelector(Painter p, float rightX, float y, int selected, int module) {
        float btnW = 40f;
        float gap = 4f;
        int count = HUD_POS_LABELS.length;
        float totalW = btnW * count + gap * (count - 1);
        float startX = rightX - totalW;
        for (int i = 0; i < count; i++) {
            drawSegmentButton(p, startX + i * (btnW + gap), y, btnW, 23f,
                    HUD_POS_LABELS[i], selected == i, ACTION_HUD_POS, module * 8 + i);
        }
    }

    private static void drawChipRow(Painter p, float cardX, float y, float cardW,
                                    float logicalMouseX, float logicalMouseY,
                                    String[] labels, int[] bits, int mask, int action) {
        float[] widths = new float[labels.length];
        float totalW = 0f;
        for (int i = 0; i < labels.length; i++) {
            widths[i] = p.textWidth(labels[i], 10f) + 16f;
            totalW += widths[i] + (i > 0 ? 6f : 0f);
        }
        float chipX = cardX + cardW - 16f - totalW;
        for (int i = 0; i < labels.length; i++) {
            boolean locked = i == 0;
            boolean active = locked || (mask & bits[i]) != 0;
            boolean hover = !locked && p.isInside(logicalMouseX, logicalMouseY,
                    chipX, y, widths[i], 23f);
            p.rect(chipX, y, widths[i], 23f,
                    active ? ACCENT_R : 1f, active ? ACCENT_G : 1f, active ? ACCENT_B : 1f,
                    active ? (hover ? 0.24f : 0.16f) : (hover ? 0.09f : 0.035f));
            p.border(chipX, y, widths[i], 23f, 1f,
                    active ? ACCENT_R : 1f, active ? ACCENT_G : 1f, active ? ACCENT_B : 1f,
                    active ? 0.46f : (hover ? 0.22f : 0.10f));
            p.textCentered(chipX + widths[i] / 2f, y + 6f, 10f,
                    active ? ACCENT_R : MUTED_R, active ? ACCENT_G : MUTED_G,
                    active ? ACCENT_B : MUTED_B, 1f, labels[i]);
            if (!locked) {
                p.hit(chipX, y, widths[i], 23f, action, bits[i]);
            }
            chipX += widths[i] + 6f;
        }
    }

    // ===== 页签四：关于与诊断 =====

    private static void drawAboutTab(Painter p, Data d) {
        float x = 224f;
        float y = 74f;
        float w = 752f;

        float heroH = 66f;
        p.rect(x, y, w, heroH, 0.145f, 0.215f, 0.330f, 0.72f);
        p.border(x, y, w, heroH, 1f, ACCENT_R, ACCENT_G, ACCENT_B, 0.36f);
        drawLogo(p, x + 16f, y + 16f, 34f);
        String title = "NineVoxel 游戏内覆盖层";
        p.text(x + 62f, y + 13f, 15f, TEXT_R, TEXT_G, TEXT_B, 1f, title);
        drawTag(p, x + 62f + p.textWidth(title, 15f) + 10f, y + 13f, "v" + d.version,
                ACCENT_R, ACCENT_G, ACCENT_B, 10f, 19f);
        p.textFit(x + 62f, y + 38f, 10.5f, w - 78f, DIM_R, DIM_G, DIM_B, 1f,
                "启动器内置悬浮层 · 每帧绘制 · 不依赖 Forge / Fabric");

        float sectionY = y + heroH + 14f;
        p.text(x, sectionY, 12.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "运行环境自检");
        p.textRight(x + w, sectionY + 2f, 10.5f, DIM_R, DIM_G, DIM_B, 1f, "面板没有弹出时先看这里");

        float checkY = sectionY + 22f;
        float rowH = 36f;
        float checkH = rowH * 5f + 8f;
        p.card(x, checkY, w, checkH, 0.032f, 0.08f);

        String[] names = {"悬浮层加载", "画面接入", "鼠标与键盘", "界面字体", "画面渲染"};
        String[] descs = {
                "已随游戏启动加载",
                d.hookLabel + " 每帧绘制中",
                d.inputCheckDesc,
                "界面字体已就绪",
                d.glDescription,
        };
        String[] statuses = {"正常", "正常", d.inputCheckOk ? "正常" : "部分生效", "正常", "正常"};
        boolean[] oks = {true, true, d.inputCheckOk, true, true};

        for (int i = 0; i < names.length; i++) {
            float rowY = checkY + 4f + i * rowH;
            if (i > 0) {
                p.rect(x + 12f, rowY, w - 24f, 1f, 1f, 1f, 1f, 0.06f);
            }
            float r = oks[i] ? GREEN_R : AMBER_R;
            float g = oks[i] ? GREEN_G : AMBER_G;
            float b = oks[i] ? GREEN_B : AMBER_B;
            p.rect(x + 16f, rowY + 16f, 6f, 6f, r, g, b, 1f);
            p.text(x + 30f, rowY + 11f, 11.5f, TEXT_R, TEXT_G, TEXT_B, 1f, names[i]);
            p.textFit(x + 176f, rowY + 12f, 10.3f, w - 176f - 94f, MUTED_R, MUTED_G, MUTED_B, 1f,
                    descs[i]);
            float pillW = p.textWidth(statuses[i], 10f) + 16f;
            float pillX = x + w - 16f - pillW;
            p.rect(pillX, rowY + 8f, pillW, 20f, r, g, b, 0.10f);
            p.border(pillX, rowY + 8f, pillW, 20f, 1f, r, g, b, 0.25f);
            p.textCentered(pillX + pillW / 2f, rowY + 13f, 10f, r, g, b, 1f, statuses[i]);
        }

        float noteY = checkY + checkH + 16f;
        p.text(x, noteY, 10.5f, DIM_R, DIM_G, DIM_B, 1f,
                "诊断信息只会写入本地日志，不会上传任何数据。");
        p.text(x, noteY + 18f, 10.5f, DIM_R, DIM_G, DIM_B, 1f,
                "快捷键在启动器设置中修改；关闭面板按 Esc。");
    }

    // ===== HUD 绘制 =====

    private static float hudWidth(Painter p, Data d, float fontSize) {
        float width = 10f + 21f + 8f;
        width += p.textWidth(String.valueOf(d.fps), fontSize) + 3f
                + p.textWidth("FPS", fontSize * 0.86f);
        if ((d.hudItemMask & HUD_ITEM_FRAMETIME) != 0) {
            width += 11f + p.textWidth(String.format(Locale.ROOT, "%.1f ms", d.frameMs), fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_LOW1) != 0) {
            width += 11f + p.textWidth(d.low1 + " Low", fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_MEMORY) != 0) {
            width += 11f + p.textWidth("内存 " + String.format(Locale.ROOT, "%.1fG", d.memUsedGb), fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_UPTIME) != 0) {
            width += 11f + p.textWidth(formatDuration(d.uptimeSeconds), fontSize);
        }
        width += 10f;
        return width;
    }

    private static String[] infoHudSegments(Data d) {
        if (!d.gameAvailable) {
            return new String[0];
        }
        ArrayList<String> segments = new ArrayList<String>();
        segments.add(d.gameMode == null || d.gameMode.isEmpty() ? "--" : d.gameMode);
        if ((d.infoHudItemMask & INFO_ITEM_COORDS) != 0) {
            // 与 F3 调试屏一致：X/Z 保留 3 位小数、Y 保留 5 位小数，不做整数取整。
            segments.add(String.format(Locale.ROOT, "XYZ %.3f / %.5f / %.3f",
                    d.gameX, d.gameY, d.gameZ));
        }
        if ((d.infoHudItemMask & INFO_ITEM_DIMENSION) != 0) {
            segments.add(d.gameDimension == null || d.gameDimension.isEmpty() ? "--" : d.gameDimension);
        }
        if ((d.infoHudItemMask & INFO_ITEM_FACING) != 0) {
            segments.add(d.gameFacing == null || d.gameFacing.isEmpty() ? "--" : d.gameFacing);
        }
        if ((d.infoHudItemMask & INFO_ITEM_VITALS) != 0) {
            segments.add(String.format(Locale.ROOT, "生命 %d/%d · 饥饿 %d · Lv %d",
                    Math.round(d.gameHealth), Math.round(d.gameMaxHealth), d.gameFood, d.gameXp));
        }
        return segments.toArray(new String[0]);
    }

    private static float infoHudWidth(Painter p, Data d, float fontSize) {
        String[] segments = infoHudSegments(d);
        String separator = " · ";
        float width = 10f + 21f + 8f;
        for (int i = 0; i < segments.length; i++) {
            if (i > 0) {
                width += p.textWidth(separator, fontSize);
            }
            width += p.textWidth(segments[i], fontSize);
        }
        width += 10f;
        return width;
    }

    private static void drawHudStrip(Painter p, Data d, float x, float y, float w, float h,
                                     float alpha, float fontSize) {
        p.rect(x, y, w, h, 0.036f, 0.050f, 0.072f, 0.92f * alpha + (1f - alpha) * 0.2f);
        p.border(x, y, w, h, 1f, 1f, 1f, 1f, 0.22f * alpha);
        p.rect(x, y, 2.5f, h, ACCENT_R, ACCENT_G, ACCENT_B, alpha);
        drawHudContent(p, d, x + 10f, y + (h - fontSize) / 2f - 1f, alpha, fontSize);
    }

    private static void drawInfoHudStrip(Painter p, Data d, float x, float y, float w, float h,
                                         float alpha, float fontSize) {
        p.rect(x, y, w, h, 0.040f, 0.048f, 0.078f, 0.92f * alpha + (1f - alpha) * 0.2f);
        p.border(x, y, w, h, 1f, 1f, 1f, 1f, 0.22f * alpha);
        p.rect(x, y, 2.5f, h, INFO_R, INFO_G, INFO_B, alpha);
        drawInfoHudContent(p, d, x + 10f, y + (h - fontSize) / 2f - 1f, alpha, fontSize);
    }

    private static void drawHudContent(Painter p, Data d, float x, float y, float alpha,
                                       float fontSize) {
        p.rect(x, y - 1f, 21f, fontSize + 5f, ACCENT_R, ACCENT_G, ACCENT_B, alpha * 0.95f);
        p.textCentered(x + 10.5f, y + 1.5f, fontSize * 0.82f,
                0.035f, 0.06f, 0.10f, alpha, "NV");
        float penX = x + 21f + 8f;

        String fpsText = String.valueOf(d.fps);
        p.text(penX, y, fontSize, GREEN_R, GREEN_G, GREEN_B, alpha, fpsText);
        penX += p.textWidth(fpsText, fontSize) + 3f;
        String fpsUnit = "FPS";
        p.text(penX, y + 1f, fontSize * 0.86f, MUTED_R, MUTED_G, MUTED_B, alpha * 0.9f, fpsUnit);
        penX += p.textWidth(fpsUnit, fontSize * 0.86f);

        if ((d.hudItemMask & HUD_ITEM_FRAMETIME) != 0) {
            penX += 11f;
            String text = String.format(Locale.ROOT, "%.1f ms", d.frameMs);
            p.text(penX, y, fontSize, TEXT_R, TEXT_G, TEXT_B, alpha, text);
            penX += p.textWidth(text, fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_LOW1) != 0) {
            penX += 11f;
            String text = d.low1 + " Low";
            p.text(penX, y, fontSize, TEXT_R, TEXT_G, TEXT_B, alpha, text);
            penX += p.textWidth(text, fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_MEMORY) != 0) {
            penX += 11f;
            String text = "内存 " + String.format(Locale.ROOT, "%.1fG", d.memUsedGb);
            p.text(penX, y, fontSize, MUTED_R, MUTED_G, MUTED_B, alpha, text);
            penX += p.textWidth(text, fontSize);
        }
        if ((d.hudItemMask & HUD_ITEM_UPTIME) != 0) {
            penX += 11f;
            String text = formatDuration(d.uptimeSeconds);
            p.text(penX, y, fontSize, MUTED_R, MUTED_G, MUTED_B, alpha, text);
        }
    }

    private static void drawInfoHudContent(Painter p, Data d, float x, float y, float alpha,
                                           float fontSize) {
        if (!d.gameAvailable) {
            return;
        }
        p.rect(x, y - 1f, 21f, fontSize + 5f, INFO_R, INFO_G, INFO_B, alpha * 0.95f);
        p.textCentered(x + 10.5f, y + 1.5f, fontSize * 0.82f,
                0.035f, 0.05f, 0.10f, alpha, "NV");
        float penX = x + 21f + 8f;
        String[] segments = infoHudSegments(d);
        String separator = " · ";
        for (int i = 0; i < segments.length; i++) {
            if (i > 0) {
                p.text(penX, y, fontSize, DIM_R, DIM_G, DIM_B, alpha * 0.85f, separator);
                penX += p.textWidth(separator, fontSize);
            }
            String text = segments[i];
            float r;
            float g;
            float b;
            if (i == 0) {
                r = INFO_R;
                g = INFO_G;
                b = INFO_B;
            } else if (text.startsWith("生命")) {
                r = MUTED_R;
                g = MUTED_G;
                b = MUTED_B;
            } else {
                r = TEXT_R;
                g = TEXT_G;
                b = TEXT_B;
            }
            p.text(penX, y, fontSize, r, g, b, alpha, text);
            penX += p.textWidth(text, fontSize);
        }
    }

    // ===== 日志 / 崩溃报告弹窗 =====

    /** 当前帧高与缩放下弹窗正文能容纳的行数（运行时用于自动跟随末尾与分页）。 */
    static int logLineCapacity(int fbWidth, int fbHeight) {
        float ms = clamp(fbHeight / 720f, 0.75f, 2.5f);
        float logicalW = Math.min(860f, fbWidth / ms - 40f);
        float logicalH = Math.min(540f, fbHeight / ms - 30f);
        if (logicalW < 320f) {
            logicalW = 320f;
        }
        if (logicalH < 220f) {
            logicalH = 220f;
        }
        float bodyH = logicalH - 92f - 16f - 16f;
        return Math.max(3, (int) Math.floor(bodyH / 17.5f));
    }

    private static void drawLogModal(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight,
                                     Data d) {
        batch.rect(0f, 0f, fbWidth, fbHeight, 0.012f, 0.022f, 0.040f, 0.46f,
                atlas.whiteU, atlas.whiteV);
        float ms = clamp(fbHeight / 720f, 0.75f, 2.5f);
        float logicalW = Math.min(860f, fbWidth / ms - 40f);
        float logicalH = Math.min(540f, fbHeight / ms - 30f);
        if (logicalW < 320f) {
            logicalW = 320f;
        }
        if (logicalH < 220f) {
            logicalH = 220f;
        }
        float actualW = logicalW * ms;
        float actualH = logicalH * ms;
        float originX = (fbWidth - actualW) / 2f;
        float originY = (fbHeight - actualH) / 2f;
        Painter p = new Painter(batch, atlas, ms, originX, originY);
        p.interactive = true;
        float mouseLX = p.toLogicalX(d.mouseX);
        float mouseLY = p.toLogicalY(d.mouseY);

        p.rect(0f, 0f, logicalW, logicalH, 0.090f, 0.120f, 0.176f, 0.990f);
        p.border(0f, 0f, logicalW, logicalH, 1f, 1f, 1f, 1f, 0.24f);
        p.rect(0f, 0f, logicalW, 2f, ACCENT_R, ACCENT_G, ACCENT_B, 0.85f);

        String title = d.modalCrash ? "崩溃报告" : "实时日志";
        p.text(18f, 14f, 14f, TEXT_R, TEXT_G, TEXT_B, 1f, title);
        float pathX = 18f + p.textWidth(title, 14f) + 12f;
        p.textFit(pathX, 17f, 10f, logicalW - pathX - 118f, DIM_R, DIM_G, DIM_B, 1f, d.modalPath);

        float closeW = 88f;
        float closeX = logicalW - 14f - closeW;
        boolean closeHover = p.isInside(mouseLX, mouseLY, closeX, 10f, closeW, 26f);
        p.rect(closeX, 10f, closeW, 26f, 1f, 1f, 1f, closeHover ? 0.16f : 0.07f);
        p.border(closeX, 10f, closeW, 26f, 1f, 1f, 1f, 1f, closeHover ? 0.34f : 0.18f);
        p.textCentered(closeX + closeW / 2f, 17.5f, 10.5f, TEXT_R, TEXT_G, TEXT_B, 1f, "关闭 Esc");
        p.hit(closeX, 10f, closeW, 26f, ACTION_MODAL_CLOSE, 0);

        // 工具栏。
        float toolbarY = 48f;
        p.rect(0f, toolbarY, logicalW, 44f, 1f, 1f, 1f, 0.04f);
        p.rect(0f, toolbarY, logicalW, 1f, 1f, 1f, 1f, 0.11f);
        p.rect(0f, toolbarY + 43f, logicalW, 1f, 1f, 1f, 1f, 0.12f);

        if (!d.modalCrash) {
            String[] filters = {"ALL", "INFO", "WARN", "ERROR"};
            float fx = 14f;
            for (int i = 0; i < filters.length; i++) {
                float fw = p.textWidth(filters[i], 10f) + 18f;
                boolean active = clampInt(d.modalFilter, 0, 3) == i;
                boolean hover = p.isInside(mouseLX, mouseLY, fx, toolbarY + 10f, fw, 24f);
                p.rect(fx, toolbarY + 10f, fw, 24f,
                        active ? ACCENT_R : 1f, active ? ACCENT_G : 1f, active ? ACCENT_B : 1f,
                        active ? 0.24f : (hover ? 0.14f : 0.065f));
                p.border(fx, toolbarY + 10f, fw, 24f, 1f,
                        active ? ACCENT_R : 1f, active ? ACCENT_G : 1f, active ? ACCENT_B : 1f,
                        active ? 0.58f : 0.17f);
                p.textCentered(fx + fw / 2f, toolbarY + 16.5f, 10f,
                        active ? ACCENT_R : MUTED_R, active ? ACCENT_G : MUTED_G,
                        active ? ACCENT_B : MUTED_B, 1f, filters[i]);
                p.hit(fx, toolbarY + 10f, fw, 24f, ACTION_MODAL_FILTER, i);
                fx += fw + 5f;
            }
        } else {
            p.text(16f, toolbarY + 16f, 10f, DIM_R, DIM_G, DIM_B, 1f,
                    "显示文件开头，按「下翻」继续");
        }

        float btnW = 48f;
        float btnH = 24f;
        float btnY = toolbarY + 10f;
        float btnX = logicalW - 14f - (btnW * 3f + 6f * 2f);
        drawModalButton(p, btnX, btnY, btnW, btnH, "复制", true, ACTION_MODAL_COPY, 0,
                mouseLX, mouseLY);
        boolean canDown = d.modalFirstLine + logLineCapacity(fbWidth, fbHeight) < d.modalLines.size();
        boolean canUp = d.modalFirstLine > 0;
        drawModalButton(p, btnX + btnW + 6f, btnY, btnW, btnH, "下翻", canDown, ACTION_MODAL_DOWN, 0,
                mouseLX, mouseLY);
        drawModalButton(p, btnX + (btnW + 6f) * 2f, btnY, btnW, btnH, "上翻", canUp, ACTION_MODAL_UP, 0,
                mouseLX, mouseLY);

        // 正文。
        float bodyX = 0f;
        float bodyY = 92f;
        float bodyW = logicalW;
        float bodyH = logicalH - bodyY - 16f;
        p.rect(0f, bodyY, bodyW, bodyH, 0.018f, 0.028f, 0.044f, 0.60f);
        p.rect(14f, bodyY, bodyW - 28f, 1f, 1f, 1f, 1f, 0.10f);

        int capacity = logLineCapacity(fbWidth, fbHeight);
        if (d.modalLines.isEmpty()) {
            String emptyText = (!d.modalCrash && d.modalFilter > 0)
                    ? "当前筛选下没有匹配的日志" : "暂无日志内容";
            p.textCentered(bodyW / 2f, bodyY + bodyH / 2f - 8f, 12f,
                    DIM_R, DIM_G, DIM_B, 1f, emptyText);
        } else {
            int first = clampInt(d.modalFirstLine, 0, Math.max(0, d.modalLines.size() - 1));
            int last = Math.min(d.modalLines.size(), first + capacity);
            float lineY = bodyY + 10f;
            for (int i = first; i < last; i++) {
                drawLogLine(p, 14f, lineY, bodyW - 28f, d.modalLines.get(i), d.modalCrash);
                lineY += 17.5f;
            }
            // 底部行号提示。
            String pageText = String.format(Locale.ROOT, "第 %d-%d 行 / 共 %d 行%s",
                    first + 1, last, d.modalLines.size(),
                    (!d.modalCrash && first + capacity >= d.modalLines.size()) ? " · 自动跟随最新" : "");
            p.textRight(bodyW - 14f, logicalH - 15f, 9f, DIM_R, DIM_G, DIM_B, 0.8f, pageText);
        }
    }

    private static void drawModalButton(Painter p, float x, float y, float w, float h,
                                        String label, boolean enabled, int action, int param,
                                        float mouseLX, float mouseLY) {
        boolean hover = enabled && p.isInside(mouseLX, mouseLY, x, y, w, h);
        p.rect(x, y, w, h, 1f, 1f, 1f, enabled ? (hover ? 0.17f : 0.075f) : 0.025f);
        p.border(x, y, w, h, 1f, 1f, 1f, 1f, enabled ? (hover ? 0.36f : 0.19f) : 0.07f);
        p.textCentered(x + w / 2f, y + 6.5f, 10f,
                enabled ? TEXT_R : DIM_R, enabled ? TEXT_G : DIM_G, enabled ? TEXT_B : DIM_B,
                enabled ? 1f : 0.55f, label);
        if (enabled) {
            p.hit(x, y, w, h, action, param);
        }
    }

    private static void drawLogLine(Painter p, float x, float y, float maxWidth, String line,
                                    boolean crash) {
        if (line == null) {
            return;
        }
        String shown = p.fit(line, 10.8f, maxWidth);
        if (crash) {
            boolean error = shown.indexOf("Exception") >= 0 || shown.indexOf("Error") >= 0
                    || shown.indexOf("FATAL") >= 0;
            p.text(x, y, 10.8f, error ? RED_R : MUTED_R, error ? RED_G : MUTED_G,
                    error ? RED_B : MUTED_B, 1f, shown);
            return;
        }
        // 行格式为 `[时间] [线程/级别]: 正文`，级别标签不是第一个方括号里的时间戳；
        // 先解析出级别，再把前缀（时间 + 线程/级别标签）整体着色。
        String level = OverlayRuntime.gameLogLevel(shown);
        if (!level.isEmpty()) {
            float r = MUTED_R;
            float g = MUTED_G;
            float b = MUTED_B;
            if ("ERROR".equals(level) || "FATAL".equals(level)) {
                r = RED_R;
                g = RED_G;
                b = RED_B;
            } else if ("WARN".equals(level)) {
                r = AMBER_R;
                g = AMBER_G;
                b = AMBER_B;
            } else if ("INFO".equals(level)) {
                r = GREEN_R;
                g = GREEN_G;
                b = GREEN_B;
            }
            int levelAt = shown.indexOf(level);
            int tagEnd = levelAt >= 0 ? shown.indexOf(']', levelAt) : -1;
            if (tagEnd > 0) {
                String prefix = shown.substring(0, tagEnd + 1);
                p.text(x, y, 10.8f, r, g, b, 0.92f, prefix);
                String rest = shown.substring(tagEnd + 1);
                p.text(x + p.textWidth(prefix, 10.8f), y, 10.8f, TEXT_R, TEXT_G, TEXT_B, 0.95f, rest);
            } else {
                p.text(x, y, 10.8f, r, g, b, 0.95f, shown);
            }
        } else {
            p.text(x, y, 10.8f, MUTED_R, MUTED_G, MUTED_B, 0.95f, shown);
        }
    }

    // ===== 工具函数 =====

    private static String formatDuration(long totalSeconds) {
        if (totalSeconds < 0) {
            totalSeconds = 0;
        }
        long hours = totalSeconds / 3600;
        long minutes = (totalSeconds % 3600) / 60;
        long seconds = totalSeconds % 60;
        return String.format(Locale.ROOT, "%02d:%02d:%02d", hours, minutes, seconds);
    }

    private static float clamp(float value, float min, float max) {
        if (value < min) {
            return min;
        }
        if (value > max) {
            return max;
        }
        return value;
    }

    private static float clampFloat(float value, float min, float max) {
        if (value < min) {
            return min;
        }
        if (value > max) {
            return max;
        }
        return value;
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

    private static int clampIndex(int index) {
        if (index < 0) {
            return 0;
        }
        if (index >= UI_SCALE_VALUES.length) {
            return UI_SCALE_VALUES.length - 1;
        }
        return index;
    }
}
