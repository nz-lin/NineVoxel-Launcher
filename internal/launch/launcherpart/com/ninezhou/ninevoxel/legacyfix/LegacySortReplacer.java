package com.ninezhou.ninevoxel.legacyfix;

import java.io.File;
import java.util.List;

import net.minecraft.launchwrapper.ITweaker;
import net.minecraft.launchwrapper.Launch;
import net.minecraft.launchwrapper.LaunchClassLoader;

/**
 * 在 FML 的排序 tweaker 实例已创建、但尚未执行 acceptOptions 时替换它。
 *
 * <p>替换只发生在 tweakers 实例列表中：FML 构造函数已经把 coremod tweaker
 * 注入列表，因此替换不会丢掉任何 coremod。真正的排序由
 * {@link LegacySafeSortTweaker} 在进入类加载器时执行。</p>
 */
public final class LegacySortReplacer implements ITweaker {
    private static final String FML_SORTING_TWEAKER =
            "cpw.mods.fml.common.launcher.FMLInjectionAndSortingTweaker";

    public LegacySortReplacer() {
        try {
            Object raw = Launch.blackboard.get("Tweaks");
            if (!(raw instanceof List)) {
                return;
            }
            List<?> tweaks = (List<?>) raw;
            Class<?> sortingTweakerClass = Class.forName(FML_SORTING_TWEAKER);
            for (int index = 0; index < tweaks.size(); index++) {
                Object candidate = tweaks.get(index);
                if (candidate != null && sortingTweakerClass.isInstance(candidate)) {
                    @SuppressWarnings("unchecked")
                    List<Object> mutable = (List<Object>) tweaks;
                    mutable.set(index, new LegacySafeSortTweaker());
                    System.out.println("[ninevoxel] 已替换 Forge 1.7.2 的 tweak 排序步骤");
                }
            }
        } catch (Throwable failure) {
            System.err.println("[ninevoxel] 无法启用 Forge 1.7.2 tweak 排序兼容：" + failure);
        }
    }

    @Override
    public void acceptOptions(List<String> args, File gameDir, File assetsDir, String profile) {
    }

    @Override
    public void injectIntoClassLoader(LaunchClassLoader classLoader) {
    }

    @Override
    public String getLaunchTarget() {
        return "";
    }

    @Override
    public String[] getLaunchArguments() {
        return new String[0];
    }
}
