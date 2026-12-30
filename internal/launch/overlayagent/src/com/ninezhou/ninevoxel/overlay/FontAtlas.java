package com.ninezhou.ninevoxel.overlay;

import java.awt.image.BufferedImage;
import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.util.HashMap;
import java.util.Map;

import javax.imageio.ImageIO;

/**
 * 字体图集：构建期由 {@code tools/FontAtlasGen.java} 预渲染好的 PNG + 度量表。
 *
 * <p>为什么不在运行时用 Java2D 画字：macOS 上 AWT 与 GLFW 都要占用主线程的 AppKit，
 * 在游戏渲染线程里初始化 AWT 有卡死/崩溃风险；预渲染图集把运行时依赖压到只剩
 * ImageIO 解码 PNG，而且覆盖层不使用 AWT 字体栈。</p>
 */
final class FontAtlas {

    /** 单个字形在图集里的矩形与前进宽度。 */
    static final class Glyph {
        final int x;
        final int y;
        final int w;
        final int h;
        final int advance;

        Glyph(int x, int y, int w, int h, int advance) {
            this.x = x;
            this.y = y;
            this.w = w;
            this.h = h;
            this.advance = advance;
        }
    }

    private static final String RESOURCE_DIR = "/com/ninezhou/ninevoxel/overlay/";

    final Map<Integer, Glyph> glyphs = new HashMap<Integer, Glyph>();
    final int texWidth;
    final int texHeight;
    final float lineHeight;
    final float ascent;
    final float descent;
    final ByteBuffer pixels;
    final float whiteU;
    final float whiteV;

    private FontAtlas(int texWidth, int texHeight, float lineHeight, float ascent, float descent,
                      ByteBuffer pixels) {
        this.texWidth = texWidth;
        this.texHeight = texHeight;
        this.lineHeight = lineHeight;
        this.ascent = ascent;
        this.descent = descent;
        this.pixels = pixels;
        // 图集 (0,0) 处固定放一个不透明白点，作为纯色矩形的采样源。
        this.whiteU = 0.5f / texWidth;
        this.whiteV = 0.5f / texHeight;
    }

    /**
     * 从 Agent Jar 内嵌资源加载字体图集。
     */
    static FontAtlas load() throws IOException {
        BufferedReader reader = null;
        try {
            InputStream metricsStream = FontAtlas.class.getResourceAsStream(RESOURCE_DIR + "font.txt");
            if (metricsStream == null) {
                throw new IOException("font.txt missing");
            }
            reader = new BufferedReader(new InputStreamReader(metricsStream, StandardCharsets.UTF_8));
            String header = reader.readLine();
            if (header == null) {
                throw new IOException("font.txt empty");
            }
            String[] atlasLine = header.split(" ");
            if (atlasLine.length < 6 || !"atlas".equals(atlasLine[0])) {
                throw new IOException("font.txt malformed header");
            }
            int texWidth = Integer.parseInt(atlasLine[1]);
            int texHeight = Integer.parseInt(atlasLine[2]);
            float lineHeight = Float.parseFloat(atlasLine[3]);
            float ascent = Float.parseFloat(atlasLine[4]);
            float descent = Float.parseFloat(atlasLine[5]);

            BufferedImage image = loadImage();
            if (image.getWidth() != texWidth || image.getHeight() != texHeight) {
                throw new IOException("font.png size mismatch");
            }
            ByteBuffer pixels = decodeRgba(image);
            FontAtlas atlas = new FontAtlas(texWidth, texHeight, lineHeight, ascent, descent, pixels);

            String line;
            while ((line = reader.readLine()) != null) {
                line = line.trim();
                if (line.isEmpty()) {
                    continue;
                }
                String[] parts = line.split(" ");
                if (parts.length < 6) {
                    continue;
                }
                int codePoint = Integer.parseInt(parts[0], 16);
                int x = Integer.parseInt(parts[1]);
                int y = Integer.parseInt(parts[2]);
                int w = Integer.parseInt(parts[3]);
                int h = Integer.parseInt(parts[4]);
                int advance = Integer.parseInt(parts[5]);
                atlas.glyphs.put(codePoint, new Glyph(x, y, w, h, advance));
            }
            return atlas;
        } finally {
            if (reader != null) {
                try {
                    reader.close();
                } catch (IOException ignored) {
                    // 关闭失败无需处理。
                }
            }
        }
    }

    private static BufferedImage loadImage() throws IOException {
        InputStream pngStream = FontAtlas.class.getResourceAsStream(RESOURCE_DIR + "font.png");
        if (pngStream == null) {
            throw new IOException("font.png missing");
        }
        try {
            BufferedImage image = ImageIO.read(pngStream);
            if (image == null) {
                throw new IOException("font.png undecodable");
            }
            return image;
        } finally {
            try {
                pngStream.close();
            } catch (IOException ignored) {
                // 关闭失败无需处理。
            }
        }
    }

    /**
     * 把 ARGB 图像转成 GL 可直接上传的 RGBA 字节缓冲。
     *
     * <p>字形图集按“白色文字 + 透明度”的约定生成，这里统一把 RGB 写成 255、只在
     * alpha 通道保留覆盖率，绘制时由顶点色决定实际颜色。</p>
     */
    private static ByteBuffer decodeRgba(BufferedImage image) {
        int width = image.getWidth();
        int height = image.getHeight();
        ByteBuffer buffer = ByteBuffer.allocateDirect(width * height * 4);
        int[] row = new int[width];
        for (int y = 0; y < height; y++) {
            image.getRGB(0, y, width, 1, row, 0, width);
            for (int x = 0; x < width; x++) {
                int argb = row[x];
                buffer.put((byte) 255);
                buffer.put((byte) 255);
                buffer.put((byte) 255);
                buffer.put((byte) ((argb >>> 24) & 0xFF));
            }
        }
        buffer.flip();
        return buffer;
    }

    /**
     * 取得字形的度量信息；不存在的字符退回 '?'。
     */
    Glyph glyph(int codePoint) {
        Glyph glyph = glyphs.get(Integer.valueOf(codePoint));
        if (glyph == null && codePoint != '?') {
            glyph = glyphs.get(Integer.valueOf('?'));
        }
        return glyph;
    }

    /**
     * 计算字符串在给定缩放下的像素宽度。
     */
    float textWidth(String text, float scale) {
        float width = 0f;
        for (int i = 0; i < text.length(); ) {
            int cp = text.codePointAt(i);
            i += Character.charCount(cp);
            Glyph glyph = glyph(cp);
            if (glyph != null) {
                width += glyph.advance * scale;
            }
        }
        return width;
    }
}