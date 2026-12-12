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

# 默认从本机构建回执打包。独立签名任务使用构建任务已校验的 EXE 摘要和签名返回件
[CmdletBinding(DefaultParameterSetName = "Local")]
param(
    [Parameter(ParameterSetName = "Local")]
    [Parameter(ParameterSetName = "Signed", Mandatory)]
    [string]$ReleaseTag,
    [Parameter(ParameterSetName = "Signed", Mandatory)]
    [ValidatePattern('^[0-9a-fA-F]{64}$')]
    [string]$BuildSha256,
    [Parameter(ParameterSetName = "Signed", Mandatory)]
    [string]$SignedExe
)

$ErrorActionPreference = "Stop"

function Assert-SignedInstaller([string]$Original, [string]$Signed) {
    $signature = Get-AuthenticodeSignature -LiteralPath $Signed
    if ($signature.Status -ne 'Valid' -or $signature.SignatureType -ne 'Authenticode') {
        throw "安装器的嵌入式数字签名验证失败：$($signature.Status) $($signature.StatusMessage)"
    }
    $publisher = $signature.SignerCertificate.GetNameInfo([Security.Cryptography.X509Certificates.X509NameType]::SimpleName, $false)
    if ($publisher -cne "SignPath Foundation" -or !$signature.TimeStamperCertificate) {
        throw "签名发布者不是 SignPath Foundation 或缺少时间戳，实际发布者为 $publisher。"
    }
    # 只允许本项目的 PE32+ 文件增加 Authenticode 证书表并更新校验和。
    # https://learn.microsoft.com/windows/win32/debug/pe-format#the-attribute-certificate-table-image-only
    @'
const fs = require('node:fs');
const original = fs.readFileSync(process.argv[2]);
const signed = fs.readFileSync(process.argv[3]);
const pe = original.readUInt32LE(0x3c);
const optional = pe + 24;
const checksum = optional + 64;
const table = optional + 144;
if (original.readUInt32LE(pe) !== 0x4550 || original.readUInt16LE(optional) !== 0x20b ||
    original.readBigUInt64LE(table) !== 0n) throw Error('Expected an unsigned PE32+ build');
const start = signed.readUInt32LE(table);
const size = signed.readUInt32LE(table + 4);
if (start !== Math.ceil(original.length / 8) * 8 || !size || start + size !== signed.length ||
    signed.subarray(original.length, start).some(b => b !== 0)) throw Error('Invalid certificate table');
original.copy(signed, checksum, checksum, checksum + 4);
original.copy(signed, table, table, table + 8);
if (!original.equals(signed.subarray(0, original.length))) throw Error('Signed payload differs from build');
'@ | node - $Original $Signed
    if ($LASTEXITCODE -ne 0) { throw "签名件与本次已校验的构建不一致，已停止打包。" }
}

$source = Join-Path $PSScriptRoot "build\steam-buff-extension-installer.exe"
$isSigned = $PSCmdlet.ParameterSetName -eq "Signed"
if ($isSigned) {
    if ((Get-FileHash -LiteralPath $source -Algorithm SHA256).Hash -ne $BuildSha256) {
        throw "签名前的 EXE 与构建任务回执不一致。"
    }
    $version = (Get-Item -LiteralPath $source).VersionInfo.ProductVersion
} else {
    $record = & (Join-Path $PSScriptRoot "build-windows.ps1") -VerifyOnly
    $version = $record.version
    $BuildSha256 = $record.sha256
}
$tag = "v$version"
if ($PSBoundParameters.ContainsKey("ReleaseTag") -and $ReleaseTag -cne $tag) {
    throw "发布标签 $ReleaseTag 与安装器版本不一致，应为 $tag。请核对 version.go 和标签指向的提交。"
}

$name = "steam-buff-extension-installer-$tag-windows-amd64"
$directory = Join-Path $PSScriptRoot "build\releases\$tag"
$exe = Join-Path $directory "$name.exe"
$zip = Join-Path $directory "$name.zip"
$sums = Join-Path $directory "SHA256SUMS.txt"
$license = Join-Path $PSScriptRoot "LICENSE"
$readme = Join-Path $PSScriptRoot "README.md"

# 只打包本次安装器、使用说明和许可证，避免带入历史包、构建回执或服务端配置
if ($isSigned) {
    $expectedHash = (Get-FileHash -LiteralPath $SignedExe -Algorithm SHA256).Hash
    Assert-SignedInstaller -Original $source -Signed $SignedExe
    $source = $SignedExe
} else {
    $expectedHash = $BuildSha256
}
[void][IO.Directory]::CreateDirectory($directory)
Copy-Item -LiteralPath $source -Destination $exe -Force
$exeHash = (Get-FileHash -LiteralPath $exe -Algorithm SHA256).Hash.ToLowerInvariant()
if ($exeHash -ne $expectedHash) { throw "打包期间 EXE 已变化，请重新构建" }
Compress-Archive -LiteralPath $exe, $license, $readme -DestinationPath $zip -Force
$zipHash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()

# 用星号标记二进制文件并固定 LF，避免 Windows 与 Linux 的 sha256sum 默认模式不同
$lines = "$exeHash *$name.exe`n$zipHash *$name.zip`n"
[IO.File]::WriteAllText($sums, $lines, [Text.Encoding]::ASCII)
[PSCustomObject]@{ Tag = $tag; Name = $name; Directory = $directory; Sha256 = $exeHash }
