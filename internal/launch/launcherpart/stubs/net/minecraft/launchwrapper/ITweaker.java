package net.minecraft.launchwrapper;

import java.io.File;
import java.util.List;

/**
 * 编译引导器内旧版 Forge 兼容 tweaker 时使用的最小接口声明。
 *
 * <p>运行期由游戏自带的 LaunchWrapper 提供真实接口；此文件只参与 javac 编译，
 * 不会进入内嵌的 classes 目录，也不得在运行期加载。</p>
 */
public interface ITweaker {
    void acceptOptions(List<String> args, File gameDir, File assetsDir, String profile);

    void injectIntoClassLoader(LaunchClassLoader classLoader);

    String getLaunchTarget();

    String[] getLaunchArguments();
}
