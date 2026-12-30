package com.ninezhou.ninevoxel.overlay;

/**
 * 覆盖层界面构建：把 Steam 风格的“半透明背景 + 居中面板 + 左侧导航 + 右侧信息”
 * 直接翻译成顶点批次。
 *
 * <p>所有文案字符都必须在构建期字体图集（{@code tools/FontAtlasGen.java} 的 CHARSET）
 * 里预渲染；未收录的字符运行时退回 '?'，所以改这里的文案时要同步改生成器的字符集。</p>
 */
final class OverlayUi {

    // ===== 交互动作编码（与 OverlayRuntime 约定）=====

    static final int ACTION_NONE = 0;
    static final int ACTION_TAB_SESSION = 1;
    static final int ACTION_TAB_STATUS = 2;
    static final int ACTION_TAB_ABOUT = 3;
    static final int ACTION_CLOSE = 4;

    // ===== 文案（改动时同步 FontAtlasGen.CHARSET）=====

    private static final String TITLE = "NineVoxel 覆盖层";
    private static final String CLOSE_BUTTON = "关闭覆盖层";
    private static final String MENU_SESSION = "游戏会话";
    private static final String MENU_STATUS = "状态";
    private static final String MENU_ABOUT = "关于";
    private static final String SECTION_INFO = "游戏信息";
    private static final String SECTION_STATUS = "状态";
    private static final String SECTION_ABOUT = "关于";
    private static final String ABOUT_TITLE = "NineVoxel 覆盖层";
    private static final String LABEL_VERSION = "版本";
    private static final String LABEL_FPS = "帧率";
    private static final String LABEL_ELAPSED = "已运行";
    private static final String LABEL_JAVA = "Java";
    private static final String LABEL_RENDER = "渲染";
    private static final String LABEL_MODE = "覆盖层";
    private static final String FOOTER_HINT = "按 Shift+Tab 收起覆盖层";
    private static final String TOAST_TEXT = "NineVoxel 覆盖层已就绪，按 Shift+Tab 打开";
    private static final String MODE_INJECTED = "注入模式";
    private static final String UNKNOWN = "未知";

    private OverlayUi() {
    }

    /** 与 buildFull / hitTest 共用的布局度量，保证绘制区域与点击区域一致。 */
    private static final class Layout {
        float ui;
        float panelWidth;
        float panelHeight;
        float panelX;
        float panelY;
        float headerHeight;
        float sidebarWidth;
        float footerHeight;
        float closeX;
        float closeY;
        float closeW;
        float closeH;
        float itemY;
        float itemHeight;
        float sidebarRowHeight;
    }

    private static Layout layout(int fbWidth, int fbHeight) {
        Layout l = new Layout();
        l.ui = clamp(fbHeight / 720f, 0.75f, 3f);
        float ui = l.ui;
        l.panelWidth = Math.min(fbWidth - 60f * ui, 920f * ui);
        l.panelHeight = Math.min(fbHeight - 60f * ui, 560f * ui);
        l.panelX = (fbWidth - l.panelWidth) / 2f;
        l.panelY = (fbHeight - l.panelHeight) / 2f;
        l.headerHeight = 58f * ui;
        l.sidebarWidth = Math.min(l.panelWidth * 0.28f, 240f * ui);
        l.footerHeight = 46f * ui;
        l.closeW = 116f * ui;
        l.closeH = 32f * ui;
        l.closeX = l.panelX + l.panelWidth - 16f * ui - l.closeW;
        l.closeY = l.panelY + 13f * ui;
        l.itemY = l.panelY + l.headerHeight + 18f * ui;
        l.itemHeight = 44f * ui;
        l.sidebarRowHeight = l.itemHeight - 6f * ui;
        return l;
    }

    /**
     * 命中测试：返回鼠标位置对应的动作编码。
     *
     * @param mouseX 帧缓冲像素坐标（左上角原点）；无鼠标信息时传 Integer.MIN_VALUE
     */
    static int hitTest(int fbWidth, int fbHeight, int mouseX, int mouseY) {
        Layout l = layout(fbWidth, fbHeight);
        if (inside(mouseX, mouseY, l.closeX, l.closeY, l.closeW, l.closeH)) {
            return ACTION_CLOSE;
        }
        for (int i = 0; i < 3; i++) {
            float rowY = l.itemY + i * l.itemHeight;
            if (inside(mouseX, mouseY, l.panelX, rowY, l.sidebarWidth, l.sidebarRowHeight)) {
                return ACTION_TAB_SESSION + i;
            }
        }
        return ACTION_NONE;
    }

    /**
     * 构建完整覆盖层面板。
     */
    static void buildFull(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight,
                          String version, String fpsText, String elapsedText,
                          String javaVersion, String renderText, String glText,
                          int activeTab, int mouseX, int mouseY) {
        Layout l = layout(fbWidth, fbHeight);
        float ui = l.ui;
        float scale = (30f * ui) / atlas.lineHeight;
        float whiteU = atlas.whiteU;
        float whiteV = atlas.whiteV;
        float panelX = l.panelX;
        float panelY = l.panelY;
        float panelWidth = l.panelWidth;
        float panelHeight = l.panelHeight;
        float headerHeight = l.headerHeight;
        float sidebarWidth = l.sidebarWidth;
        float footerHeight = l.footerHeight;
        float closeX = l.closeX;
        float closeY = l.closeY;
        float closeW = l.closeW;
        float closeH = l.closeH;

        // 背景遮罩。
        batch.rect(0, 0, fbWidth, fbHeight, 0.03f, 0.04f, 0.06f, 0.72f, whiteU, whiteV);

        // 面板与侧栏底色。
        batch.rect(panelX, panelY, panelWidth, panelHeight, 0.09f, 0.11f, 0.15f, 0.97f, whiteU, whiteV);
        batch.rect(panelX, panelY + headerHeight, sidebarWidth, panelHeight - headerHeight,
                0.07f, 0.09f, 0.12f, 0.98f, whiteU, whiteV);
        // 顶部强调线。
        batch.rect(panelX, panelY, panelWidth, 3f * ui, 0.30f, 0.62f, 0.98f, 1f, whiteU, whiteV);
        // 头部与主体分隔线、底部提示分隔线。
        batch.rect(panelX, panelY + headerHeight, panelWidth, 1f * ui, 1f, 1f, 1f, 0.10f, whiteU, whiteV);
        batch.rect(panelX, panelY + panelHeight - footerHeight, panelWidth, 1f * ui,
                1f, 1f, 1f, 0.10f, whiteU, whiteV);

        // 标题栏。
        float titleScale = scale * 1.18f;
        drawText(batch, atlas, panelX + 24f * ui, panelY + 16f * ui, titleScale,
                0.94f, 0.96f, 0.99f, TITLE);

        // 关闭按钮（可点击；悬停高亮）。
        boolean closeHover = inside(mouseX, mouseY, closeX, closeY, closeW, closeH);
        if (closeHover) {
            batch.rect(closeX, closeY, closeW, closeH, 0.30f, 0.62f, 0.98f, 0.38f, whiteU, whiteV);
        } else {
            batch.rect(closeX, closeY, closeW, closeH, 0.16f, 0.19f, 0.25f, 0.95f, whiteU, whiteV);
        }
        float closeScale = scale * 0.82f;
        float closeTextWidth = atlas.textWidth(CLOSE_BUTTON, closeScale);
        drawText(batch, atlas,
                closeX + (closeW - closeTextWidth) / 2f,
                closeY + (closeH - atlas.lineHeight * closeScale) / 2f,
                closeScale, 0.92f, 0.95f, 0.99f, CLOSE_BUTTON);

        // 左侧导航：可点击切换页签，当前页签高亮，悬停有淡色反馈。
        String[] items = {MENU_SESSION, MENU_STATUS, MENU_ABOUT};
        float itemHeight = l.itemHeight;
        float itemY = l.itemY;
        float rowHeight = l.sidebarRowHeight;
        for (int i = 0; i < items.length; i++) {
            float rowY = itemY + i * itemHeight;
            boolean active = i == activeTab;
            boolean hover = inside(mouseX, mouseY, panelX, rowY, sidebarWidth, rowHeight);
            if (active) {
                batch.rect(panelX, rowY, sidebarWidth, rowHeight,
                        0.30f, 0.62f, 0.98f, 0.16f, whiteU, whiteV);
                batch.rect(panelX, rowY, 3f * ui, rowHeight,
                        0.30f, 0.62f, 0.98f, 1f, whiteU, whiteV);
            } else if (hover) {
                batch.rect(panelX, rowY, sidebarWidth, rowHeight,
                        1f, 1f, 1f, 0.07f, whiteU, whiteV);
            }
            float itemColor = active ? 0.95f : (hover ? 0.84f : 0.66f);
            drawText(batch, atlas, panelX + 24f * ui, rowY + 8f * ui, scale,
                    itemColor, itemColor + 0.02f, itemColor + 0.05f, items[i]);
        }

        // 右侧主内容区。
        float mainX = panelX + sidebarWidth + 28f * ui;
        float mainY = panelY + headerHeight + 22f * ui;
        float mainRight = panelX + panelWidth - 28f * ui;
        float mainWidth = mainRight - mainX;
        float rowStep = atlas.lineHeight * scale * 1.30f;
        float valueX = mainX + 110f * ui;

        if (activeTab == 1) {
            drawText(batch, atlas, mainX, mainY, scale * 1.08f, 0.94f, 0.96f, 0.99f, SECTION_STATUS);
            float rowY = mainY + atlas.lineHeight * scale * 1.9f;
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_FPS, fpsText, 0.66f, 0.72f, 0.80f, 0.72f, 0.92f, 0.68f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_ELAPSED, elapsedText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_RENDER, renderText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_MODE, MODE_INJECTED + " · " + glText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
        } else if (activeTab == 2) {
            drawText(batch, atlas, mainX, mainY, scale * 1.08f, 0.94f, 0.96f, 0.99f, SECTION_ABOUT);
            float rowY = mainY + atlas.lineHeight * scale * 1.9f;
            drawText(batch, atlas, mainX, rowY, scale * 1.05f, 0.93f, 0.95f, 0.98f, ABOUT_TITLE);
            rowY += rowStep * 1.15f;
            drawText(batch, atlas, mainX, rowY, scale, 0.72f, 0.78f, 0.86f,
                    MODE_INJECTED + " · " + glText);
            rowY += rowStep;
            drawText(batch, atlas, mainX, rowY, scale, 0.66f, 0.72f, 0.80f, FOOTER_HINT);
        } else {
            drawText(batch, atlas, mainX, mainY, scale * 1.08f, 0.94f, 0.96f, 0.99f, SECTION_INFO);
            float rowY = mainY + atlas.lineHeight * scale * 1.9f;
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_VERSION, version, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_FPS, fpsText, 0.66f, 0.72f, 0.80f, 0.72f, 0.92f, 0.68f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_ELAPSED, elapsedText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_JAVA, javaVersion, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            rowY = drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_RENDER, renderText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
            drawRow(batch, atlas, mainX, valueX, rowY, rowStep, mainWidth, scale,
                    LABEL_MODE, MODE_INJECTED + " · " + glText, 0.66f, 0.72f, 0.80f, 0.93f, 0.95f, 0.98f);
        }

        // 底部提示。
        drawText(batch, atlas, panelX + 24f * ui,
                panelY + panelHeight - footerHeight + (footerHeight - atlas.lineHeight * scale * 0.92f) / 2f,
                scale * 0.92f, 0.62f, 0.68f, 0.76f, FOOTER_HINT);
    }

    /**
     * 构建顶部短暂提示条（覆盖层就绪提示）。
     */
    static void buildToast(VertexBatch batch, FontAtlas atlas, int fbWidth, int fbHeight) {
        float ui = clamp(fbHeight / 720f, 0.75f, 3f);
        float scale = (24f * ui) / atlas.lineHeight;
        float textWidth = atlas.textWidth(TOAST_TEXT, scale);
        float paddingX = 18f * ui;
        float paddingY = 10f * ui;
        float boxWidth = textWidth + paddingX * 2f + 4f * ui;
        float boxHeight = atlas.lineHeight * scale + paddingY * 2f;
        float x = (fbWidth - boxWidth) / 2f;
        float y = 22f * ui;

        batch.rect(x, y, boxWidth, boxHeight, 0.08f, 0.10f, 0.14f, 0.92f,
                atlas.whiteU, atlas.whiteV);
        batch.rect(x, y, 3f * ui, boxHeight, 0.30f, 0.62f, 0.98f, 1f,
                atlas.whiteU, atlas.whiteV);
        drawText(batch, atlas, x + 3f * ui + paddingX, y + paddingY, scale,
                0.94f, 0.96f, 0.99f, TOAST_TEXT);
    }

    // ===== 内部辅助 =====

    private static boolean inside(int px, int py, float x, float y, float w, float h) {
        return px != Integer.MIN_VALUE && py != Integer.MIN_VALUE
                && px >= x && px < x + w && py >= y && py < y + h;
    }

    private static float drawRow(VertexBatch batch, FontAtlas atlas, float labelX, float valueX,
                                 float rowY, float rowStep, float maxWidth, float scale,
                                 String label, String value,
                                 float lr, float lg, float lb,
                                 float vr, float vg, float vb) {
        drawText(batch, atlas, labelX, rowY, scale, lr, lg, lb, label);
        String fitted = fitText(atlas, value, scale, maxWidth - (valueX - labelX));
        drawText(batch, atlas, valueX, rowY, scale, vr, vg, vb, fitted);
        return rowY + rowStep;
    }

    /**
     * 超过可用宽度时截断并追加省略号。
     *
     * <p>图集不收录中文省略号，因此用三个 ASCII 点。</p>
     */
    private static String fitText(FontAtlas atlas, String text, float scale, float maxWidth) {
        if (text == null) {
            return UNKNOWN;
        }
        if (atlas.textWidth(text, scale) <= maxWidth) {
            return text;
        }
        String suffix = "...";
        float suffixWidth = atlas.textWidth(suffix, scale);
        float budget = maxWidth - suffixWidth;
        if (budget <= 0f) {
            return suffix;
        }
        StringBuilder builder = new StringBuilder();
        float width = 0f;
        for (int i = 0; i < text.length(); ) {
            int cp = text.codePointAt(i);
            i += Character.charCount(cp);
            FontAtlas.Glyph glyph = atlas.glyph(cp);
            float advance = glyph == null ? 0f : glyph.advance * scale;
            if (width + advance > budget) {
                break;
            }
            builder.appendCodePoint(cp);
            width += advance;
        }
        return builder.append(suffix).toString();
    }

    /**
     * 以左上角为锚点绘制一行文本。
     */
    private static void drawText(VertexBatch batch, FontAtlas atlas, float x, float y, float scale,
                                 float cr, float cg, float cb, String text) {
        if (text == null) {
            return;
        }
        float penX = x;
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
                batch.texturedRect(penX, y, glyph.w * scale, glyph.h * scale,
                        u0, v0, u1, v1, cr, cg, cb, 1f);
            }
            penX += glyph.advance * scale;
        }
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
}