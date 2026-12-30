package com.ninezhou.ninevoxel.overlay;

import java.lang.reflect.Field;
import java.lang.reflect.Method;
import java.util.Locale;

/**
 * 从当前 Minecraft 客户端读取「游戏信息 HUD」所需状态（纯反射，不依赖加载器 API）。
 *
 * <p>目标版本 26.3 使用 Mojang 官方命名：{@code Minecraft.getInstance().player} 为
 * {@code LocalPlayer}，坐标/朝向/生命等来自 {@code Entity} 与 {@code Player}，
 * 游戏模式来自 {@code gameMode.getPlayerMode()}，维度标识为
 * {@code level().dimension().identifier()}。Fabric 等重映射环境或旧版本若类名/方法名
 * 不匹配，会安静地退化为「不可用」，不影响覆盖层其它功能与游戏运行。</p>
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

    private static Class<?> minecraftClass;
    private static Method getInstanceMethod;
    private static Field playerField;
    private static Field gameModeField;
    private static Method getPlayerModeMethod;
    private static Method getXMethod;
    private static Method getYMethod;
    private static Method getZMethod;
    private static Method getYRotMethod;
    private static Method getXRotMethod;
    private static Method levelMethod;
    private static Method dimensionMethod;
    private static Method identifierMethod;
    private static Method locationMethod;
    private static Method getHealthMethod;
    private static Method getMaxHealthMethod;
    private static Method getFoodDataMethod;
    private static Method getFoodLevelMethod;
    private static Method isCreativeMethod;
    private static Method isSpectatorMethod;
    private static Field experienceLevelField;

    private MinecraftAccess() {
    }

    static void read(Snapshot out) {
        out.available = false;
        if (!ensureResolved()) {
            return;
        }
        try {
            Object minecraft = getInstanceMethod.invoke(null);
            if (minecraft == null) {
                return;
            }
            Object player = playerField.get(minecraft);
            if (player == null) {
                return;
            }
            Object level = levelMethod.invoke(player);
            if (level == null) {
                return;
            }

            out.x = ((Number) getXMethod.invoke(player)).doubleValue();
            out.y = ((Number) getYMethod.invoke(player)).doubleValue();
            out.z = ((Number) getZMethod.invoke(player)).doubleValue();

            if (getYRotMethod != null && getXRotMethod != null) {
                float yaw = ((Number) getYRotMethod.invoke(player)).floatValue();
                out.facing = facingLabel(yaw);
            } else {
                out.facing = "";
            }

            out.gameMode = readGameMode(minecraft, player);
            out.dimension = readDimension(level);

            if (getHealthMethod != null) {
                out.health = ((Number) getHealthMethod.invoke(player)).floatValue();
            } else {
                out.health = 0f;
            }
            if (getMaxHealthMethod != null) {
                out.maxHealth = ((Number) getMaxHealthMethod.invoke(player)).floatValue();
            } else {
                out.maxHealth = 0f;
            }
            if (getFoodDataMethod != null && getFoodLevelMethod != null) {
                Object foodData = getFoodDataMethod.invoke(player);
                out.food = foodData == null ? 0 : ((Number) getFoodLevelMethod.invoke(foodData)).intValue();
            } else {
                out.food = 0;
            }
            if (experienceLevelField != null) {
                out.xpLevel = experienceLevelField.getInt(player);
            } else {
                out.xpLevel = 0;
            }
            out.available = true;
        } catch (Throwable ignored) {
            out.available = false;
        }
    }

    private static String readGameMode(Object minecraft, Object player) {
        try {
            if (gameModeField != null && getPlayerModeMethod != null) {
                Object gameMode = gameModeField.get(minecraft);
                if (gameMode != null) {
                    Object type = getPlayerModeMethod.invoke(gameMode);
                    if (type != null) {
                        return localizeGameMode(String.valueOf(type));
                    }
                }
            }
        } catch (Throwable ignored) {
            // 退回玩家布尔状态判断。
        }
        try {
            if (isSpectatorMethod != null && Boolean.TRUE.equals(isSpectatorMethod.invoke(player))) {
                return "旁观";
            }
            if (isCreativeMethod != null && Boolean.TRUE.equals(isCreativeMethod.invoke(player))) {
                return "创造";
            }
        } catch (Throwable ignored) {
            // 使用兜底文案。
        }
        return "生存";
    }

    private static String localizeGameMode(String raw) {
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
        return raw.isEmpty() ? "--" : raw;
    }

    private static String readDimension(Object level) {
        try {
            if (dimensionMethod == null) {
                return "";
            }
            Object key = dimensionMethod.invoke(level);
            if (key == null) {
                return "";
            }
            Object id = null;
            if (identifierMethod != null) {
                id = identifierMethod.invoke(key);
            } else if (locationMethod != null) {
                id = locationMethod.invoke(key);
            }
            if (id == null) {
                return "";
            }
            return localizeDimension(String.valueOf(id));
        } catch (Throwable ignored) {
            return "";
        }
    }

    private static String localizeDimension(String raw) {
        String value = raw.toLowerCase(Locale.ROOT);
        if ("minecraft:overworld".equals(value)) {
            return "主世界";
        }
        if ("minecraft:the_nether".equals(value)) {
            return "下界";
        }
        if ("minecraft:the_end".equals(value)) {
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
            ClassLoader loader = Thread.currentThread().getContextClassLoader();
            try {
                minecraftClass = Class.forName("net.minecraft.client.Minecraft", false, loader);
            } catch (Throwable ignored) {
                minecraftClass = Class.forName("net.minecraft.client.Minecraft");
            }
            getInstanceMethod = minecraftClass.getMethod("getInstance");
            playerField = findField(minecraftClass, "player", "localPlayer");
            if (playerField == null) {
                return false;
            }
            Class<?> playerClass = playerField.getType();
            getXMethod = playerClass.getMethod("getX");
            getYMethod = playerClass.getMethod("getY");
            getZMethod = playerClass.getMethod("getZ");
            levelMethod = playerClass.getMethod("level");

            gameModeField = findField(minecraftClass, "gameMode", "multiplayerGameMode");
            if (gameModeField != null) {
                getPlayerModeMethod = findMethod(gameModeField.getType(), "getPlayerMode");
            }
            getYRotMethod = findMethod(playerClass, "getYRot");
            getXRotMethod = findMethod(playerClass, "getXRot");
            getHealthMethod = findMethod(playerClass, "getHealth");
            getMaxHealthMethod = findMethod(playerClass, "getMaxHealth");
            isCreativeMethod = findMethod(playerClass, "isCreative");
            isSpectatorMethod = findMethod(playerClass, "isSpectator");
            getFoodDataMethod = findMethod(playerClass, "getFoodData");
            if (getFoodDataMethod != null) {
                getFoodLevelMethod = findMethod(getFoodDataMethod.getReturnType(), "getFoodLevel");
            }
            experienceLevelField = findField(playerClass, "experienceLevel");

            dimensionMethod = findMethod(levelMethod.getReturnType(), "dimension");
            if (dimensionMethod != null) {
                Class<?> keyClass = dimensionMethod.getReturnType();
                identifierMethod = findMethod(keyClass, "identifier");
                if (identifierMethod == null) {
                    locationMethod = findMethod(keyClass, "location");
                }
            }
            resolved = true;
            return true;
        } catch (Throwable ignored) {
            resolved = false;
            return false;
        }
    }

    private static Method findMethod(Class<?> owner, String name) {
        try {
            Method method = owner.getMethod(name);
            method.setAccessible(true);
            return method;
        } catch (Throwable ignored) {
            return null;
        }
    }

    private static Field findField(Class<?> owner, String... names) {
        for (int i = 0; i < names.length; i++) {
            try {
                Field field = owner.getField(names[i]);
                field.setAccessible(true);
                return field;
            } catch (Throwable ignored) {
                // 尝试下一个候选名。
            }
        }
        return null;
    }
}
