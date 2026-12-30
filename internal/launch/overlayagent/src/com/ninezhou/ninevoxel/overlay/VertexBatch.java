package com.ninezhou.ninevoxel.overlay;

import java.util.Arrays;

/**
 * 一帧覆盖层的顶点批次：每个顶点 8 个 float（x, y, u, v, r, g, b, a）。
 *
 * <p>坐标使用帧缓冲像素、左上角原点，由各渲染后端负责换算到 NDC 或正交投影。
 * 所有图元（纯色矩形与字形）都走同一套带纹理的三角形，纯色矩形采样图集里的白色像素。</p>
 */
final class VertexBatch {

    /** 单个顶点的 float 数量。 */
    static final int FLOATS_PER_VERTEX = 8;

    float[] data = new float[8192];
    int floats;
    int vertices;

    void reset() {
        floats = 0;
        vertices = 0;
    }

    private void ensure(int additional) {
        if (floats + additional <= data.length) {
            return;
        }
        int capacity = data.length;
        while (capacity < floats + additional) {
            capacity *= 2;
        }
        data = Arrays.copyOf(data, capacity);
    }

    /**
     * 追加一个顶点。
     */
    void vertex(float x, float y, float u, float v, float r, float g, float b, float a) {
        ensure(FLOATS_PER_VERTEX);
        float[] target = data;
        int offset = floats;
        target[offset] = x;
        target[offset + 1] = y;
        target[offset + 2] = u;
        target[offset + 3] = v;
        target[offset + 4] = r;
        target[offset + 5] = g;
        target[offset + 6] = b;
        target[offset + 7] = a;
        floats = offset + FLOATS_PER_VERTEX;
        vertices++;
    }

    /**
     * 追加一个纯色矩形（采样图集白色像素）。
     */
    void rect(float x, float y, float width, float height, float r, float g, float b, float a,
              float whiteU, float whiteV) {
        vertex(x, y, whiteU, whiteV, r, g, b, a);
        vertex(x + width, y, whiteU, whiteV, r, g, b, a);
        vertex(x + width, y + height, whiteU, whiteV, r, g, b, a);
        vertex(x, y, whiteU, whiteV, r, g, b, a);
        vertex(x + width, y + height, whiteU, whiteV, r, g, b, a);
        vertex(x, y + height, whiteU, whiteV, r, g, b, a);
    }

    /**
     * 追加一个带图集纹理的矩形。
     */
    void texturedRect(float x, float y, float width, float height,
                      float u0, float v0, float u1, float v1,
                      float r, float g, float b, float a) {
        vertex(x, y, u0, v0, r, g, b, a);
        vertex(x + width, y, u1, v0, r, g, b, a);
        vertex(x + width, y + height, u1, v1, r, g, b, a);
        vertex(x, y, u0, v0, r, g, b, a);
        vertex(x + width, y + height, u1, v1, r, g, b, a);
        vertex(x, y + height, u0, v1, r, g, b, a);
    }
}