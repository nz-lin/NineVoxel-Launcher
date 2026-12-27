package com.ninezhou.ninevoxel;

import java.applet.Applet;
import java.applet.AppletStub;
import java.awt.BorderLayout;
import java.awt.Dimension;
import java.awt.event.WindowAdapter;
import java.awt.event.WindowEvent;
import java.io.File;
import java.lang.reflect.Field;
import java.lang.reflect.Modifier;
import java.net.MalformedURLException;
import java.net.URL;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import javax.swing.JFrame;

/**
 * 为不解析 --width/--height 的 1.4.7、1.5.2 提供由启动器控制的窗口。
 *
 * <p>思路与 Prism Launcher 的 LegacyFrame 一致：不依赖旧游戏读取命令行，而是把
 * MinecraftApplet 放进自己的 AWT/Swing 窗口，以首选尺寸调用 pack。旧游戏仍运行在
 * 原来的 JVM 进程中，启动器的进程句柄、输出管道和退出码语义不变。这里不读写
 * options.txt，也不改动玩家的语言或其它游戏选项。</p>
 */
final class LegacyAppletWindow extends JFrame {
    private static final long serialVersionUID = 1L;
    private static final String GAME_APPLET_CLASS = "net.minecraft.client.MinecraftApplet";
    private final LegacyAppletHost host;

    private LegacyAppletWindow(String title, Applet game) {
        super(title);
        host = new LegacyAppletHost(game);
        game.setStub(host);
        setDefaultCloseOperation(JFrame.DO_NOTHING_ON_CLOSE);
        addWindowListener(new WindowAdapter() {
            @Override
            public void windowClosing(WindowEvent event) {
                closeGame();
            }
        });
    }

    /**
     * 创建旧版 Applet 并显示尺寸受控的窗口。
     *
     * @throws Throwable 游戏类加载或初始化失败；由 EntryPoint 统一报告
     */
    static void launch(List<String> arguments, int width, int height, boolean maximized) throws Throwable {
        LaunchOptions options = LaunchOptions.parse(arguments);
        prepareLegacyGameDirectory();
        Class<?> appletClass = Class.forName(GAME_APPLET_CLASS);
        Applet game = (Applet) appletClass.getDeclaredConstructor().newInstance();
        LegacyAppletWindow window = new LegacyAppletWindow("Minecraft", game);
        window.host.configure(options);
        window.host.setPreferredSize(new Dimension(width, height));
        window.add(window.host, "Center");
        window.pack();
        window.setLocationRelativeTo(null);
        window.setResizable(true);
        if (maximized) {
            window.setExtendedState(JFrame.MAXIMIZED_BOTH);
        }
        window.validate();
        window.host.init();
        window.host.start();
        window.setVisible(true);
    }

    private void closeGame() {
        // 旧版 MinecraftApplet 的关闭回调可能阻塞；独立线程同时承担超时兜底。
        Thread closer = new Thread(new Runnable() {
            @Override
            public void run() {
                try {
                    host.stop();
                    host.destroy();
                } catch (Throwable ignored) {
                    // 窗口已经关闭，退出过程不再向游戏事件队列抛异常。
                } finally {
                    System.exit(0);
                }
            }
        }, "NineVoxel-LegacyClose");
        closer.setDaemon(true);
        closer.start();
        try {
            closer.join(15000L);
        } catch (InterruptedException interrupted) {
            Thread.currentThread().interrupt();
        }
        System.exit(0);
    }

    /**
     * 旧版把游戏目录保存在 Minecraft 的私有静态 File 字段里。进程工作目录已经正确，
     * 这里再像 Prism 一样同步该字段，兼容不读取 user.dir 的旧构建。
     */
    private static void prepareLegacyGameDirectory() {
        String gameDir = System.getProperty("user.dir");
        System.setProperty("minecraft.applet.TargetDirectory", gameDir);
        try {
            Class<?> minecraft = Class.forName("net.minecraft.client.Minecraft");
            for (Field field : minecraft.getDeclaredFields()) {
                int modifiers = field.getModifiers();
                if (field.getType() != File.class || !Modifier.isStatic(modifiers)
                        || !Modifier.isPrivate(modifiers) || Modifier.isFinal(modifiers)) {
                    continue;
                }
                field.setAccessible(true);
                field.set(null, new File(gameDir));
                return;
            }
        } catch (Throwable ignored) {
            // 找不到该字段时仍可由工作目录正确定位；不影响新构建或离线启动。
        }
    }

    /** 从已经过启动器校验的游戏参数中提取旧版 AppletStub 所需的账号与模式。 */
    private static final class LaunchOptions {
        private String username = "Player";
        private String sessionId = "-";
        private boolean demo;

        private static LaunchOptions parse(List<String> arguments) {
            LaunchOptions options = new LaunchOptions();
            int index = 0;
            if (!arguments.isEmpty() && !arguments.get(0).startsWith("-")) {
                options.username = arguments.get(0);
                index = 1;
                if (arguments.size() > 1 && !arguments.get(1).startsWith("-")) {
                    options.sessionId = arguments.get(1);
                    index = 2;
                }
            }
            for (; index < arguments.size(); index++) {
                String key = arguments.get(index);
                if (("--username".equals(key) || "--session".equals(key)) && index + 1 < arguments.size()) {
                    String value = arguments.get(++index);
                    if ("--username".equals(key)) {
                        options.username = value;
                    } else {
                        options.sessionId = value;
                    }
                } else if ("--demo".equals(key) || "-demo".equals(key)) {
                    options.demo = true;
                }
            }
            return options;
        }
    }

    /**
     * AppletStub 与容器二合一，和 Prism 的 net.minecraft.Launcher 承担相同职责。
     * 它只转发旧游戏的 Applet 生命周期与尺寸请求，不触碰选项文件。
     */
    private static final class LegacyAppletHost extends Applet implements AppletStub {
        private static final long serialVersionUID = 1L;
        private final Applet game;
        private final Map<String, String> parameters = new HashMap<String, String>();
        private boolean active;

        private LegacyAppletHost(Applet game) {
            super();
            this.game = game;
            setLayout(new BorderLayout());
            add(game, "Center");
        }

        private void configure(LaunchOptions options) {
            parameters.put("username", options.username);
            parameters.put("sessionid", options.sessionId);
            parameters.put("stand-alone", "true");
            parameters.put("haspaid", "true");
            parameters.put("fullscreen", "false");
            if (options.demo) {
                parameters.put("demo", "true");
            }
        }

        @Override
        public URL getDocumentBase() {
            try {
                return new URL("http://www.minecraft.net/game/");
            } catch (MalformedURLException impossible) {
                throw new AssertionError(impossible);
            }
        }

        @Override
        public URL getCodeBase() {
            try {
                return new URL("http://www.minecraft.net/game/");
            } catch (MalformedURLException impossible) {
                throw new AssertionError(impossible);
            }
        }

        @Override
        public String getParameter(String key) {
            return parameters.get(key);
        }

        @Override
        public boolean isActive() {
            return active;
        }

        @Override
        public void resize(int width, int height) {
            game.resize(width, height);
        }

        @Override
        public void resize(Dimension size) {
            game.resize(size);
        }

        @Override
        public void appletResize(int width, int height) {
            game.resize(width, height);
        }

        @Override
        public void init() {
            game.init();
        }

        @Override
        public void start() {
            game.start();
            active = true;
        }

        @Override
        public void stop() {
            game.stop();
            active = false;
        }

        @Override
        public void destroy() {
            game.destroy();
        }

        @Override
        public void setVisible(boolean visible) {
            super.setVisible(visible);
            game.setVisible(visible);
        }
    }
}
