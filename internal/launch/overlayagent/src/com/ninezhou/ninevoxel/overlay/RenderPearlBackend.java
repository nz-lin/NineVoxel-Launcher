package com.ninezhou.ninevoxel.overlay;

import java.io.ByteArrayOutputStream;
import java.io.InputStream;
import java.lang.reflect.Constructor;
import java.lang.reflect.InvocationTargetException;
import java.lang.reflect.Method;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.FloatBuffer;
import java.nio.IntBuffer;
import java.util.Arrays;
import java.util.OptionalDouble;

import org.lwjgl.sdl.SDLKeyboard;
import org.lwjgl.sdl.SDLMouse;
import org.lwjgl.sdl.SDLScancode;
import org.lwjgl.sdl.SDLVideo;

/**
 * Minecraft 26.4+ 的 RenderPearl 渲染后端（帧末 Hook）。
 *
 * <p>26.4 用 RenderPearl 抽象层统一 OpenGL / Vulkan；Windows 默认路径把场景画进
 * {@code mainRenderTarget} 的 GPU 纹理，再由 {@code D3D12GpuSurface} 经 DXGI 交换链呈现，
 * 因此原来的 {@code SDL_GL_SwapWindow} 呈现钩子不会命中。这里改为在
 * {@code GameRenderer.render()} 返回前、共享 {@code CommandEncoder} 提交之前，
 * 往 {@code mainRenderTarget} 的 color texture 录制一个覆盖层 RenderPass；
 * 随后游戏自己的 blit → submit → present 会把覆盖层一起输出。</p>
 *
 * <p>实现只通过反射调用 RenderPearl API，避免 Agent 编译期依赖 Minecraft Jar，
 * 也保证同一份 Agent 仍可在旧版本上加载。窗口输入继续走 SDL3（与 26.3+ 一致）。</p>
 */
final class RenderPearlBackend implements OverlayBackend {

    private static final String RESOURCE_DIR = "/com/ninezhou/ninevoxel/overlay/";

    // ===== SDL 输入辅助（与 SdlGlBackend 保持一致） =====

    private final IntBuffer widthScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer heightScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final FloatBuffer cursorXScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asFloatBuffer();
    private final FloatBuffer cursorYScratch =
            ByteBuffer.allocateDirect(16).order(ByteOrder.nativeOrder()).asFloatBuffer();
    private final IntBuffer windowWidthScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private final IntBuffer windowHeightScratch =
            ByteBuffer.allocateDirect(16 * 4).order(ByteOrder.nativeOrder()).asIntBuffer();
    private boolean savedRelativeMouseMode;
    private boolean cursorModeSaved;

    // ===== 反射句柄 =====

    private boolean reflectionReady;
    private Method renderSystemGetDevice;
    private Method gpuDeviceCreateCommandEncoder;
    private Method gpuDeviceCreateTexture;
    private Method gpuDeviceCreateTextureView;
    private Method gpuDeviceCreateSampler;
    private Method gpuDeviceCreateSpvModule;
    private Method gpuDeviceCompilePipeline;
    private Method gpuDeviceGetDeviceInfo;
    private Method deviceInfoName;
    private Method encoderCreateRenderPass;
    private Method encoderTransientMemory;
    private Method encoderWriteToTexture;
    private Method transientUploadStaging;
    private Method pendingFinishCompile;
    private Method textureGetWidth;
    private Method textureGetHeight;
    private Method textureGetFormat;
    private Method renderPassLayoutSimple;
    private Method renderPassLayoutSubpass;
    private Method descriptorBuilder;
    private Method builderWithAttachment;
    private Method builderBuild;
    private Method renderPassSetPipeline;
    private Method renderPassSetUniformViewSampler;
    private Method renderPassSetViewport;
    private Method renderPassSetVertexBuffer;
    private Method renderPassDraw;
    private Method renderPassClose;
    private Method minecraftGetInstance;
    private Method minecraftGetWindow;
    private Method windowHandle;
    private Method gameRendererMainRenderTarget;
    private Method renderTargetGetColorTexture;
    private Method renderTargetGetColorTextureView;
    private Constructor<?> createInfoCtor;
    private Constructor<?> vertexBufferCtor;
    private Constructor<?> attribBindingCtor;
    private Constructor<?> uniformCtor;
    private Constructor<?> colorTargetStateCtor;
    private Object shaderTypeVertex;
    private Object shaderTypeFragment;
    private Object uniformTypeSampler;
    private Object polygonModeFill;
    private Object primitiveTopologyTriangles;
    private Object blendFunctionTranslucent;
    private Object formatRgba8Unorm;
    private Object addressModeClamp;
    private Object filterModeLinear;
    private int usageVertex;
    private int usageTextureBinding;
    private int usageCopyDst;

    // ===== 渲染资源 =====

    private FontAtlas atlas;
    private Object device;
    private Object encoder;
    private Object pipeline;
    private Object layout;
    private Object subpass;
    private Object fontTexture;
    private Object fontView;
    private Object sampler;
    private ByteBuffer vertexBuffer;

    @Override
    public void init(FontAtlas atlas) throws Throwable {
        this.atlas = atlas;
        ensureReflection();

        device = invoke(renderSystemGetDevice, null);
        if (device == null) {
            throw new IllegalStateException("RenderPearl device unavailable");
        }
        encoder = invoke(gpuDeviceCreateCommandEncoder, device);
        // createCommandEncoder 的实现在 FrontendGpuDevice 返回共享 encoder；上面的调用若失败
        // 说明 API 变了，交给外层按失败计数处理。
        if (encoder == null) {
            throw new IllegalStateException("RenderPearl command encoder unavailable");
        }

        Object target = currentRenderTarget();
        Object colorTexture = invoke(renderTargetGetColorTexture, target);
        Object targetFormat = invoke(textureGetFormat, colorTexture);

        fontTexture = invoke(gpuDeviceCreateTexture, device,
                "ninevoxel_overlay_font",
                Integer.valueOf(usageTextureBinding | usageCopyDst),
                formatRgba8Unorm,
                Integer.valueOf(atlas.texWidth),
                Integer.valueOf(atlas.texHeight),
                Integer.valueOf(1),
                Integer.valueOf(1));
        fontView = invoke(gpuDeviceCreateTextureView, device, fontTexture);
        sampler = invoke(gpuDeviceCreateSampler, device,
                addressModeClamp, addressModeClamp, filterModeLinear, filterModeLinear,
                Integer.valueOf(1), OptionalDouble.empty());
        invoke(encoderWriteToTexture, encoder, fontTexture, atlas.pixels.duplicate(),
                Integer.valueOf(0), Integer.valueOf(0), Integer.valueOf(0), Integer.valueOf(0),
                Integer.valueOf(atlas.texWidth), Integer.valueOf(atlas.texHeight));

        layout = invoke(renderPassLayoutSimple, null, "ninevoxel_overlay", targetFormat, Integer.valueOf(1));
        subpass = invoke(renderPassLayoutSubpass, layout, Integer.valueOf(0));

        Object vertModule = createSpvModule("overlay.vert.spv", shaderTypeVertex);
        Object fragModule = createSpvModule("overlay.frag.spv", shaderTypeFragment);
        Object vertexBufferDesc = vertexBufferCtor.newInstance(Integer.valueOf(0), Integer.valueOf(32), Integer.valueOf(0));
        Object attrPos = attribBindingCtor.newInstance(Integer.valueOf(0), Integer.valueOf(0), Integer.valueOf(0), formatByName("RG32_FLOAT"));
        Object attrUv = attribBindingCtor.newInstance(Integer.valueOf(0), Integer.valueOf(1), Integer.valueOf(8), formatByName("RG32_FLOAT"));
        Object attrColor = attribBindingCtor.newInstance(Integer.valueOf(0), Integer.valueOf(2), Integer.valueOf(16), formatByName("RGBA32_FLOAT"));
        Object uniform = uniformCtor.newInstance("uTexture", Integer.valueOf(0), Integer.valueOf(0),
                uniformTypeSampler, null);
        Object colorTarget = colorTargetStateCtor.newInstance(blendFunctionTranslucent);
        Object createInfo = createInfoCtor.newInstance(
                "ninevoxel_overlay",
                Arrays.asList(vertModule, fragModule),
                Arrays.asList(vertexBufferDesc),
                Arrays.asList(attrPos, attrUv, attrColor),
                Arrays.asList(uniform),
                Integer.valueOf(0),
                null,
                polygonModeFill,
                Boolean.FALSE,
                Arrays.asList(colorTarget),
                primitiveTopologyTriangles,
                subpass);
        Object pending = invoke(gpuDeviceCompilePipeline, device, createInfo);
        Object compiled = invoke(pendingFinishCompile, pending);
        if (compiled == null) {
            throw new IllegalStateException("RenderPearl overlay pipeline compilation failed");
        }
        pipeline = compiled;
        System.err.println("[ninevoxel-overlay] RenderPearl backend ready: targetFormat=" + targetFormat);
    }

    private Object createSpvModule(String resourceName, Object shaderType) throws Throwable {
        byte[] bytes = readResource(RESOURCE_DIR + resourceName);
        // SPIR-V 为小端字节序；RenderPearl 的反射会按 ByteBuffer 自身的 order 读取字，
        // 默认 BIG_ENDIAN 会把字读反，导致顶点属性 / uniform 反射失效。
        ByteBuffer direct = ByteBuffer.allocateDirect(bytes.length).order(ByteOrder.LITTLE_ENDIAN);
        direct.put(bytes);
        direct.flip();
        return invoke(gpuDeviceCreateSpvModule, device, resourceName, direct, shaderType, "main");
    }

    private static byte[] readResource(String path) throws Throwable {
        InputStream in = RenderPearlBackend.class.getResourceAsStream(path);
        if (in == null) {
            throw new IllegalStateException("missing shader resource: " + path);
        }
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            int n;
            while ((n = in.read(buf)) >= 0) {
                out.write(buf, 0, n);
            }
            return out.toByteArray();
        } finally {
            try {
                in.close();
            } catch (Throwable ignored) {
                // 资源关闭失败无需处理。
            }
        }
    }

    @Override
    public int[] framebufferSize(long window) throws Throwable {
        try {
            Object target = currentRenderTarget();
            Object colorTexture = invoke(renderTargetGetColorTexture, target);
            int w = ((Integer) invoke(textureGetWidth, colorTexture, Integer.valueOf(0))).intValue();
            int h = ((Integer) invoke(textureGetHeight, colorTexture, Integer.valueOf(0))).intValue();
            if (w <= 0 || h <= 0) {
                return null;
            }
            return new int[]{w, h};
        } catch (Throwable ignored) {
            return null;
        }
    }

    @Override
    public boolean requiresReinitOnWindowChange() {
        // RenderPearl 资源挂在游戏 GPU 设备上，不依赖 OpenGL 上下文。
        return false;
    }

    @Override
    public void draw(VertexBatch batch, int width, int height) throws Throwable {
        if (pipeline == null) {
            if (atlas == null) {
                return;
            }
            init(atlas);
        }
        if (batch.vertices <= 0 || width <= 0 || height <= 0) {
            return;
        }
        ensureVertexBuffer(batch.vertices * VertexBatch.FLOATS_PER_VERTEX * 4);
        vertexBuffer.clear();
        float halfW = width * 0.5f;
        float halfH = height * 0.5f;
        float[] src = batch.data;
        int floats = batch.vertices * VertexBatch.FLOATS_PER_VERTEX;
        for (int i = 0; i < floats; i += VertexBatch.FLOATS_PER_VERTEX) {
            // VertexBatch 顶点：x, y, u, v, r, g, b, a（像素坐标，左上角原点）。
            // RenderPearl 与 Minecraft GUI 使用同一套 NDC 约定（+Y 向上，最终呈现时由后端处理）。
            vertexBuffer.putFloat(src[i] / halfW - 1.0f);
            vertexBuffer.putFloat(1.0f - src[i + 1] / halfH);
            vertexBuffer.putFloat(src[i + 2]);
            vertexBuffer.putFloat(src[i + 3]);
            vertexBuffer.putFloat(src[i + 4]);
            vertexBuffer.putFloat(src[i + 5]);
            vertexBuffer.putFloat(src[i + 6]);
            vertexBuffer.putFloat(src[i + 7]);
        }
        vertexBuffer.flip();

        Object transientMemory = invoke(encoderTransientMemory, encoder);
        Object slice = invoke(transientUploadStaging, transientMemory, vertexBuffer,
                Long.valueOf(16L), Integer.valueOf(usageVertex));
        if (slice == null) {
            return;
        }

        Object target = currentRenderTarget();
        Object colorView = invoke(renderTargetGetColorTextureView, target);
        Object builder = invoke(descriptorBuilder, null, layout);
        invoke(builderWithAttachment, builder, colorView);
        Object descriptor = invoke(builderBuild, builder);
        Object pass = invoke(encoderCreateRenderPass, encoder, descriptor);
        try {
            invoke(renderPassSetPipeline, pass, pipeline);
            invoke(renderPassSetViewport, pass,
                    Integer.valueOf(0), Integer.valueOf(0), Integer.valueOf(width), Integer.valueOf(height));
            invoke(renderPassSetUniformViewSampler, pass, "uTexture", fontView, sampler);
            invoke(renderPassSetVertexBuffer, pass, Integer.valueOf(0), slice);
            invoke(renderPassDraw, pass, Integer.valueOf(batch.vertices), Integer.valueOf(1),
                    Integer.valueOf(0), Integer.valueOf(0));
        } finally {
            invoke(renderPassClose, pass);
        }
    }

    @Override
    public int pollKeys(long window) {
        ByteBuffer state = SDLKeyboard.SDL_GetKeyboardState();
        if (state == null) {
            return 0;
        }
        int keys = 0;
        if (pressed(state, SDLScancode.SDL_SCANCODE_LSHIFT)
                || pressed(state, SDLScancode.SDL_SCANCODE_RSHIFT)) {
            keys |= BIT_SHIFT;
        }
        if (pressed(state, SDLScancode.SDL_SCANCODE_TAB)) {
            keys |= BIT_TAB;
        }
        if (pressed(state, SDLScancode.SDL_SCANCODE_ESCAPE)) {
            keys |= BIT_ESCAPE;
        }
        return keys;
    }

    private static boolean pressed(ByteBuffer state, int scancode) {
        return scancode >= 0 && scancode < state.limit() && state.get(scancode) != 0;
    }

    @Override
    public boolean isKeyDown(long window, String keyToken) {
        ByteBuffer state = SDLKeyboard.SDL_GetKeyboardState();
        if (state == null) {
            return false;
        }
        if ("Shift".equals(keyToken)) {
            return pressed(state, 225) || pressed(state, 229);
        }
        if ("Ctrl".equals(keyToken)) {
            return pressed(state, 224) || pressed(state, 228);
        }
        if ("Alt".equals(keyToken)) {
            return pressed(state, 226) || pressed(state, 230);
        }
        int scancode = sdlScancode(keyToken);
        return scancode >= 0 && pressed(state, scancode);
    }

    private static int sdlScancode(String token) {
        if (token == null || token.isEmpty()) {
            return -1;
        }
        if (token.length() == 1) {
            char c = token.charAt(0);
            if (c >= 'A' && c <= 'Z') {
                return 4 + (c - 'A');
            }
            if (c >= '1' && c <= '9') {
                return 30 + (c - '1');
            }
            if (c == '0') {
                return 39;
            }
            switch (c) {
                case '-': return 45;
                case '=': return 46;
                case '[': return 47;
                case ']': return 48;
                case '\\': return 49;
                case ';': return 51;
                case '\'': return 52;
                case '`': return 53;
                case ',': return 54;
                case '.': return 55;
                case '/': return 56;
                default: return -1;
            }
        }
        if ("Enter".equals(token)) return 40;
        if ("Tab".equals(token)) return 43;
        if ("Space".equals(token)) return 44;
        if (token.length() >= 2 && token.charAt(0) == 'F') {
            try {
                int number = Integer.parseInt(token.substring(1));
                if (number >= 1 && number <= 12) {
                    return 58 + (number - 1);
                }
            } catch (NumberFormatException ignored) {
                return -1;
            }
        }
        return -1;
    }

    @Override
    public int[] pollMouse(long window, int fbWidth, int fbHeight) {
        try {
            cursorXScratch.clear();
            cursorYScratch.clear();
            int buttons = SDLMouse.SDL_GetMouseState(cursorXScratch, cursorYScratch);
            windowWidthScratch.clear();
            windowHeightScratch.clear();
            if (!SDLVideo.SDL_GetWindowSize(window, windowWidthScratch, windowHeightScratch)) {
                return null;
            }
            int winWidth = windowWidthScratch.get(0);
            int winHeight = windowHeightScratch.get(0);
            if (winWidth <= 0 || winHeight <= 0) {
                return null;
            }
            float cursorX = cursorXScratch.get(0);
            float cursorY = cursorYScratch.get(0);
            int x = (int) (cursorX * fbWidth / winWidth);
            int y = (int) (cursorY * fbHeight / winHeight);
            int left = (buttons & SDLMouse.SDL_BUTTON_LMASK) != 0 ? 1 : 0;
            return new int[]{x, y, left};
        } catch (Throwable ignored) {
            return null;
        }
    }

    @Override
    public void setInputCaptured(long window, boolean captured) {
        try {
            if (captured) {
                if (window == 0L || cursorModeSaved) {
                    return;
                }
                savedRelativeMouseMode = SDLMouse.SDL_GetWindowRelativeMouseMode(window);
                cursorModeSaved = true;
                SDLMouse.SDL_SetWindowRelativeMouseMode(window, false);
                SDLMouse.SDL_ShowCursor();
            } else if (cursorModeSaved) {
                SDLMouse.SDL_SetWindowRelativeMouseMode(window, savedRelativeMouseMode);
                cursorModeSaved = false;
            }
        } catch (Throwable ignored) {
            // 光标模式切换失败不影响覆盖层绘制。
        }
    }

    @Override
    public String gpu() {
        try {
            if (device == null) {
                ensureReflection();
                device = invoke(renderSystemGetDevice, null);
            }
            Object info = invoke(gpuDeviceGetDeviceInfo, device);
            Object name = invoke(deviceInfoName, info);
            if (name != null) {
                return String.valueOf(name);
            }
        } catch (Throwable ignored) {
            // 诊断信息失败时回退。
        }
        return "RenderPearl";
    }

    @Override
    public String describe() {
        return "RenderPearl · GameRenderer 帧末 Hook";
    }

    // ===== 反射辅助 =====

    private Object currentRenderTarget() throws Throwable {
        Object mc = invoke(minecraftGetInstance, null);
        if (mc == null) {
            throw new IllegalStateException("Minecraft instance unavailable");
        }
        Object gameRenderer = mc.getClass().getField("gameRenderer").get(mc);
        return invoke(gameRendererMainRenderTarget, gameRenderer);
    }

    private void ensureVertexBuffer(int bytes) {
        if (vertexBuffer != null && vertexBuffer.capacity() >= bytes) {
            return;
        }
        int capacity = Math.max(bytes, 8192);
        vertexBuffer = ByteBuffer.allocateDirect(capacity).order(ByteOrder.nativeOrder());
    }

    private Object formatByName(String name) throws Throwable {
        return gpuFormatClass().getField(name).get(null);
    }

    private Class<?> gpuFormatClass() throws Throwable {
        return loadClass("com.mojang.renderpearl.api.GpuFormat");
    }

    private static Class<?> loadClass(String name) throws Throwable {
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

    private void ensureReflection() throws Throwable {
        if (reflectionReady) {
            return;
        }
        Class<?> gpuDeviceClass = loadClass("com.mojang.renderpearl.api.device.GpuDevice");
        Class<?> commandEncoderClass = loadClass("com.mojang.renderpearl.api.commands.CommandEncoder");
        Class<?> renderPassClass = loadClass("com.mojang.renderpearl.api.commands.RenderPass");
        Class<?> descriptorClass = loadClass("com.mojang.renderpearl.api.commands.RenderPassDescriptor");
        Class<?> descriptorBuilderClass = loadClass("com.mojang.renderpearl.api.commands.RenderPassDescriptor$Builder");
        Class<?> gpuTextureClass = loadClass("com.mojang.renderpearl.api.textures.GpuTexture");
        Class<?> gpuTextureViewClass = loadClass("com.mojang.renderpearl.api.textures.GpuTextureView");
        Class<?> gpuSamplerClass = loadClass("com.mojang.renderpearl.api.textures.GpuSampler");
        Class<?> gpuFormatClass = gpuFormatClass();
        Class<?> gpuBufferClass = loadClass("com.mojang.renderpearl.api.buffers.GpuBuffer");
        Class<?> transientMemoryClass = loadClass("com.mojang.renderpearl.api.buffers.TransientMemory");
        Class<?> shaerTypeClass = loadClass("com.mojang.renderpearl.api.pipeline.ShaderType");
        Class<?> uniformTypeClass = loadClass("com.mojang.renderpearl.api.pipeline.UniformType");
        Class<?> polygonModeClass = loadClass("com.mojang.renderpearl.api.pipeline.PolygonMode");
        Class<?> primitiveTopologyClass = loadClass("com.mojang.renderpearl.api.pipeline.PrimitiveTopology");
        Class<?> blendFunctionClass = loadClass("com.mojang.renderpearl.api.pipeline.BlendFunction");
        Class<?> colorTargetStateClass = loadClass("com.mojang.renderpearl.api.pipeline.ColorTargetState");
        Class<?> depthStencilStateClass = loadClass("com.mojang.renderpearl.api.pipeline.DepthStencilState");
        Class<?> renderPassLayoutClass = loadClass("com.mojang.renderpearl.api.pipeline.RenderPassLayout");
        Class<?> subpassClass = loadClass("com.mojang.renderpearl.api.pipeline.RenderPassLayout$Subpass");
        Class<?> createInfoClass = loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline$CreateInfo");
        Class<?> pendingClass = loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline$Pending");
        Class<?> vertexBufferClass = loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline$CreateInfo$VertexBuffer");
        Class<?> attribBindingClass = loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline$CreateInfo$AttribBinding");
        Class<?> uniformClass = loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline$CreateInfo$Uniform");
        Class<?> renderSystemClass = loadClass("com.mojang.blaze3d.systems.RenderSystem");
        Class<?> minecraftClass = loadClass("net.minecraft.client.Minecraft");
        Class<?> windowClass = loadClass("com.mojang.blaze3d.platform.Window");
        Class<?> gameRendererClass = loadClass("net.minecraft.client.renderer.GameRenderer");
        Class<?> renderTargetClass = loadClass("com.mojang.blaze3d.pipeline.RenderTarget");
        Class<?> deviceInfoClass = loadClass("com.mojang.renderpearl.api.device.DeviceInfo");

        renderSystemGetDevice = renderSystemClass.getMethod("getDevice");
        gpuDeviceCreateCommandEncoder = gpuDeviceClass.getMethod("createCommandEncoder");
        gpuDeviceCreateTexture = gpuDeviceClass.getMethod("createTexture",
                String.class, int.class, gpuFormatClass, int.class, int.class, int.class, int.class);
        gpuDeviceCreateTextureView = gpuDeviceClass.getMethod("createTextureView", gpuTextureClass);
        gpuDeviceCreateSampler = gpuDeviceClass.getMethod("createSampler",
                loadClass("com.mojang.renderpearl.api.textures.AddressMode"),
                loadClass("com.mojang.renderpearl.api.textures.AddressMode"),
                loadClass("com.mojang.renderpearl.api.textures.FilterMode"),
                loadClass("com.mojang.renderpearl.api.textures.FilterMode"),
                int.class, OptionalDouble.class);
        gpuDeviceCreateSpvModule = gpuDeviceClass.getMethod("createSpvModule",
                String.class, ByteBuffer.class, shaerTypeClass, String.class);
        gpuDeviceCompilePipeline = gpuDeviceClass.getMethod("compilePipeline", createInfoClass);
        gpuDeviceGetDeviceInfo = gpuDeviceClass.getMethod("getDeviceInfo");
        deviceInfoName = deviceInfoClass.getMethod("name");

        encoderCreateRenderPass = commandEncoderClass.getMethod("createRenderPass", descriptorClass);
        encoderTransientMemory = commandEncoderClass.getMethod("transientMemory");
        encoderWriteToTexture = commandEncoderClass.getMethod("writeToTexture",
                gpuTextureClass, ByteBuffer.class, int.class, int.class, int.class, int.class, int.class, int.class);
        transientUploadStaging = transientMemoryClass.getMethod("uploadStaging",
                ByteBuffer.class, long.class, int.class);
        pendingFinishCompile = pendingClass.getMethod("finishCompile");

        textureGetWidth = gpuTextureClass.getMethod("getWidth", int.class);
        textureGetHeight = gpuTextureClass.getMethod("getHeight", int.class);
        textureGetFormat = gpuTextureClass.getMethod("getFormat");

        renderPassLayoutSimple = renderPassLayoutClass.getMethod("simple", String.class, gpuFormatClass, int.class);
        renderPassLayoutSubpass = renderPassLayoutClass.getMethod("subpass", int.class);
        descriptorBuilder = descriptorClass.getMethod("builder", renderPassLayoutClass);
        builderWithAttachment = descriptorBuilderClass.getMethod("withAttachment", gpuTextureViewClass);
        builderBuild = descriptorBuilderClass.getMethod("build");
        renderPassSetPipeline = renderPassClass.getMethod("setPipeline",
                loadClass("com.mojang.renderpearl.api.pipeline.CompiledRenderPipeline"));
        renderPassSetUniformViewSampler = renderPassClass.getMethod("setUniform",
                String.class, gpuTextureViewClass, gpuSamplerClass);
        renderPassSetViewport = renderPassClass.getMethod("setViewport", int.class, int.class, int.class, int.class);
        renderPassSetVertexBuffer = renderPassClass.getMethod("setVertexBuffer",
                int.class, loadClass("com.mojang.renderpearl.api.buffers.GpuBufferSlice"));
        renderPassDraw = renderPassClass.getMethod("draw", int.class, int.class, int.class, int.class);
        renderPassClose = renderPassClass.getMethod("close");

        minecraftGetInstance = minecraftClass.getMethod("getInstance");
        minecraftGetWindow = minecraftClass.getMethod("getWindow");
        windowHandle = windowClass.getMethod("handle");
        gameRendererMainRenderTarget = gameRendererClass.getMethod("mainRenderTarget");
        renderTargetGetColorTexture = renderTargetClass.getMethod("getColorTexture");
        renderTargetGetColorTextureView = renderTargetClass.getMethod("getColorTextureView");

        Class<?> listClass = java.util.List.class;
        createInfoCtor = createInfoClass.getConstructor(
                String.class, listClass, listClass, listClass, listClass,
                int.class, depthStencilStateClass, polygonModeClass, boolean.class,
                listClass, primitiveTopologyClass, subpassClass);
        vertexBufferCtor = vertexBufferClass.getConstructor(int.class, int.class, int.class);
        attribBindingCtor = attribBindingClass.getConstructor(int.class, int.class, int.class, gpuFormatClass);
        uniformCtor = uniformClass.getConstructor(String.class, int.class, int.class, uniformTypeClass, gpuFormatClass);
        colorTargetStateCtor = colorTargetStateClass.getConstructor(blendFunctionClass);

        shaderTypeVertex = enumConstant(shaerTypeClass, "VERTEX");
        shaderTypeFragment = enumConstant(shaerTypeClass, "FRAGMENT");
        uniformTypeSampler = enumConstant(uniformTypeClass, "COMBINED_IMAGE_SAMPLER");
        polygonModeFill = enumConstant(polygonModeClass, "FILL");
        primitiveTopologyTriangles = enumConstant(primitiveTopologyClass, "TRIANGLES");
        blendFunctionTranslucent = blendFunctionClass.getField("TRANSLUCENT").get(null);
        formatRgba8Unorm = gpuFormatClass.getField("RGBA8_UNORM").get(null);
        addressModeClamp = enumConstant(loadClass("com.mojang.renderpearl.api.textures.AddressMode"), "CLAMP_TO_EDGE");
        filterModeLinear = enumConstant(loadClass("com.mojang.renderpearl.api.textures.FilterMode"), "LINEAR");

        usageVertex = gpuBufferClass.getField("USAGE_VERTEX").getInt(null);
        usageTextureBinding = gpuTextureClass.getField("USAGE_TEXTURE_BINDING").getInt(null);
        usageCopyDst = gpuTextureClass.getField("USAGE_COPY_DST").getInt(null);
        reflectionReady = true;
    }

    @SuppressWarnings({"unchecked", "rawtypes"})
    private static Object enumConstant(Class<?> enumClass, String name) {
        return Enum.valueOf((Class<? extends Enum>) enumClass, name);
    }

    private static Object invoke(Method method, Object target, Object... args) throws Throwable {
        try {
            return method.invoke(target, args);
        } catch (InvocationTargetException e) {
            Throwable cause = e.getCause();
            if (cause != null) {
                throw cause;
            }
            throw e;
        }
    }
}
