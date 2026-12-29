<#
.SYNOPSIS
    重新编译启动引导器（launcher part）的 Java 字节码。

.DESCRIPTION
    引导器必须按 Java 8（class 版本 52.0）编译：1.12.2 及更早的实例运行在
    Java 8 上，更高目标版本的字节码会直接抛 UnsupportedClassVersionError。

    编译产物 internal/launch/launcherpart/classes/ 需要提交到仓库，
    这样构建启动器本体时不依赖本机安装 JDK。

.PARAMETER JavacPath
    javac 可执行文件路径。默认从 PATH 查找。

.EXAMPLE
    powershell -ExecutionPolicy Bypass -File scripts/build-launcher-part.ps1
#>
param(
    [string]$JavacPath = "javac"
)

$ErrorActionPreference = "Stop"

$repositoryRoot = Split-Path -Parent $PSScriptRoot
$sourceRoot = Join-Path $repositoryRoot "internal/launch/launcherpart"
$stubRoot = Join-Path $sourceRoot "stubs"
$sourceFiles = Get-ChildItem -LiteralPath $sourceRoot -Filter "*.java" -Recurse -File |
    Where-Object { $_.FullName -notlike "$stubRoot\*" } |
    Select-Object -ExpandProperty FullName
$stubFiles = Get-ChildItem -LiteralPath $stubRoot -Filter "*.java" -Recurse -File |
    Select-Object -ExpandProperty FullName
$outputRoot = Join-Path $sourceRoot "classes"

if (-not $sourceFiles) {
    throw "未找到引导器源码：$sourceRoot"
}

# 清理旧产物，避免删除源码目录后残留的 .class 被打进二进制。
if (Test-Path $outputRoot) {
    Remove-Item -Recurse -Force $outputRoot
}
New-Item -ItemType Directory -Force -Path $outputRoot | Out-Null

# 旧版 Forge 兼容 tweaker 在编译期需要 LaunchWrapper 的最小接口声明。
# 桩类只编译到临时目录供 javac 使用，不会进入内嵌的 classes 目录。
$stubOutput = Join-Path ([System.IO.Path]::GetTempPath()) ("ninevoxel-launcher-stubs-" + [guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $stubOutput | Out-Null
try {
    if ($stubFiles) {
        & $JavacPath --release 8 -encoding UTF-8 -Xlint:-options -d $stubOutput @stubFiles
        if ($LASTEXITCODE -ne 0) {
            throw "javac 编译引导器桩类失败（退出码 $LASTEXITCODE）"
        }
    }
    $classpathArgs = if ($stubFiles) { @("-cp", $stubOutput) } else { @() }
    & $JavacPath --release 8 -encoding UTF-8 -Xlint:-options @classpathArgs -d $outputRoot @sourceFiles
    if ($LASTEXITCODE -ne 0) {
        throw "javac 编译失败（退出码 $LASTEXITCODE）"
    }
} finally {
    if (Test-Path $stubOutput) {
        Remove-Item -Recurse -Force $stubOutput
    }
}

$classFiles = Get-ChildItem -LiteralPath (Join-Path $outputRoot "com/ninezhou/ninevoxel") -Filter "*.class" -File -Recurse
foreach ($classFile in $classFiles) {
    $bytes = [System.IO.File]::ReadAllBytes($classFile.FullName)
    $majorVersion = ([int]$bytes[6] -shl 8) -bor [int]$bytes[7]
    if ($majorVersion -gt 52) {
        throw "class 版本 $majorVersion 高于 Java 8（52），Java 8 实例会启动失败：$($classFile.Name)"
    }
}

Write-Host "引导器编译完成：$($classFiles.Count) 个 class，均为 Java 8 兼容字节码"
