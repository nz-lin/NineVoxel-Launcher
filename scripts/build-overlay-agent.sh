#!/usr/bin/env bash
# 重新编译覆盖层 Java Agent（internal/launch/overlayagent/ninevoxel-overlay-agent.jar）。
#
# 为什么产物要提交到仓库：与 launcherpart 同理，构建启动器本体时不应依赖本机 JDK
# 或外网；只有在改了 overlayagent/ 下的源码/字体工具时才需要跑本脚本。
#
# 依赖（脚本会自动从 Maven Central 下载到临时目录）：
#   - org.ow2.asm:asm（字节码改写，打包后内嵌进 Agent Jar）
#   - org.lwjgl.lwjgl:lwjgl 2.9.3（仅编译期 API 引用，传统固定管线后端）
#   - org.lwjgl:lwjgl / lwjgl-opengl / lwjgl-glfw 3.3.3（仅编译期 API 引用，GLFW 现代后端）
#   - org.lwjgl:lwjgl-sdl 3.4.3（仅编译期 API 引用，SDL3 现代后端，对应 Minecraft 26.3+）
#
# 字节码目标：Java 8（class 版本 52.0），因为 1.12.2 及更早实例仍运行在 Java 8 上。
set -euo pipefail

repository_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
source_root="${repository_root}/internal/launch/overlayagent"
output_jar="${source_root}/ninevoxel-overlay-agent.jar"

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

fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm/9.9.1/asm-9.9.1.jar" "${libs}/asm-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm-commons/9.9.1/asm-commons-9.9.1.jar" "${libs}/asm-commons-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/ow2/asm/asm-tree/9.9.1/asm-tree-9.9.1.jar" "${libs}/asm-tree-9.9.1.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl/lwjgl/2.9.3/lwjgl-2.9.3.jar" "${libs}/lwjgl2-2.9.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl/3.3.3/lwjgl-3.3.3.jar" "${libs}/lwjgl3-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-opengl/3.3.3/lwjgl-opengl-3.3.3.jar" "${libs}/lwjgl-opengl-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-glfw/3.3.3/lwjgl-glfw-3.3.3.jar" "${libs}/lwjgl-glfw-3.3.3.jar"
fetch "https://repo1.maven.org/maven2/org/lwjgl/lwjgl-sdl/3.4.3/lwjgl-sdl-3.4.3.jar" "${libs}/lwjgl-sdl-3.4.3.jar"

# 1) 生成字体图集（PNG + 度量表）到资源目录。
# 字体图集依赖系统字体，跨平台重新生成会得到不同的字形度量/位图；未改动字体工具时
# 可用 SKIP_FONT_ATLAS=1 复用已提交的图集，避免把无关的字体差异带进产物。
resources="${source_root}/resources/com/ninezhou/ninevoxel/overlay"
if [ "${SKIP_FONT_ATLAS:-0}" != "1" ] || [ ! -f "${resources}/font.png" ] || [ ! -f "${resources}/font.txt" ]; then
    mkdir -p "${resources}"
    java "${source_root}/tools/FontAtlasGen.java" "${resources}" "${source_root}/src"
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

# 3.2) 写入内嵌 ASM 的版权与许可声明（BSD-3-Clause 要求二进制再分发时保留）。
mkdir -p "${final_classes}/META-INF"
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