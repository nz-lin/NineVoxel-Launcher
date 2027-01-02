# 旧版 FML 兼容运行库来源说明

旧版 Forge 1.5.2 的 FML 会从游戏目录 `.minecraft/lib/` 加载固定的兼容运行库，而不是从核心 classpath 的 `libraries/` 目录查找。

## 默认下载地址

- 镜像仓库：`https://github.com/ninevoxel/files` 的 `fmllibs/` 目录
- 对外地址：`https://file.ninevoxel.ninezhou.com/fmllibs/`
- 备用覆盖：环境变量 `NINEVOXEL_LEGACY_FML_BASE_URL`

启动器不随仓库或安装包分发这些第三方运行库，只在安装或修复 Forge 1.5.2 时下载到核心缓存，并校验大小与 SHA-1 后复制到实例 `.minecraft/lib/`。

## Forge 1.5.2 使用的文件

| 文件 | 大小 | SHA-1 |
|---|---:|---|
| `argo-small-3.2.jar` | 91333 | `58912ea2858d168c50781f956fa5b59f0f7c6b51` |
| `guava-14.0-rc3.jar` | 2189140 | `931ae21fa8014c3ce686aaa621eae565fefb1a6a` |
| `asm-all-4.1.jar` | 214592 | `054986e962b88d8660ae4566475658469595ef58` |
| `bcprov-jdk15on-148.jar` | 2318161 | `960dea7c9181ba0b17e8bab0c06a43f0a5f04e65` |
| `deobfuscation_data_1.5.2.zip` | 201404 | `446e55cd986582c70fcf12cb27bc00114c5adfd9` |
| `scala-library.jar` | 7114640 | `458d046151ad179c85429ed7420ffb1eaf6ddf85` |
