# 第三方声明（Third-Party Notices）

NineVoxel Launcher 以 MIT License 发布（见根目录 `LICENSE`）。本项目包含或依赖以下第三方组件，其版权与许可归各自作者所有。

## 内嵌二进制：ASM 9.9.1（覆盖层 Java Agent）

`internal/launch/overlayagent/ninevoxel-overlay-agent.jar` 内嵌了重定位后的 ASM 9.9.1 字节码（原包名 `org.objectweb.asm` 被重定位为 `com.ninezhou.ninevoxel.overlay.asm`），由 `scripts/build-overlay-agent.sh` 从 Maven Central 获取后打包，并在 Jar 内附带 `META-INF/LICENSE-ASM.txt`。

```text
ASM: a very small and fast Java bytecode manipulation framework
Copyright (c) 2000-2011 INRIA, France Telecom
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions
are met:
1. Redistributions of source code must retain the above copyright
   notice, this list of conditions and the following disclaimer.
2. Redistributions in binary form must reproduce the above copyright
   notice, this list of conditions and the following disclaimer in the
   documentation and/or other materials provided with the distribution.
3. Neither the name of the copyright holders nor the names of its
   contributors may be used to endorse or promote products derived from
   this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT OWNER OR CONTRIBUTORS BE
LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR
CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF
SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN
CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE)
ARISING IN ANY WAY OUT OF THE USE OF THIS SOFTWARE, EVEN IF ADVISED OF THE
POSSIBILITY OF SUCH DAMAGE.
```

## 桌面壳与构建模板

- **Wails v3**（MIT）— 桌面应用框架及 `build/` 目录下的平台打包模板。
  - `build/linux/appimage/build.sh`：Copyright (c) 2018-Present Lea Anthony，SPDX-License-Identifier: MIT。
  - `build/windows/nsis/wails_tools.nsh` 中 `APP_ASSOCIATE` 与 `APP_UNASSOCIATE` 宏改写自 nikku 的 gist（<https://gist.github.com/nikku/281d0ef126dbc215dd58bfd5b3a5cd5b>），保留原注释中的出处说明。

## Go 直接依赖

| 模块 | 许可 |
| --- | --- |
| `github.com/wailsapp/wails/v3` | MIT |
| `modernc.org/sqlite` | BSD-3-Clause |
| `golang.org/x/sys` | BSD-3-Clause |

其余间接依赖经 Go 模块缓存核对，均为 MIT / BSD / Apache-2.0 类宽松许可，不包含 GPL / AGPL 组件。完整依赖版本见 `go.mod` 与 `go.sum`。

## 前端依赖

| 组件 | 许可 |
| --- | --- |
| React / React DOM | MIT |
| `@wailsio/runtime` | MIT |
| `lucide-react` | ISC |
| Tailwind CSS | MIT |
| Vite | MIT |
| TypeScript | Apache-2.0 |
| `@fontsource/jetbrains-mono` | SIL Open Font License 1.1 |
| `@fontsource/plus-jakarta-sans` | SIL Open Font License 1.1 |

完整依赖树见 `frontend/package.json` 与 `frontend/pnpm-lock.yaml`。

## 运行期第三方内容

本启动器不随仓库分发 Minecraft 客户端、Java 运行时或游戏运行库，相关内容在运行期从官方或公开镜像下载。Minecraft 是 Mojang Synergies AB 的商标；本项目为非官方启动器，与 Mojang / Microsoft 无关联，亦未获其认可。
