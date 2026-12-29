# 启动引导器（launcher part）

本目录存放**启动引导器**的 Java 源码与编译产物，由 `internal/launch/launcherpart.go`
通过 `go:embed` 内嵌进启动器二进制。

## 它解决什么

Windows 的 `CreateProcess` 对整条命令行有 32767 字符上限。装有加载器
（Forge / NeoForge）的实例会把大量依赖库塞进 `-cp`、`-p`，游戏参数
（`--accessToken`、`--userProperties`、`--tweakClass` 等）再叠上去就会超界。

引导器把**游戏主类与全部游戏参数**从命令行移到 stdin：

```
java <JVM 参数> -cp <引导器目录>:<classpath> com.ninezhou.ninevoxel.EntryPoint
  └─ stdin:
       mainClass net.minecraft.client.main.Main
       param --username
       param Steve
       ...
       launch
```

收到 `launch` 后，它在**同一个 JVM 里**反射调用游戏主类，不会产生第二个进程，
因此进程句柄、stdio 管道与退出码仍直接对应游戏本身。

附带收益：`--accessToken` 不再出现在任务管理器 / `ps` 的命令行里。

**不使用 EOF 作为启动信号**：启动器用「关闭 stdin」实现优雅停止，
`launch` 之后 stdin 保持打开，这条停止路径的语义才不会被破坏。

## 硬约束

**必须按 Java 8（class 版本 52.0）编译。** 1.12.2 及更早的实例运行在 Java 8 上，
Java 9+ 目标版本的字节码会直接抛 `UnsupportedClassVersionError`。
`internal/launch/launcherpart_test.go` 的 `TestLauncherPartIsJava8Bytecode`
会守住这条约束。

## 重新编译

改了本目录任何 `.java` 或 `stubs/` 下的编译期接口声明后，在仓库根目录执行
（PowerShell Core）：

```powershell
pwsh -File scripts/build-launcher-part.ps1 -JavacPath <javac.exe 路径>
```

脚本会先把 `stubs/` 里的 LaunchWrapper 最小接口声明编译到临时目录，再递归编译
本目录下的实际源码（含 `legacyfix/` 与 `LegacyWindowResizer.java`）。桩类不会
进入 `classes/`，运行期始终使用游戏自带的真实 LaunchWrapper 类。

编译产物 `classes/com/ninezhou/ninevoxel/EntryPoint.class` 需要提交到仓库：
构建时不依赖本机安装 JDK。

## 协议约定

| 行 | 含义 |
| --- | --- |
| `mainClass <全限定名>` | 游戏主类；必须出现在 `launch` 之前 |
| `param <值>` | 追加一个游戏参数，值里允许含空格 |
| `launch` | 立即反射调用主类 |

键与值的分隔符是**第一个空格**，因此值本身不需要转义；代价是值里不能含换行
（`buildLaunchScript` 会在写入前拒绝这种参数）。
未知键会被忽略，便于以后追加指令而不破坏旧版启动器。

### 旧版 Applet 窗口

原版 1.4.7、1.5.2 的入口不解析 `--width/--height`。计划为它们发送：

| 行 | 含义 |
| --- | --- |
| `legacyWindowMode applet` | 改用 AWT/Swing 包装窗口启动旧版 MinecraftApplet |
| `legacyWindowWidth <正整数>` | 客户区目标宽度（来自全局启动设置） |
| `legacyWindowHeight <正整数>` | 客户区目标高度 |
| `legacyWindowMaximized true/false` | 是否最大化 |

包装器只读取已有游戏参数里的用户名/会话等信息，不写 `options.txt`。
只有明确列入白名单的原版旧版本会带这些行；其它版本仍走原来的主类调用。

### 旧版 Forge 1.5.2 的窗口调整

Forge 1.5.2 的主类仍是 LaunchWrapper，直接实例化 `MinecraftApplet` 会绕过
FMLTweaker，因此不能套用上面的 Applet 模式。计划对它发送：

| 行 | 含义 |
| --- | --- |
| `legacyWindowMode resize` | 正常调用游戏主类，但启动守护线程观察 AWT 窗口 |
| `legacyWindowWidth <正整数>` | 目标客户区宽度 |
| `legacyWindowHeight <正整数>` | 目标客户区高度 |
| `legacyWindowMaximized true/false` | 是否最大化 |

观察线程只调整标题包含 `Minecraft` 的可见 Frame；游戏的绘制循环会读取
Canvas 新尺寸并更新 DisplayMode。

### Forge 1.7.2 排序兼容

Forge 1.7.2 在 Java 8u20+ 上会因 FML 用 `Collections.sort` 排序 tweaker 列表而
破坏 LaunchWrapper 的迭代器，触发 `ConcurrentModificationException`。启动器为
该版本追加 `--tweakClass com.ninezhou.ninevoxel.legacyfix.LegacySortBootstrap`：
它在 FML 注入完级联 tweaker 后替换排序步骤，先排副本再用 `List.set` 写回，
不修改 modCount。源码位于 `legacyfix/`。

## 已知取舍

- **`-cp` 仍在命令行上**：JVM 启动前就必须知道 classpath，放 stdin 没有效果。
  它本身超长时由 `@argfile` 兜底（Java 9+），Java 8 只能报错并提示缩短游戏目录。
- **`sun.java.command` 变成引导器类名**：系统属性由 java 启动器按真实命令行写入，
  因此它显示的是 `com.ninezhou.ninevoxel.EntryPoint` 而不是游戏主类。
  若将来某个加载器依赖该属性判断主类，可在这里调用
  `System.setProperty("sun.java.command", ...)` 还原。
- **stdin 被引导器独占读取**：客户端不读 stdin，因此不影响游戏；
  但若有插件想读控制台输入，会拿不到数据。
