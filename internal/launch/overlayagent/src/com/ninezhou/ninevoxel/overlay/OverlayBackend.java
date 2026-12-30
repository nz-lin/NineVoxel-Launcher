package com.ninezhou.ninevoxel.overlay;

/**
 * 渲染后端接口：把 LWJGL2（传统固定管线）与 LWJGL3（Core Profile 着色器）的差异
 * 隔在两个实现类的加载边界之后，避免传统版本的系统加载现代类的字节码时因缺少
 * LWJGL3 类而报错，反之亦然。
 */
interface OverlayBackend {

    /** 按键位掩码：Shift 被按下。 */
    int BIT_SHIFT = 1;

    /** 按键位掩码：Tab 被按下。 */
    int BIT_TAB = 2;

    /** 按键位掩码：Esc 被按下（用于关闭覆盖层）。 */
    int BIT_ESCAPE = 4;

    /**
     * 在当前 GL 上下文里创建字体纹理与绘制资源；失败时抛异常由调用方降级。
     */
    void init(FontAtlas atlas) throws Throwable;

    /**
     * 返回当前帧缓冲尺寸 {宽, 高}；不可用时返回 null。
     *
     * @param window GLFW 窗口句柄（LWJGL2 后端忽略）
     */
    int[] framebufferSize(long window) throws Throwable;

    /**
     * 返回 {@link #BIT_SHIFT} / {@link #BIT_TAB} 的组合按键状态。
     *
     * @param window GLFW 窗口句柄（LWJGL2 后端忽略）
     */
    int pollKeys(long window) throws Throwable;

    /**
     * 返回鼠标状态数组 {x, y, buttons}：x/y 为帧缓冲像素坐标（左上角原点），
     * buttons 的 bit0 表示左键按下；不可用时返回 null。
     */
    int[] pollMouse(long window, int fbWidth, int fbHeight) throws Throwable;

    /**
     * 打开覆盖层时捕获输入（显示光标并阻止游戏收到鼠标事件），关闭时恢复原状。
     */
    void setInputCaptured(long window, boolean captured) throws Throwable;

    /**
     * 在 (0,0)-(width,height) 上绘制顶点批次。
     */
    void draw(VertexBatch batch, int width, int height) throws Throwable;

    /**
     * 渲染环境描述（写入日志与覆盖层的“渲染”行）。
     */
    String describe();
}