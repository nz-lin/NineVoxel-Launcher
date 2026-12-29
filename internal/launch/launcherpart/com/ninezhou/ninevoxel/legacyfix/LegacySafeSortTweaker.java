package com.ninezhou.ninevoxel.legacyfix;

import java.io.File;
import java.lang.reflect.Field;
import java.util.Arrays;
import java.util.Comparator;
import java.util.List;
import java.util.Map;

import net.minecraft.launchwrapper.ITweaker;
import net.minecraft.launchwrapper.Launch;
import net.minecraft.launchwrapper.LaunchClassLoader;

/**
 * 以不修改 modCount 的方式对 LaunchWrapper 的 tweakers 列表排序。
 *
 * <p>排序规则沿用 FML 1.7.2 的语义：本替换器最先执行，CoreModManager 的
 * FMLPluginWrapper 读取私有 sortIndex，其它 tweaker 读取 tweakSorting 映射，
 * 未声明者默认为 0。排序对象是列表副本，写回使用 List.set；因此 LaunchWrapper
 * 在迭代期间持有的 Iterator 不会因排序而失效。</p>
 */
public final class LegacySafeSortTweaker implements ITweaker {
    private boolean sorted;

    @Override
    public void acceptOptions(List<String> args, File gameDir, File assetsDir, String profile) {
    }

    @Override
    public void injectIntoClassLoader(LaunchClassLoader classLoader) {
        if (sorted) {
            return;
        }
        sorted = true;
        sortOnce();
    }

    @Override
    public String getLaunchTarget() {
        return "";
    }

    @Override
    public String[] getLaunchArguments() {
        return new String[0];
    }

    @SuppressWarnings("unchecked")
    private void sortOnce() {
        try {
            Object raw = Launch.blackboard.get("Tweaks");
            if (!(raw instanceof List)) {
                return;
            }
            List<Object> original = (List<Object>) raw;
            int size = original.size();
            if (size < 2) {
                return;
            }
            Comparator<Object> comparator = createComparator();
            Object[] ordered = original.toArray(new Object[size]);
            Arrays.sort(ordered, comparator);
            for (int index = 0; index < size; index++) {
                original.set(index, ordered[index]);
            }
            System.out.println("[ninevoxel] 已按旧版 Forge 规则安全重排 tweaker");
        } catch (Throwable failure) {
            // 排序失败不能阻断游戏；至少已经避开了原 FML 排序造成的 CME。
            System.err.println("[ninevoxel] Forge 1.7.2 tweaker 安全排序失败：" + failure);
        }
    }

    private static Comparator<Object> createComparator() throws Exception {
        Class<?> coreModManager = Class.forName("cpw.mods.fml.relauncher.CoreModManager");
        Field sortingField = coreModManager.getDeclaredField("tweakSorting");
        sortingField.setAccessible(true);
        final Map<?, ?> tweakSorting = (Map<?, ?>) sortingField.get(null);
        Class<?> wrapperClass =
                Class.forName("cpw.mods.fml.relauncher.CoreModManager$FMLPluginWrapper");
        final Field sortIndexField = wrapperClass.getDeclaredField("sortIndex");
        sortIndexField.setAccessible(true);

        return new Comparator<Object>() {
            @Override
            public int compare(Object left, Object right) {
                int leftIndex = indexOf(left, wrapperClass, sortIndexField, tweakSorting);
                int rightIndex = indexOf(right, wrapperClass, sortIndexField, tweakSorting);
                if (leftIndex < rightIndex) {
                    return -1;
                }
                if (leftIndex > rightIndex) {
                    return 1;
                }
                return 0;
            }

            private int indexOf(Object tweaker, Class<?> pluginWrapperClass,
                                Field sortIndex, Map<?, ?> sorting) {
                if (tweaker instanceof LegacySafeSortTweaker) {
                    return Integer.MIN_VALUE;
                }
                try {
                    if (pluginWrapperClass.isInstance(tweaker)) {
                        return sortIndex.getInt(tweaker);
                    }
                    Object declared = sorting.get(tweaker.getClass().getName());
                    if (declared instanceof Integer) {
                        return ((Integer) declared).intValue();
                    }
                } catch (Throwable ignored) {
                    // 某个加载器实现无法读取排序字段时按默认值 0 处理。
                }
                return 0;
            }
        };
    }
}
