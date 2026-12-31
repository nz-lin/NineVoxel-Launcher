package com.ninezhou.ninevoxel.overlay;

import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.lang.reflect.Modifier;
import java.util.Locale;

/**
 * 从当前 Minecraft 客户端读取「游戏信息 HUD」所需状态（纯反射，不依赖加载器 API）。
 *
 * <p>同时兼容两套命名：</p>
 * <ul>
 *   <li>现代版本（1.17+ / 26.x，Mojang 官方命名）：{@code Minecraft.getInstance()}、
 *       {@code player}、{@code getX()}、{@code level()}、{@code gameMode.getPlayerMode()}、
 *       {@code level().dimension().identifier()}、{@code getFoodData().getFoodLevel()}；</li>
 *   <li>旧版本（1.7.10–1.16，MCP 命名及 SRG 混淆名）：{@code getMinecraft()}/{@code func_71410_x}、
 *       {@code thePlayer}/{@code player}/{@code field_71439_g}、{@code posX/posY/posZ} 字段、
 *       {@code rotationYaw}、{@code worldObj/world}、整数 {@code dimension}、
 *       {@code playerController.getCurrentGameMode()}、{@code getFoodStats().getFoodLevel()}、
 *       {@code experienceLevel} 等。Forge 1.7.10 运行时会把类重映射为 MCP 名，
 *       而原版混淆 Jar 只有 SRG 名，两条路径都覆盖。</li>
 * </ul>
 *
 * <p>解析按成员逐个降级：核心成员（实例、玩家、坐标）缺失才判定不可用，朝向/维度/生命/
 * 饥饿/经验等可选成员缺失只影响对应字段。类名/方法名完全不匹配时（如未知加载器重映射）
 * 安静地退化为「不可用」，不影响覆盖层其它功能与游戏运行。</p>
 *
 * <p>线程：只在渲染线程的呈现钩子里采样，不跨线程访问游戏对象。</p>
 */
final class MinecraftAccess {

    /** 复用快照对象，避免每次采样分配。 */
    static final class Snapshot {
        boolean available;
        String gameMode = "--";
        double x;
        double y;
        double z;
        String dimension = "";
        String facing = "";
        float health;
        float maxHealth;
        int food;
        int xpLevel;
    }

    private static final long RESOLVE_RETRY_NANOS = 3000000000L;
    private static final String[] FACING_LABELS = {"南", "西南", "西", "西北", "北", "东北", "东", "东南"};

    private static boolean resolved;
    private static long lastResolveAttemptNanos;

    // ===== 核心访问器（实例 → 玩家 → 世界 → 坐标） =====

    private static Reader instanceReader;
    private static Reader playerReader;
    private static Reader levelReader;
    private static Reader fallbackLevelReader;
    private static Reader xReader;
    private static Reader yReader;
    private static Reader zReader;
    private static Reader yawReader;

    // ===== 可选访问器（生命/饥饿/经验） =====

    private static Reader healthReader;
    private static Reader maxHealthReader;
    private static Reader foodDataReader;
    private static Reader foodLevelReader;
    private static Reader xpReader;

    // ===== 维度：现代 ResourceKey 路径 与 旧版整数路径 =====

    private static Reader dimensionKeyReader;
    private static Reader identifierReader;
    private static Reader playerDimensionReader;
    private static Reader levelDimensionReader;
    private static Reader dimensionProviderReader;
    private static Reader providerDimensionReader;

    // ===== 游戏模式：现代 gameMode / 旧版 playerController / 世界信息 / 玩家能力 =====

    private static Reader gameModeReader;
    private static Reader playerModeReader;
    private static Reader controllerReader;
    private static Reader controllerModeReader;
    private static Reader worldInfoReader;
    private static Reader worldInfoGameTypeReader;
    private static Reader creativeReader;
    private static Reader spectatorReader;

    private MinecraftAccess() {
    }

    /**
     * 通用成员读取器：把「无参方法调用 / 字段读取」以及链式访问（如
     * {@code player.getFoodStats().getFoodLevel()}）统一成一个对象。
     */
    private static final class Reader {
        private final Method method;
        private final Field field;
        private final Reader parent;

        Reader(Method method, Field field, Reader parent) {
            this.method = method;
            this.field = field;
            this.parent = parent;
        }

        /** 返回成员声明的返回类型 / 字段类型。 */
        Class<?> type() {
            return method != null ? method.getReturnType() : field.getType();
        }

        /** 从 root 读取值；parent 非空时先沿 parent 读取目标对象。 */
        Object read(Object root) throws Exception {
            Object target = parent == null ? root : parent.read(root);
            if (target == null) {
                if (parent == null && method != null && Modifier.isStatic(method.getModifiers())) {
                    return method.invoke(null);
                }
                if (parent == null && field != null && Modifier.isStatic(field.getModifiers())) {
                    return field.get(null);
                }
                return null;
            }
            return method != null ? method.invoke(target) : field.get(target);
        }
    }

    static void read(Snapshot out) {
        out.available = false;
        if (!ensureResolved()) {
            return;
        }
        try {
            Object minecraft = instanceReader.read(null);
            if (minecraft == null) {
                return;
            }
            Object player = playerReader.read(minecraft);
            if (player == null) {
                return;
            }
            Object level = levelReader != null ? safeRead(levelReader, player) : null;
            if (level == null && fallbackLevelReader != null) {
                level = safeRead(fallbackLevelReader, minecraft);
            }
            if (level == null) {
                return;
            }

            Double x = toDouble(safeRead(xReader, player));
            Double y = toDouble(safeRead(yReader, player));
            Double z = toDouble(safeRead(zReader, player));
            if (x == null || y == null || z == null) {
                return;
            }
            out.x = x.doubleValue();
            out.y = y.doubleValue();
            out.z = z.doubleValue();

            Float yaw = toFloat(safeRead(yawReader, player));
            out.facing = yaw != null ? facingLabel(yaw.floatValue()) : "";

            out.gameMode = readGameMode(minecraft, player, level);
            out.dimension = readDimension(player, level);

            Float health = toFloat(safeRead(healthReader, player));
            out.health = health != null ? health.floatValue() : 0f;
            Float maxHealth = toFloat(safeRead(maxHealthReader, player));
            out.maxHealth = maxHealth != null ? maxHealth.floatValue() : 0f;

            out.food = 0;
            if (foodDataReader != null && foodLevelReader != null) {
                Object foodData = safeRead(foodDataReader, player);
                Integer food = toInt(safeRead(foodLevelReader, foodData));
                if (food != null) {
                    out.food = food.intValue();
                }
            }
            Integer xp = toInt(safeRead(xpReader, player));
            out.xpLevel = xp != null ? xp.intValue() : 0;
            out.available = true;
        } catch (Throwable ignored) {
            out.available = false;
        }
    }

    private static String readGameMode(Object minecraft, Object player, Object level) {
        // 现代：Minecraft.gameMode (MultiPlayerGameMode#getPlayerMode)。
        try {
            if (gameModeReader != null && playerModeReader != null) {
                Object gameMode = gameModeReader.read(minecraft);
                if (gameMode != null) {
                    String mode = localizeGameMode(playerModeReader.read(gameMode));
                    if (mode != null) {
                        return mode;
                    }
                }
            }
        } catch (Throwable ignored) {
            // 尝试旧版路径。
        }
        // 旧版：Minecraft.playerController（1.7.10 的 currentGameType 或 1.8+ 的 getCurrentGameMode）。
        try {
            if (controllerReader != null && controllerModeReader != null) {
                Object controller = controllerReader.read(minecraft);
                if (controller != null) {
                    String mode = localizeGameMode(controllerModeReader.read(controller));
                    if (mode != null) {
                        return mode;
                    }
                }
            }
        } catch (Throwable ignored) {
            // 尝试世界信息路径。
        }
        // 旧版兜底：World.getWorldInfo().getGameType()。
        try {
            if (worldInfoReader != null && worldInfoGameTypeReader != null) {
                Object worldInfo = worldInfoReader.read(level);
                if (worldInfo != null) {
                    String mode = localizeGameMode(worldInfoGameTypeReader.read(worldInfo));
                    if (mode != null) {
                        return mode;
                    }
                }
            }
        } catch (Throwable ignored) {
            // 退回玩家布尔状态判断。
        }
        try {
            if (spectatorReader != null && Boolean.TRUE.equals(spectatorReader.read(player))) {
                return "旁观";
            }
        } catch (Throwable ignored) {
            // 尝试创造模式判断。
        }
        try {
            if (creativeReader != null && Boolean.TRUE.equals(creativeReader.read(player))) {
                return "创造";
            }
        } catch (Throwable ignored) {
            // 使用兜底文案。
        }
        return "生存";
    }

    /**
     * 把游戏模式对象转成中文；只有明确像是游戏模式（枚举名里含 SURVIVAL/CREATIVE/ADVENTURE/SPECTATOR）
     * 才接受，避免把 1.7.10 某些误命中的非游戏模式对象（如 WorldType）直接显示到 HUD。
     */
    private static String localizeGameMode(Object type) {
        if (type == null) {
            return null;
        }
        String raw = String.valueOf(type);
        String value = raw.toUpperCase(Locale.ROOT);
        if (value.indexOf("SPECTATOR") >= 0) {
            return "旁观";
        }
        if (value.indexOf("CREATIVE") >= 0) {
            return "创造";
        }
        if (value.indexOf("ADVENTURE") >= 0) {
            return "冒险";
        }
        if (value.indexOf("SURVIVAL") >= 0) {
            return "生存";
        }
        return null;
    }

    private static String readDimension(Object player, Object level) {
        // 现代：level.dimension().identifier() / location()。
        try {
            if (dimensionKeyReader != null && identifierReader != null) {
                Object key = dimensionKeyReader.read(level);
                if (key != null) {
                    Object id = identifierReader.read(key);
                    if (id != null) {
                        String localized = localizeDimension(String.valueOf(id));
                        if (!localized.isEmpty()) {
                            return localized;
                        }
                    }
                }
            }
        } catch (Throwable ignored) {
            // 尝试旧版整数维度。
        }
        // 旧版：Entity/World 的整数 dimension 字段（1.7.10–1.15）。
        String fromPlayer = dimensionFromNumber(safeRead(playerDimensionReader, player));
        if (!fromPlayer.isEmpty()) {
            return fromPlayer;
        }
        String fromLevel = dimensionFromNumber(safeRead(levelDimensionReader, level));
        if (!fromLevel.isEmpty()) {
            return fromLevel;
        }
        // 旧版兜底：World.provider.getDimension()。
        try {
            if (dimensionProviderReader != null && providerDimensionReader != null) {
                Object provider = dimensionProviderReader.read(level);
                if (provider != null) {
                    Object value = providerDimensionReader.read(provider);
                    if (value instanceof Number) {
                        return dimensionFromNumber(value);
                    }
                }
            }
        } catch (Throwable ignored) {
            // 无法确定维度时留空，由界面显示占位。
        }
        return "";
    }

    private static String dimensionFromNumber(Object value) {
        if (!(value instanceof Number)) {
            return "";
        }
        int dimension = ((Number) value).intValue();
        if (dimension == 0) {
            return "主世界";
        }
        if (dimension == -1) {
            return "下界";
        }
        if (dimension == 1) {
            return "末地";
        }
        return "维度 " + dimension;
    }

    private static String localizeDimension(String raw) {
        String value = raw.toLowerCase(Locale.ROOT);
        if ("minecraft:overworld".equals(value)) {
            return "主世界";
        }
        if ("minecraft:the_nether".equals(value) || "minecraft:nether".equals(value)) {
            return "下界";
        }
        if ("minecraft:the_end".equals(value) || "minecraft:end".equals(value)) {
            return "末地";
        }
        return raw;
    }

    private static String facingLabel(float yaw) {
        if (Float.isNaN(yaw) || Float.isInfinite(yaw)) {
            return "";
        }
        int index = Math.floorMod(Math.round(yaw / 45f), 8);
        return "朝" + FACING_LABELS[index];
    }

    private static boolean ensureResolved() {
        if (resolved) {
            return true;
        }
        long now = System.nanoTime();
        if (lastResolveAttemptNanos != 0L && now - lastResolveAttemptNanos < RESOLVE_RETRY_NANOS) {
            return false;
        }
        lastResolveAttemptNanos = now;
        try {
            Class<?> minecraftClass = loadMinecraftClass();
            if (minecraftClass == null) {
                return false;
            }

            Reader newInstance = firstNonNull(
                    methodReader(minecraftClass, "getInstance", "getMinecraft", "func_71410_x"),
                    fieldReader(minecraftClass, "instance", "theMinecraft", "field_71432_P"));
            Reader newPlayer = fieldReader(minecraftClass, "player", "localPlayer", "thePlayer", "field_71439_g");
            if (newInstance == null || newPlayer == null) {
                return false;
            }
            Class<?> playerClass = newPlayer.type();

            Reader newLevel = methodReader(playerClass, "level");
            if (newLevel == null) {
                newLevel = fieldReader(playerClass, "level", "world", "worldObj", "field_70170_p");
            }
            Reader newFallbackLevel = fieldReader(minecraftClass, "level", "world", "theWorld", "field_71441_e");

            Reader newX = firstNonNull(
                    methodReader(playerClass, "getX", "getPosX"),
                    fieldReader(playerClass, "posX", "x", "field_70165_t"));
            Reader newY = firstNonNull(
                    methodReader(playerClass, "getY", "getPosY"),
                    fieldReader(playerClass, "posY", "y", "field_70163_u"));
            Reader newZ = firstNonNull(
                    methodReader(playerClass, "getZ", "getPosZ"),
                    fieldReader(playerClass, "posZ", "z", "field_70161_v"));
            if (newX == null || newY == null || newZ == null) {
                return false;
            }

            Reader newYaw = firstNonNull(
                    methodReader(playerClass, "getYRot", "getRotationYaw"),
                    fieldReader(playerClass, "rotationYaw", "yRot", "field_70177_z"));
            Reader newHealth = methodReader(playerClass, "getHealth", "func_110143_aJ");
            Reader newMaxHealth = methodReader(playerClass, "getMaxHealth", "func_110138_aP");
            Reader newFoodData = methodReader(playerClass, "getFoodData", "getFoodStats", "func_71024_bL");
            Reader newFoodLevel = newFoodData != null
                    ? methodReader(newFoodData.type(), "getFoodLevel", "func_75116_a")
                    : null;
            Reader newXp = fieldReader(playerClass, "experienceLevel");

            Class<?> levelClass = newLevel != null
                    ? newLevel.type()
                    : (newFallbackLevel != null ? newFallbackLevel.type() : null);

            // 维度：现代 ResourceKey 路径。
            Reader newDimensionKey = levelClass != null ? methodReader(levelClass, "dimension") : null;
            Reader newIdentifier = newDimensionKey != null
                    ? firstNonNull(
                            methodReader(newDimensionKey.type(), "identifier", "location", "getLocation"),
                            fieldReader(newDimensionKey.type(), "location"))
                    : null;
            if (newIdentifier == null) {
                newDimensionKey = null;
            }
            // 维度：旧版整数路径（玩家上的 Entity.dimension 优先，其次世界上的同名字段）。
            Reader newPlayerDimension = fieldReader(playerClass, "dimension", "field_71093_bK");
            Reader newLevelDimension = levelClass != null ? fieldReader(levelClass, "dimension") : null;
            Reader newDimensionProvider = levelClass != null
                    ? fieldReader(levelClass, "provider", "field_73011_w")
                    : null;
            Reader newProviderDimension = newDimensionProvider != null
                    ? methodReader(newDimensionProvider.type(), "getDimension", "func_76574_g")
                    : null;
            if (newProviderDimension == null) {
                newDimensionProvider = null;
            }

            // 游戏模式：现代 gameMode.getPlayerMode()。
            Reader newGameMode = fieldReader(minecraftClass, "gameMode", "multiplayerGameMode");
            Reader newPlayerMode = newGameMode != null
                    ? methodReader(newGameMode.type(), "getPlayerMode")
                    : null;
            if (newPlayerMode == null) {
                newGameMode = null;
            }
            // 游戏模式：旧版 playerController。
            Reader newController = fieldReader(minecraftClass, "playerController", "field_71442_b");
            Reader newControllerMode = null;
            if (newController != null) {
                newControllerMode = firstNonNull(
                        methodReader(newController.type(),
                                "getCurrentGameMode", "getCurrentGameType", "func_178889_l"),
                        fieldReader(newController.type(), "currentGameType", "currentGameMode"));
            }
            // 游戏模式：旧版世界信息。
            Reader newWorldInfo = levelClass != null
                    ? firstNonNull(
                            methodReader(levelClass, "getWorldInfo", "func_72912_H"),
                            fieldReader(levelClass, "worldInfo", "theWorldInfo"))
                    : null;
            Reader newWorldGameType = newWorldInfo != null
                    ? firstNonNull(
                            methodReader(newWorldInfo.type(), "getGameType", "func_76067_t"),
                            fieldReader(newWorldInfo.type(), "theGameType", "gameType"))
                    : null;
            // 游戏模式兜底：玩家布尔状态（isCreative / capabilities.isCreativeMode / isSpectator）。
            Reader newCreative = methodReader(playerClass, "isCreative");
            if (newCreative == null) {
                Reader capabilities = fieldReader(playerClass, "capabilities", "field_71075_bZ");
                if (capabilities != null) {
                    newCreative = chain(capabilities,
                            fieldReader(capabilities.type(), "isCreativeMode", "field_82881_y"));
                }
            }
            Reader newSpectator = methodReader(playerClass, "isSpectator");

            // 全部解析成功后再写回静态字段，避免半解析状态。
            instanceReader = newInstance;
            playerReader = newPlayer;
            levelReader = newLevel;
            fallbackLevelReader = newFallbackLevel;
            xReader = newX;
            yReader = newY;
            zReader = newZ;
            yawReader = newYaw;
            healthReader = newHealth;
            maxHealthReader = newMaxHealth;
            foodDataReader = newFoodData;
            foodLevelReader = newFoodLevel;
            xpReader = newXp;
            dimensionKeyReader = newDimensionKey;
            identifierReader = newIdentifier;
            playerDimensionReader = newPlayerDimension;
            levelDimensionReader = newLevelDimension;
            dimensionProviderReader = newDimensionProvider;
            providerDimensionReader = newProviderDimension;
            gameModeReader = newGameMode;
            playerModeReader = newPlayerMode;
            controllerReader = newController;
            controllerModeReader = newControllerMode;
            worldInfoReader = newWorldInfo;
            worldInfoGameTypeReader = newWorldGameType;
            creativeReader = newCreative;
            spectatorReader = newSpectator;
            resolved = true;
            return true;
        } catch (Throwable ignored) {
            resolved = false;
            return false;
        }
    }

    /** 加载客户端主类；优先线程上下文类加载器（游戏/加载器环境），再退回本类加载器。 */
    private static Class<?> loadMinecraftClass() {
        try {
            ClassLoader loader = Thread.currentThread().getContextClassLoader();
            if (loader != null) {
                return Class.forName("net.minecraft.client.Minecraft", false, loader);
            }
        } catch (Throwable ignored) {
            // 退回默认加载方式。
        }
        try {
            return Class.forName("net.minecraft.client.Minecraft");
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Object safeRead(Reader reader, Object target) {
        if (reader == null || target == null) {
            return null;
        }
        try {
            return reader.read(target);
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Double toDouble(Object value) {
        return value instanceof Number ? Double.valueOf(((Number) value).doubleValue()) : null;
    }

    private static Float toFloat(Object value) {
        return value instanceof Number ? Float.valueOf(((Number) value).floatValue()) : null;
    }

    private static Integer toInt(Object value) {
        return value instanceof Number ? Integer.valueOf(((Number) value).intValue()) : null;
    }

    private static Reader firstNonNull(Reader first, Reader second) {
        return first != null ? first : second;
    }

    private static Reader methodReader(Class<?> owner, String... names) {
        if (owner == null) {
            return null;
        }
        for (int i = 0; i < names.length; i++) {
            Method method = findMethod(owner, names[i]);
            if (method != null) {
                return new Reader(method, null, null);
            }
        }
        return null;
    }

    private static Reader fieldReader(Class<?> owner, String... names) {
        if (owner == null) {
            return null;
        }
        for (int i = 0; i < names.length; i++) {
            Field field = findField(owner, names[i]);
            if (field != null) {
                return new Reader(null, field, null);
            }
        }
        return null;
    }

    private static Reader chain(Reader parent, Reader child) {
        if (parent == null || child == null) {
            return null;
        }
        return new Reader(child.method, child.field, parent);
    }

    private static Method findMethod(Class<?> owner, String name) {
        Class<?> current = owner;
        while (current != null) {
            try {
                Method method = current.getDeclaredMethod(name);
                method.setAccessible(true);
                return method;
            } catch (Throwable ignored) {
                current = current.getSuperclass();
            }
        }
        return null;
    }

    private static Field findField(Class<?> owner, String name) {
        Class<?> current = owner;
        while (current != null) {
            try {
                Field field = current.getDeclaredField(name);
                field.setAccessible(true);
                return field;
            } catch (Throwable ignored) {
                current = current.getSuperclass();
            }
        }
        return null;
    }
}
