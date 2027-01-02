<#
.SYNOPSIS
    校验 Windows NSIS 安装器内实际包含的许可与声明文件。

.DESCRIPTION
    使用 7-Zip 解包已构建的 NSIS 安装器到临时目录，检查：
      1. 主程序 ninevoxel-launcher.exe 存在且非空；
      2. LICENSE 与 THIRD_PARTY_NOTICES.md 存在且与仓库文件逐字节一致；
      3. 仓库 licenses/ 下的每个许可文本（含 manifest.json）都已打包，
         内容与仓库一致，且安装器内的许可文件数量没有多出或缺失。

.PARAMETER InstallerPath
    待校验的 NSIS 安装器路径（通常为 bin/ninevoxel-launcher-amd64-installer.exe）。

.PARAMETER RepoRoot
    仓库根目录，默认按脚本所在目录的父目录推断。

.PARAMETER SevenZipPath
    7z 可执行文件路径，默认从 PATH 或常见安装目录查找。

.EXAMPLE
    pwsh -NoProfile -File scripts/check-windows-installer.ps1 -InstallerPath bin/ninevoxel-launcher-amd64-installer.exe
#>
param(
    [Parameter(Mandatory = $true)]
    [string]$InstallerPath,

    [string]$RepoRoot = (Join-Path $PSScriptRoot '..'),

    [string]$SevenZipPath = ''
)

$ErrorActionPreference = 'Stop'

function Resolve-SevenZip {
    param([string]$ExplicitPath)

    if ($ExplicitPath) {
        if (-not (Test-Path -LiteralPath $ExplicitPath -PathType Leaf)) {
            throw "指定的 7-Zip 不存在: $ExplicitPath"
        }
        return (Resolve-Path -LiteralPath $ExplicitPath).Path
    }

    $command = Get-Command 7z -ErrorAction SilentlyContinue
    if ($command) { return $command.Source }

    foreach ($candidate in @(
            'C:\Program Files\7-Zip\7z.exe',
            'C:\Program Files (x86)\7-Zip\7z.exe')) {
        if (Test-Path -LiteralPath $candidate -PathType Leaf) {
            return $candidate
        }
    }
    throw '未找到 7z.exe，请安装 7-Zip 或通过 -SevenZipPath 指定路径'
}

function Get-FileSha256 {
    param([string]$Path)
    return (Get-FileHash -LiteralPath $Path -Algorithm SHA256).Hash
}

function Assert-InstallerFile {
    param(
        [string]$ExtractDir,
        [string]$RelativePath,
        [string]$ExpectedSourcePath
    )

    $installedPath = Join-Path $ExtractDir $RelativePath
    if (-not (Test-Path -LiteralPath $installedPath -PathType Leaf)) {
        throw "安装器缺少文件: $RelativePath"
    }
    if ((Get-Item -LiteralPath $installedPath).Length -le 0) {
        throw "安装器内文件为空: $RelativePath"
    }
    if ($ExpectedSourcePath) {
        if (-not (Test-Path -LiteralPath $ExpectedSourcePath -PathType Leaf)) {
            throw "仓库中缺少期望文件: $ExpectedSourcePath"
        }
        if ((Get-FileSha256 -Path $installedPath) -ne (Get-FileSha256 -Path $ExpectedSourcePath)) {
            throw "安装器内文件与仓库不一致: $RelativePath"
        }
    }
}

$resolvedInstaller = (Resolve-Path -LiteralPath $InstallerPath).Path
$resolvedRoot = (Resolve-Path -LiteralPath $RepoRoot).Path
$sevenZip = Resolve-SevenZip -ExplicitPath $SevenZipPath

$extractDir = Join-Path ([IO.Path]::GetTempPath()) ("ninevoxel-installer-check-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $extractDir -Force | Out-Null

try {
    & $sevenZip x -y "-o$extractDir" $resolvedInstaller | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "7z 解包安装器失败，退出码 $LASTEXITCODE"
    }

    $binaryPath = Join-Path $extractDir 'ninevoxel-launcher.exe'
    if (-not (Test-Path -LiteralPath $binaryPath -PathType Leaf)) {
        throw '安装器缺少主程序: ninevoxel-launcher.exe'
    }
    if ((Get-Item -LiteralPath $binaryPath).Length -le 0) {
        throw '安装器内主程序为空: ninevoxel-launcher.exe'
    }

    foreach ($name in @('LICENSE', 'THIRD_PARTY_NOTICES.md')) {
        Assert-InstallerFile -ExtractDir $extractDir -RelativePath $name -ExpectedSourcePath (Join-Path $resolvedRoot $name)
    }

    $repoLicensesDir = Join-Path $resolvedRoot 'licenses'
    $repoLicenseFiles = @(Get-ChildItem -LiteralPath $repoLicensesDir -Recurse -File)
    if ($repoLicenseFiles.Count -eq 0) {
        throw "仓库 licenses 目录为空: $repoLicensesDir"
    }
    foreach ($file in $repoLicenseFiles) {
        $relativePath = [IO.Path]::GetRelativePath($resolvedRoot, $file.FullName)
        Assert-InstallerFile -ExtractDir $extractDir -RelativePath $relativePath -ExpectedSourcePath $file.FullName
    }

    $installedLicensesDir = Join-Path $extractDir 'licenses'
    $installedLicenseFiles = @(Get-ChildItem -LiteralPath $installedLicensesDir -Recurse -File)
    if ($installedLicenseFiles.Count -ne $repoLicenseFiles.Count) {
        throw "安装器内 licenses 文件数量不一致：期望 $($repoLicenseFiles.Count)，实际 $($installedLicenseFiles.Count)"
    }

    Write-Output "Windows 安装器内容校验通过: 主程序、LICENSE、THIRD_PARTY_NOTICES.md 与 $($repoLicenseFiles.Count) 个许可文件均完整一致"
} finally {
    if (Test-Path -LiteralPath $extractDir) {
        Remove-Item -LiteralPath $extractDir -Recurse -Force
    }
}
