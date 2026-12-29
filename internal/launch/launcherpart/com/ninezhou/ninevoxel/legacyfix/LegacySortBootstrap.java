package com.ninezhou.ninevoxel.legacyfix;

import java.io.File;
import java.util.List;

import net.minecraft.launchwrapper.ITweaker;
import net.minecraft.launchwrapper.Launch;
import net.minecraft.launchwrapper.LaunchClassLoader;

/**
 * Forge 1.7.2 的启动顺序兼容入口。
 *
 * <p>为什么需要它：JDK 8u20 起 {@code Collections.sort} 会通过 {@code List.sort}
 * 增加列表的 modCount；而 Forge 1.7.2 的
 * {@code FMLInjectionAndSortingTweaker} 在 LaunchWrapper 正迭代 tweakers 列表时
 * 排序该列表，导致后续 {@code iterator.remove()} 抛
 * {@code ConcurrentModificationException}。这里在 FML 注入完级联 tweaker 后追加一个
 * 替换器，把排序动作改成“先排副本、再用 set 写回”，不改 modCount。</p>
 */
public final class LegacySortBootstrap implements ITweaker {
    private static final String REPLACER_CLASS =
            "com.ninezhou.ninevoxel.legacyfix.LegacySortReplacer";

    @Override
    public void acceptOptions(List<String> args, File gameDir, File assetsDir, String profile) {
    }

    @Override
    public void injectIntoClassLoader(LaunchClassLoader classLoader) {
        Object raw = Launch.blackboard.get("TweakClasses");
        if (!(raw instanceof List)) {
            return;
        }
        List<?> classes = (List<?>) raw;
        if (!classes.contains(REPLACER_CLASS)) {
            @SuppressWarnings("unchecked")
            List<Object> mutable = (List<Object>) classes;
            mutable.add(REPLACER_CLASS);
        }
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
