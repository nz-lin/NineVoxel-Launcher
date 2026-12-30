import java.awt.Color;
import java.awt.Font;
import java.awt.FontMetrics;
import java.awt.Graphics2D;
import java.awt.RenderingHints;
import java.awt.font.GlyphVector;
import java.awt.geom.Rectangle2D;
import java.awt.image.BufferedImage;
import java.io.File;
import java.io.FileOutputStream;
import java.io.OutputStreamWriter;
import java.io.Writer;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;

import javax.imageio.ImageIO;

/**
 * 构建期工具：把覆盖层用到的字符集预渲染成字体图集（font.png + font.txt）。
 *
 * <p>只在开发/构建机器上运行，不进入游戏运行期；运行期 Agent 只做 ImageIO 解码，
 * 不在游戏线程触碰 AWT 字体栈（macOS 上 AWT 与 GLFW 争用 AppKit 主线程有稳定性风险）。</p>
 *
 * <p>用法：{@code java FontAtlasGen.java <输出目录>}。输出文件为
 * {@code font.png} 与 {@code font.txt}，坐标/度量单位均为像素（24px 字号）。</p>
 */
public final class FontAtlasGen {

    /** 与 OverlayUi 文案保持同步的字符集：ASCII 可打印区 + 覆盖层固定中文文案用字。 */
    private static final String EXTRA_CHARS =
            "覆盖层关闭游戏会话状态关于信息版本帧率已运行渲染按收起就绪，打开注入模式未知·";

    private static final int FONT_SIZE = 24;
    private static final int ATLAS_WIDTH = 512;
    private static final int ATLAS_HEIGHT = 512;
    private static final int PADDING = 2;

    private FontAtlasGen() {
    }

    public static void main(String[] args) throws Exception {
        if (args.length < 1) {
            System.err.println("usage: FontAtlasGen <outputDir>");
            System.exit(1);
        }
        File outputDir = new File(args[0]);
        if (!outputDir.isDirectory() && !outputDir.mkdirs()) {
            throw new IllegalStateException("cannot create output dir: " + outputDir);
        }

        String charset = buildCharset();
        Font font = new Font("SansSerif", Font.PLAIN, FONT_SIZE);

        BufferedImage probe = new BufferedImage(4, 4, BufferedImage.TYPE_INT_ARGB);
        Graphics2D probeGraphics = probe.createGraphics();
        applyHints(probeGraphics);
        probeGraphics.setFont(font);
        FontMetrics metrics = probeGraphics.getFontMetrics();
        int topPad = 4;
        int ascent = metrics.getAscent();
        int descent = metrics.getDescent();
        int lineHeight = ascent + descent + topPad + 2;
        int baseline = topPad + ascent;

        List<GlyphInfo> glyphs = new ArrayList<GlyphInfo>();
        int penX = PADDING;
        int penY = PADDING;
        for (int i = 0; i < charset.length(); ) {
            int codePoint = charset.codePointAt(i);
            i += Character.charCount(codePoint);
            String text = new String(Character.toChars(codePoint));
            int advance = metrics.charWidth(codePoint);
            if (advance <= 0) {
                advance = Math.max(1, (int) Math.ceil(metrics.getStringBounds(text, probeGraphics).getWidth()));
            }
            GlyphVector vector = font.createGlyphVector(probeGraphics.getFontRenderContext(), text);
            Rectangle2D bounds = vector.getVisualBounds();
            int cellWidth = Math.max(advance, (int) Math.ceil(bounds.getMaxX()) + 1);
            if (penX + cellWidth + PADDING > ATLAS_WIDTH) {
                penX = PADDING;
                penY += lineHeight + PADDING;
            }
            if (penY + lineHeight + PADDING > ATLAS_HEIGHT) {
                throw new IllegalStateException("font atlas overflow at U+" + Integer.toHexString(codePoint));
            }
            glyphs.add(new GlyphInfo(codePoint, penX, penY, cellWidth, lineHeight, advance));
            penX += cellWidth + PADDING;
        }
        probeGraphics.dispose();

        BufferedImage atlas = new BufferedImage(ATLAS_WIDTH, ATLAS_HEIGHT, BufferedImage.TYPE_INT_ARGB);
        Graphics2D g = atlas.createGraphics();
        applyHints(g);
        g.setFont(font);
        g.setColor(Color.WHITE);
        for (GlyphInfo glyph : glyphs) {
            if (glyph.codePoint != ' ') {
                g.drawString(new String(Character.toChars(glyph.codePoint)), glyph.x, glyph.y + baseline);
            }
        }
        g.dispose();
        // (0,0) 保留为不透明白像素：纯色矩形采样的锚点。
        atlas.setRGB(0, 0, 0xFFFFFFFF);

        ImageIO.write(atlas, "png", new File(outputDir, "font.png"));

        Writer writer = new OutputStreamWriter(new FileOutputStream(new File(outputDir, "font.txt")),
                StandardCharsets.UTF_8);
        try {
            writer.write("atlas " + ATLAS_WIDTH + " " + ATLAS_HEIGHT + " " + lineHeight + " "
                    + baseline + " " + descent + "\n");
            for (GlyphInfo glyph : glyphs) {
                writer.write(Integer.toHexString(glyph.codePoint) + " " + glyph.x + " " + glyph.y + " "
                        + glyph.w + " " + glyph.h + " " + glyph.advance + "\n");
            }
        } finally {
            writer.close();
        }
        System.out.println("font atlas written: " + glyphs.size() + " glyphs, "
                + ATLAS_WIDTH + "x" + ATLAS_HEIGHT + ", lineHeight=" + lineHeight);
    }

    private static void applyHints(Graphics2D graphics) {
        graphics.setRenderingHint(RenderingHints.KEY_TEXT_ANTIALIASING,
                RenderingHints.VALUE_TEXT_ANTIALIAS_ON);
        graphics.setRenderingHint(RenderingHints.KEY_ANTIALIASING,
                RenderingHints.VALUE_ANTIALIAS_ON);
        graphics.setRenderingHint(RenderingHints.KEY_FRACTIONALMETRICS,
                RenderingHints.VALUE_FRACTIONALMETRICS_ON);
    }

    private static String buildCharset() {
        StringBuilder builder = new StringBuilder();
        for (int cp = 0x20; cp <= 0x7E; cp++) {
            builder.append((char) cp);
        }
        builder.append(EXTRA_CHARS);
        return builder.toString();
    }

    private static final class GlyphInfo {
        final int codePoint;
        final int x;
        final int y;
        final int w;
        final int h;
        final int advance;

        GlyphInfo(int codePoint, int x, int y, int w, int h, int advance) {
            this.codePoint = codePoint;
            this.x = x;
            this.y = y;
            this.w = w;
            this.h = h;
            this.advance = advance;
        }
    }
}