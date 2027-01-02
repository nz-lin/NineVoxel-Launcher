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
import java.nio.charset.Charset;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.LinkedHashSet;
import java.util.List;
import java.util.Set;

import javax.imageio.ImageIO;

/**
 * 构建期工具：把覆盖层用到的字符集预渲染成字体图集（font.png + font.txt）。
 *
 * <p>只在开发/构建机器上运行，不进入游戏运行期；运行期 Agent 只做 ImageIO 解码，
 * 不在游戏线程触碰 AWT 字体栈（macOS 上 AWT 与 GLFW 争用 AppKit 主线程有稳定性风险）。</p>
 *
 * <p>用法：{@code java FontAtlasGen.java <输出目录> <字体文件> [源码目录]}。字体文件
 * 必须由调用方显式传入（当前构建使用 Noto Sans SC Regular 2.004，由构建脚本按固定
 * 版本下载并校验 SHA-256），不再回退到宿主机逻辑字体 {@code SansSerif}，避免依赖
 * 系统专有字体并保证字形来源可追溯。字符集在 ASCII 与 GB2312 一级常用汉字（3755 字，
 * 覆盖绝大多数中文实例名/玩家名）的基础上，再扫描源码目录中所有 {@code .java} 文件的
 * 字符（界面文案直接写在源码里），避免新增中文文案或实例名出现缺字。</p>
 */
public final class FontAtlasGen {

    /** 兜底字符集：ASCII 可打印区与 GB2312 常用字之外的固定标点/符号。 */
    private static final String EXTRA_CHARS =
            "覆盖层关闭游戏会话状态关于信息版本帧率已运行渲染按收起就绪，打开注入模式未知·";

    private static final int FONT_SIZE = 24;
    private static final int ATLAS_WIDTH = 2048;
    private static final int ATLAS_HEIGHT = 2048;
    private static final int PADDING = 2;

    private FontAtlasGen() {
    }

    public static void main(String[] args) throws Exception {
        if (args.length < 2) {
            System.err.println("usage: FontAtlasGen <outputDir> <fontFile> [sourceDir]");
            System.exit(1);
        }
        File outputDir = new File(args[0]);
        if (!outputDir.isDirectory() && !outputDir.mkdirs()) {
            throw new IllegalStateException("cannot create output dir: " + outputDir);
        }
        File fontFile = new File(args[1]);
        if (!fontFile.isFile()) {
            throw new IllegalStateException("font file not found: " + fontFile);
        }
        File sourceDir = args.length >= 3 ? new File(args[2]) : null;

        String charset = buildCharset(sourceDir);
        Font baseFont = Font.createFont(Font.TRUETYPE_FONT, fontFile);
        Font font = baseFont.deriveFont(Font.PLAIN, (float) FONT_SIZE);
        ensureGlyphCoverage(font, charset);

        BufferedImage probe = new BufferedImage(4, 4, BufferedImage.TYPE_INT_ARGB);
        Graphics2D probeGraphics = probe.createGraphics();
        applyHints(probeGraphics);
        probeGraphics.setFont(font);
        FontMetrics metrics = probeGraphics.getFontMetrics();
        // 用实际可见字形边界收紧行高：系统字体的 FontMetrics 带较大行间距，
        // 若直接当字形高度，运行期把整格缩到 fontSize 时文字会明显偏小、难辨认。
        double minVisualY = 0d;
        double maxVisualY = 0d;
        for (int i = 0; i < charset.length(); ) {
            int codePoint = charset.codePointAt(i);
            i += Character.charCount(codePoint);
            if (codePoint == ' ') {
                continue;
            }
            String text = new String(Character.toChars(codePoint));
            GlyphVector vector = font.createGlyphVector(probeGraphics.getFontRenderContext(), text);
            Rectangle2D bounds = vector.getVisualBounds();
            if (bounds.getWidth() > 0d && bounds.getHeight() > 0d) {
                minVisualY = Math.min(minVisualY, bounds.getMinY());
                maxVisualY = Math.max(maxVisualY, bounds.getMaxY());
            }
        }
        int baseline = (int) Math.ceil(-minVisualY) + 1;
        int descent = (int) Math.ceil(Math.max(0d, maxVisualY)) + 1;
        int lineHeight = baseline + descent;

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
                + ATLAS_WIDTH + "x" + ATLAS_HEIGHT + ", lineHeight=" + lineHeight
                + ", font=" + font.getFontName());
    }

    /** 校验字符集中每个码位都有对应字形，避免静默渲染成缺字方框。 */
    private static void ensureGlyphCoverage(Font font, String charset) {
        for (int i = 0; i < charset.length(); ) {
            int codePoint = charset.codePointAt(i);
            i += Character.charCount(codePoint);
            if (!font.canDisplay(codePoint)) {
                throw new IllegalStateException("font " + font.getFontName()
                        + " lacks glyph for U+" + Integer.toHexString(codePoint));
            }
        }
    }

    private static void applyHints(Graphics2D graphics) {
        graphics.setRenderingHint(RenderingHints.KEY_TEXT_ANTIALIASING,
                RenderingHints.VALUE_TEXT_ANTIALIAS_ON);
        graphics.setRenderingHint(RenderingHints.KEY_ANTIALIASING,
                RenderingHints.VALUE_ANTIALIAS_ON);
        graphics.setRenderingHint(RenderingHints.KEY_FRACTIONALMETRICS,
                RenderingHints.VALUE_FRACTIONALMETRICS_ON);
    }

    private static String buildCharset(File sourceDir) {
        Set<Integer> codePoints = new LinkedHashSet<Integer>();
        for (int cp = 0x20; cp <= 0x7E; cp++) {
            codePoints.add(Integer.valueOf(cp));
        }
        addGb2312Level1(codePoints);
        addCodePoints(codePoints, EXTRA_CHARS);
        if (sourceDir != null) {
            collectSourceChars(sourceDir, codePoints);
        }
        StringBuilder builder = new StringBuilder();
        for (Integer codePoint : codePoints) {
            builder.appendCodePoint(codePoint.intValue());
        }
        return builder.toString();
    }

    /**
     * 加入 GB2312 一级汉字（16–55 区，3755 个常用字）。实例名、玩家名来自运行时数据，
     * 无法靠扫描源码覆盖，必须预置常用字集，否则会退化成 '?'。
     */
    private static void addGb2312Level1(Set<Integer> codePoints) {
        Charset gb2312;
        try {
            gb2312 = Charset.forName("GB2312");
        } catch (Exception ignored) {
            return;
        }
        for (int high = 0xB0; high <= 0xD7; high++) {
            for (int low = 0xA1; low <= 0xFE; low++) {
                byte[] encoded = new byte[] {(byte) high, (byte) low};
                try {
                    String decoded = new String(encoded, gb2312);
                    if (decoded.length() != 1) {
                        continue;
                    }
                    // 用往返编码过滤 GB2312 未定义码位（解码结果可能是替换字符 U+FFFD）。
                    byte[] roundTrip = decoded.getBytes(gb2312);
                    if (roundTrip.length != 2 || roundTrip[0] != encoded[0] || roundTrip[1] != encoded[1]) {
                        continue;
                    }
                    char c = decoded.charAt(0);
                    if (c >= '\u4E00' && c <= '\u9FFF') {
                        codePoints.add(Integer.valueOf(c));
                    }
                } catch (Exception ignored) {
                    // 跳过当前码位。
                }
            }
        }
    }

    private static void addCodePoints(Set<Integer> codePoints, String text) {
        for (int i = 0; i < text.length(); ) {
            int cp = text.codePointAt(i);
            i += Character.charCount(cp);
            if (cp >= 0x20 && cp != 0x7F && !Character.isISOControl(cp)) {
                codePoints.add(Integer.valueOf(cp));
            }
        }
    }

    private static void collectSourceChars(File dir, Set<Integer> codePoints) {
        File[] files = dir.listFiles();
        if (files == null) {
            return;
        }
        for (File file : files) {
            if (file.isDirectory()) {
                collectSourceChars(file, codePoints);
            } else if (file.getName().endsWith(".java")) {
                try {
                    String text = new String(Files.readAllBytes(file.toPath()), StandardCharsets.UTF_8);
                    addCodePoints(codePoints, text);
                } catch (Exception ignored) {
                    // 单个源文件读取失败不影响其余字符收集；缺字会在运行时退回 '?'。
                }
            }
        }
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