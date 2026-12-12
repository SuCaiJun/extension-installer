<#
 * @Author        : 顾青离
 * @Url           : sucaijun.com
 * @Email         : Ricky@LiHai.La
 * @Project       : Steam Buff
 * @Description   : Steam 客户端增强小工具
 * @File          : 校验 Windows 安装器并生成版本化发布附件
 * @Read me       : 感谢使用Steam Buff，源码注释齐全，支持二次开发。
 * @Remind        : 二次开发请保留原版权信息，谢谢。
#>

# 只打包默认构建产物。传入标签时必须与已验证的安装器版本完全一致
param([string]$ReleaseTag)

$ErrorActionPreference = "Stop"
$record = & (Join-Path $PSScriptRoot "build-windows.ps1") -VerifyOnly
$tag = "v$($record.version)"
if ($PSBoundParameters.ContainsKey("ReleaseTag") -and $ReleaseTag -cne $tag) {
    throw "发布标签 $ReleaseTag 与安装器版本不一致，应为 $tag。请核对 version.go 和标签指向的提交。"
}

$name = "steam-buff-extension-installer-$tag-windows-amd64"
$directory = Join-Path $PSScriptRoot "build\releases\$tag"
$exe = Join-Path $directory "$name.exe"
$zip = Join-Path $directory "$name.zip"
$sums = Join-Path $directory "SHA256SUMS.txt"
$source = Join-Path $PSScriptRoot "build\steam-buff-extension-installer.exe"
$license = Join-Path $PSScriptRoot "LICENSE"
$readme = Join-Path $PSScriptRoot "README.md"

# 只打包本次安装器、使用说明和许可证，避免带入历史包、构建回执或服务端配置
[void][IO.Directory]::CreateDirectory($directory)
Copy-Item -LiteralPath $source -Destination $exe -Force
$exeHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
if ($exeHash -ne $record.sha256) { throw "打包期间 EXE 已变化，请重新构建" }
Compress-Archive -LiteralPath $exe, $license, $readme -DestinationPath $zip -Force
$zipHash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()

# 用星号标记二进制文件并固定 LF，避免 Windows 与 Linux 的 sha256sum 默认模式不同
$lines = "$exeHash *$name.exe`n$zipHash *$name.zip`n"
[IO.File]::WriteAllText($sums, $lines, [Text.Encoding]::ASCII)
[PSCustomObject]@{ Tag = $tag; Name = $name; Directory = $directory }
