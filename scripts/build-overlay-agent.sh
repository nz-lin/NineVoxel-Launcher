#!/usr/bin/env bash
# 重新编译覆盖层 Java Agent（internal/launch/overlayagent/ninevoxel-overlay-agent.jar）。
#
# 为什么产物要提交到仓库：与 launcherpart 同理，构建启动器本体时不应依赖本机 JDK
# 或外网；只有在改了 overlayagent/ 下的源码/字体工具时才需要跑本脚本。
#
# 依赖（脚本会自动下载到临时目录）：
#   - org.ow2.asm:asm（字节码改写，打包后内嵌进 Agent Jar）
#   - org.lwjgl.lwjgl:lwjgl 2.9.3（仅编译期 API 引用，传统固定管线后端）
#   - org.lwjgl:lwjgl / lwjgl-opengl / lwjgl-glfw 3.3.3（仅编译期 API 引用，GLFW 现代后端）
#   - org.lwjgl:lwjgl-sdl 3.4.3（仅编译期 API 引用，SDL3 现代后端，对应 Minecraft 26.3+）
#   - Noto Sans SC Regular 2.004（字体图集源字体，OFL-1.1，固定版本下载并校验 SHA-256）
#
# 字节码目标：Java 8（class 版本 52.0），因为 1.12.2 及更早实例仍运行在 Java 8 上。
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source_root="${repository_root}/internal/launch/overlayagent"
output_jar="${source_root}/ninevoxel-overlay-agent.jar"
font_license="${source_root}/tools/fonts/NotoSansSC-OFL.txt"

# Noto Sans SC Regular 2.004 官方仓库固定提交：
# https://github.com/notofonts/noto-cjk/tree/f8d157532fbfaeda587e826d4cd5b21a49186f7c
# 字体本体不提交到仓库，构建时下载到临时目录并按 SHA-256 校验；可用环境变量
# NINEVOXEL_OVERLAY_FONT 指向本地已下载的同一字体副本（仍会校验哈希）。
noto_sans_sc_commit="f8d157532fbfaeda587e826d4cd5b21a49186f7c"
noto_sans_sc_sha256="faa6c9df652116dde789d351359f3d7e5d2285a2b2a1f04a2d7244df706d5ea9"
noto_sans_sc_url_cdn="https://cdn.jsdelivr.net/gh/notofonts/noto-cjk@${noto_sans_sc_commit}/Sans/SubsetOTF/SC/NotoSansSC-Regular.otf"
noto_sans_sc_url_raw="https://raw.githubusercontent.com/notofonts/noto-cjk/${noto_sans_sc_commit}/Sans/SubsetOTF/SC/NotoSansSC-Regular.otf"

if [ ! -f "${font_license}" ]; then
    echo "missing font license file: ${font_license}" >&2
    exit 1
fi

work_dir="$(mktemp -d "${TMPDIR:-/tmp}/ninevoxel-overlay-agent-build.XXXXXX")"
trap 'rm -rf "${work_dir}"' EXIT

libs="${work_dir}/libs"
classes="${work_dir}/classes"
mkdir -p "${libs}" "${classes}"

fetch() {
    local url="$1"
    local target="$2"
    if [ ! -f "${target}" ]; then
        curl -fsSL --retry 3 --connect-timeout 15 -o "${target}" "${url}"
    fi
}

sha256_file() {
    local target="$1"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "${target}" | awk '{print $1}'
    elif command -v shasum >/dev/null 2>&1; then
        shasum -a 256 "${target}" | awk '{print $1}'
    else
        openssl dgst -sha256 "${target}" | awk '{print $NF}'
    fi
}

fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm/9.9.1/asm-9.9.1.jar" "${libs}/asm-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm-commons/9.9.1/asm-commons-9.9.1.jar" "${libs}/asm-commons-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm-tree/9.9.1/asm-tree-9.9.1.jar" "${libs}/asm-tree-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl/lwjgl/2.9.3/lwjgl-2.9.3.jar" "${libs}/lwjgl2-2.9.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl/3.3.3/lwjgl-3.3.3.jar" "${libs}/lwjgl3-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-opengl/3.3.3/lwjgl-opengl-3.3.3.jar" "${libs}/lwjgl-opengl-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-glfw/3.3.3/lwjgl-glfw-3.3.3.jar" "${libs}/lwjgl-glfw-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-sdl/3.4.3/lwjgl-sdl-3.4.3.jar" "${libs}/lwjgl-sdl-3.4.3.jar"

# 1) 生成字体图集（PNG + 度量表）到资源目录。
# 字体图集使用固定版本的 Noto Sans SC Regular（OFL-1.1），不再使用宿主机逻辑字体；
# 未改动字体工具时可用 SKIP_FONT_ATLAS=1 复用已提交的图集。
resources="${source_root}/resources/com/ninezhou/ninevoxel/overlay"
if [ "${SKIP_FONT_ATLAS:-0}" != "1" ] || [ ! -f "${resources}/font.png" ] || [ ! -f "${resources}/font.txt" ]; then
    font_file="${NINEVOXEL_OVERLAY_FONT:-}"
    if [ -z "${font_file}" ]; then
        mkdir -p "${work_dir}/fonts"
        font_file="${work_dir}/fonts/NotoSansSC-Regular.otf"
        if ! curl -fsSL --retry 3 --connect-timeout 15 --max-time 180 -o "${font_file}" "${noto_sans_sc_url_cdn}"; then
            curl -fsSL --retry 3 --connect-timeout 15 --max-time 300 -o "${font_file}" "${noto_sans_sc_url_raw}"
        fi
    fi
    if [ ! -f "${font_file}" ]; then
        echo "overlay font file not found: ${font_file}" >&2
        exit 1
    fi
    actual_font_sha256="$(sha256_file "${font_file}")"
    if [ "${actual_font_sha256}" != "${noto_sans_sc_sha256}" ]; then
        echo "overlay font SHA-256 mismatch: expected ${noto_sans_sc_sha256}, got ${actual_font_sha256}" >&2
        exit 1
    fi
    mkdir -p "${resources}"
    java "${source_root}/tools/FontAtlasGen.java" "${resources}" "${font_file}" "${source_root}/src"
fi

# 2) 编译 Agent（Java 8 字节码）。
# LWJGL2 与 LWJGL3 共用 org.lwjgl.opengl.GL11/GL20 包名但签名不同，
# 不能放在同一 classpath 下编译；共享类与现代后端起编，传统后端单独用 LWJGL2 编译。
modern_classpath="${libs}/asm-9.9.1.jar:${libs}/lwjgl3-3.3.3.jar:${libs}/lwjgl-opengl-3.3.3.jar:${libs}/lwjgl-glfw-3.3.3.jar:${libs}/lwjgl-sdl-3.4.3.jar"
sources=()
while IFS= read -r source_file; do
    sources+=("${source_file}")
done < <(find "${source_root}/src" -name '*.java' ! -name 'LegacyGlBackend.java' | sort)
javac --release 8 -encoding UTF-8 -Xlint:-options -cp "${modern_classpath}" -d "${classes}" "${sources[@]}"

legacy_classpath="${libs}/lwjgl2-2.9.3.jar:${classes}"
javac --release 8 -encoding UTF-8 -Xlint:-options -implicit:none -cp "${legacy_classpath}" -d "${classes}" \
    "${source_root}/src/com/ninezhou/ninevoxel/overlay/LegacyGlBackend.java"

# 3) 重定位内嵌 ASM 到私有包。
# 游戏 classpath 上可能带着旧版 ASM（例如 Forge 1.7.10 的 asm-all-5.0.3），
# 且系统类加载器会先找到游戏 classpath 再找到 Agent Jar；不重定位的话 Agent
# 会链接到旧版 ASM（表现为 transform 阶段 IllegalArgumentException）。
asm_classes="${work_dir}/asm-classes"
final_classes="${work_dir}/final-classes"
mkdir -p "${asm_classes}" "${final_classes}"
(
    cd "${asm_classes}"
    jar xf "${libs}/asm-9.9.1.jar" org/objectweb/asm
)
relocate_cp="${libs}/asm-9.9.1.jar:${libs}/asm-commons-9.9.1.jar:${libs}/asm-tree-9.9.1.jar"
relocate_cp="${relocate_cp}:${libs}/lwjgl2-2.9.3.jar:${libs}/lwjgl3-3.3.3.jar:${libs}/lwjgl-opengl-3.3.3.jar:${libs}/lwjgl-glfw-3.3.3.jar:${libs}/lwjgl-sdl-3.4.3.jar"
javac --release 17 -encoding UTF-8 -cp "${relocate_cp}" -d "${work_dir}/tools" "${source_root}/tools/RelocateAsm.java"
java -cp "${work_dir}/tools:${relocate_cp}" RelocateAsm "${classes}" "${asm_classes}" "${final_classes}"

cp -R "${resources}/." "${final_classes}/com/ninezhou/ninevoxel/overlay/"

# 3.1) 拆出引导类路径桥接 Jar。
# Forge/NeoForge 的 ModuleClassLoader 对非模块包回退到平台类加载器，看不到挂在
# AppClassLoader 上的 `-javaagent` 主 Jar；因此把只含 AgentHooks 及其内部类 OverlayClassLoader
# 的桥接 Jar 内嵌进主 Jar，由 premain 解出后 appendToBootstrapClassLoaderSearch。主 Jar 本身
# 不再包含 AgentHooks*.class，避免同一类同时出现在引导类路径与应用类路径造成双份定义。
bridge_classes="${work_dir}/bridge-classes"
mkdir -p "${bridge_classes}/com/ninezhou/ninevoxel/overlay" "${final_classes}/META-INF/ninevoxel"
cp "${final_classes}/com/ninezhou/ninevoxel/overlay"/AgentHooks*.class \
    "${bridge_classes}/com/ninezhou/ninevoxel/overlay/"
jar cf "${final_classes}/META-INF/ninevoxel/overlay-bridge.jar" -C "${bridge_classes}" .
rm -f "${final_classes}/com/ninezhou/ninevoxel/overlay"/AgentHooks*.class

# 3.2) 写入内嵌 ASM 与字体图集的版权与许可声明（BSD-3-Clause / OFL-1.1 要求二进制再分发时保留）。
mkdir -p "${final_classes}/META-INF"
cp "${font_license}" "${final_classes}/META-INF/LICENSE-NotoSansSC.txt"
cat > "${final_classes}/META-INF/LICENSE-ASM.txt" <<'ASM_LICENSE'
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
ASM_LICENSE

# 4) 打包并写 manifest。
cat > "${work_dir}/MANIFEST.MF" <<'EOF'
Manifest-Version: 1.0
Premain-Class: com.ninezhou.ninevoxel.overlay.OverlayAgent
Can-Redefine-Classes: true
Can-Retransform-Classes: true
EOF

jar cfm "${output_jar}" "${work_dir}/MANIFEST.MF" -C "${final_classes}" .
echo "built ${output_jar}"