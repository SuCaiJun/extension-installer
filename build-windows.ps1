param([string]$OutputPath, [switch]$VerifyOnly)

$ErrorActionPreference = "Stop"
$utf8 = New-Object System.Text.UTF8Encoding($false)

$env:GOTELEMETRY = "off"
if (-not $env:GOPROXY) {
    $env:GOPROXY = "https://goproxy.cn,direct"
}

$WailsModule = "github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0-alpha.96"
$WailsVersion = ($WailsModule -split "@")[-1]
$projectRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$iconPng = Join-Path $projectRoot "frontend\src\assets\icon.png"
$iconIco = Join-Path $projectRoot "build\windows\icon.ico"
$manifest = Join-Path $projectRoot "windows\app.manifest"
$infoJson = Join-Path $projectRoot "build\windows\installer-info.json"
$sysoName = "wails_windows_amd64.syso"
if ([string]::IsNullOrWhiteSpace($OutputPath)) {
    $OutputPath = Join-Path $projectRoot "build\steam-buff-extension-installer.exe"
}
$OutputPath = [System.IO.Path]::GetFullPath($OutputPath)

if (-not (Test-Path $iconPng)) {
    throw "缺少安装器图标：$iconPng"
}
if (-not (Test-Path $manifest)) {
    throw "缺少 Windows 清单：$manifest"
}

function Get-Wails3Command {
    $moduleCache = (go env GOMODCACHE).Trim()
    $localCli = Join-Path $moduleCache "github.com\wailsapp\wails\v3@$WailsVersion\cmd\wails3"
    if (Test-Path $localCli) {
        $toolDir = Join-Path $env:TEMP "steam-buff-installer-tools"
        if (-not (Test-Path $toolDir)) {
            New-Item -ItemType Directory -Path $toolDir | Out-Null
        }
        $toolExe = Join-Path $toolDir "wails3-$WailsVersion-windows-amd64.exe"
        if (-not (Test-Path $toolExe)) {
            Push-Location $localCli
            try {
                go build -o $toolExe .
                if ($LASTEXITCODE -ne 0) { throw "编译 Wails CLI 失败" }
            } finally {
                Pop-Location
            }
        }
        return $toolExe
    }
    return $null
}

function Invoke-Wails3 {
    param([string[]]$Arguments)

    $localCommand = Get-Wails3Command
    if ($localCommand) {
        Push-Location $projectRoot
        try {
            & $localCommand @Arguments
            if ($LASTEXITCODE -ne 0) {
                throw "wails3 $($Arguments -join ' ') 失败，退出码：$LASTEXITCODE"
            }
            return
        } finally {
            Pop-Location
        }
    }

    Push-Location $projectRoot
    try {
        go run $WailsModule @Arguments
        if ($LASTEXITCODE -ne 0) {
            throw "go run wails3 $($Arguments -join ' ') 失败，退出码：$LASTEXITCODE"
        }
    } finally {
        Pop-Location
    }
}

# 构建回执覆盖 Go、前端、锁文件和 Windows 资源，忽略缓存、发布包和历史构建
function Get-InstallerSourceHash {
    $files = @(Get-ChildItem -File *.go, go.mod, go.sum, build-windows.ps1, windows\app.manifest, frontend\index.html, frontend\package*.json, frontend\vite.config.js)
    $files += @(Get-ChildItem -File -Recurse internal, frontend\src, frontend\bindings)
    # Windows PowerShell 和 PowerShell 7 默认对标点的排序不同，固定为序号比较
    [string[]]$paths = $files.FullName
    [Array]::Sort($paths, [StringComparer]::Ordinal)
    $lines = foreach ($path in $paths) {
        $path.Substring($projectRoot.Length) + "=" + (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash
    }
    $hash = [System.Security.Cryptography.SHA256]::Create()
    try {
        return [BitConverter]::ToString($hash.ComputeHash($utf8.GetBytes(($lines -join "`n")))).Replace("-", "")
    } finally {
        $hash.Dispose()
    }
}

function Test-InstallerBinary([string]$Path) {
    $info = (Get-Item -LiteralPath $Path).VersionInfo
    if ($info.ProductVersion -ne $installerVersion -or $info.FileVersion -ne $installerVersion) {
        throw "EXE 版本与 version.go 不一致，实际版本 $($info.ProductVersion) / $($info.FileVersion)"
    }
    # 逐字节核对本次 Vite 入口和资源，避免打进其他构建的 dist
    @'
const fs = require("node:fs");
const path = require("node:path");
const exe = fs.readFileSync(process.argv[2]);
const dir = "frontend/dist";
const index = fs.readFileSync(path.join(dir, "index.html"), "utf8");
const entry = index.match(/src="([^"]+\.js)"/);
if (!entry || !fs.existsSync(path.join(dir, entry[1]))) throw Error("missing frontend entry");
for (const file of fs.readdirSync(dir, { recursive: true })) {
    const name = path.join(dir, file);
    if (fs.statSync(name).isFile() && !exe.includes(fs.readFileSync(name))) {
        throw Error("asset mismatch " + file);
    }
}
'@ | node - $Path
    if ($LASTEXITCODE -ne 0) { throw "EXE 内嵌界面与本次前端产物不一致" }
}

$previousOS, $previousArch = $env:GOOS, $env:GOARCH
$receipt = "$OutputPath.build.json"
$staged = $null
$building = $false
Push-Location $projectRoot
try {
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $versionSource = Get-Content (Join-Path $projectRoot "version.go") -Raw
    if ($versionSource -notmatch 'const Version = "([0-9]+(?:\.[0-9]+){0,3})"') {
        throw "version.go 缺少有效的 Version 常量"
    }
    $installerVersion = $Matches[1]
    $versionParts = @($installerVersion.Split("."))
    foreach ($part in $versionParts) {
        if ([int]$part -gt 65535) { throw "Windows 版本分量超出范围" }
    }
    while ($versionParts.Count -lt 4) { $versionParts += "0" }
    $assemblyVersion = $versionParts -join "."
    $releasePath = Join-Path $projectRoot "server\data\installer.json"
    $releaseText = [IO.File]::ReadAllText($releasePath)
    $release = $releaseText | ConvertFrom-Json
    if (-not $release.download -or -not $release.version) { throw "安装器发布信息不完整" }
    $versionJsPath = Join-Path $projectRoot "frontend\src\installer-version.js"
    $versionJs = "/* generated from version.go by build-windows.ps1 */`nexport const INSTALLER_VERSION = `"$installerVersion`";`n"
    $manifestText = [IO.File]::ReadAllText($manifest)
    $newManifest = $manifestText -replace '(<assemblyIdentity type="win32" name="com.steambuff.extension-installer" version=")[0-9.]+(")', ('${1}' + $assemblyVersion + '$2')
    if (-not $newManifest.Contains("name=`"com.steambuff.extension-installer`" version=`"$assemblyVersion`"")) {
        throw "Windows 清单缺少安装器标识"
    }
    if ($VerifyOnly) {
        if (-not (Test-Path -LiteralPath $receipt)) { throw "缺少构建回执，请先重新构建安装器" }
        $saved = [IO.File]::ReadAllText($receipt) | ConvertFrom-Json
        if ($saved.version -ne $installerVersion -or $release.version -ne $installerVersion -or $newManifest -ne $manifestText -or
            $saved.source_sha256 -ne (Get-InstallerSourceHash) -or $saved.sha256 -ne (Get-FileHash -LiteralPath $OutputPath).Hash) {
            throw "安装器与当前源码、版本或构建回执不一致，请重新构建"
        }
        Test-InstallerBinary $OutputPath
        $saved
        return
    }

    New-Item -ItemType Directory -Path (Join-Path $projectRoot "build\windows") -Force | Out-Null
    $building = $true
    [IO.File]::WriteAllText($versionJsPath, $versionJs, $utf8)
    if ($newManifest -ne $manifestText) { [IO.File]::WriteAllText($manifest, $newManifest, $utf8) }
    Invoke-Wails3 @("generate", "bindings", "-b", "-clean=false")
    $sourceHash = Get-InstallerSourceHash
    $productName = "Steam Buff 扩展安装器"
    $versionInfo = @{
        fixed = @{ file_version = $installerVersion; product_version = $installerVersion }
        info = @{
            "0000" = @{
                ProductName = $productName
                FileDescription = $productName
                FileVersion = $installerVersion
                ProductVersion = $installerVersion
            }
        }
    }
    [System.IO.File]::WriteAllText($infoJson, ($versionInfo | ConvertTo-Json -Depth 4))
    Invoke-Wails3 @("generate", "icons", "-input", $iconPng, "-windowsfilename", $iconIco)
    Invoke-Wails3 @("generate", "syso", "-arch", "amd64", "-icon", $iconIco, "-manifest", $manifest, "-info", $infoJson, "-out", $sysoName)
    Push-Location (Join-Path $projectRoot "frontend")
    try {
        if (-not (Test-Path "node_modules")) {
            npm ci
            if ($LASTEXITCODE -ne 0) {
                throw "npm ci 失败，退出码：$LASTEXITCODE"
            }
        }
        npm run build
        if ($LASTEXITCODE -ne 0) {
            throw "frontend 构建失败，退出码：$LASTEXITCODE"
        }
    } finally {
        Pop-Location
    }
    $outDir = Split-Path -Parent $OutputPath
    New-Item -ItemType Directory -Force -Path $outDir | Out-Null
    $staged = Join-Path $outDir ("installer-" + [Guid]::NewGuid().ToString("N") + ".exe")
    go build -tags production -buildvcs=false -trimpath -ldflags "-H=windowsgui" -o $staged .
    if ($LASTEXITCODE -ne 0) { throw "go build 失败，退出码：$LASTEXITCODE" }
    Test-InstallerBinary $staged
    if ($sourceHash -ne (Get-InstallerSourceHash)) { throw "构建期间源码发生变化，请重新构建" }
    $record = [ordered]@{ version = $installerVersion; sha256 = (Get-FileHash -LiteralPath $staged).Hash; source_sha256 = $sourceHash }
    # 只在构建和校验完成后替换正式文件，保留其他历史版本
    if (Test-Path -LiteralPath $OutputPath) {
        [IO.File]::Replace($staged, $OutputPath, [NullString]::Value)
    } else {
        [IO.File]::Move($staged, $OutputPath)
    }
    if ($release.version -ne $installerVersion) {
        $release.version = $installerVersion
        [IO.File]::WriteAllText($releasePath, (($release | ConvertTo-Json -Depth 8) + "`n"), $utf8)
    }
    [IO.File]::WriteAllText($receipt, (($record | ConvertTo-Json) + "`n"), $utf8)
    $record
} finally {
    foreach ($generated in @($infoJson, (Join-Path $projectRoot $sysoName), $staged)) {
        if ($building -and $generated -and (Test-Path -LiteralPath $generated)) {
            try {
                Remove-Item -LiteralPath $generated
            } catch {
                Write-Warning "清理生成的 Windows 资源失败：$_"
            }
        }
    }
    $env:GOOS = $previousOS
    $env:GOARCH = $previousArch
    Pop-Location
}

Get-Item -LiteralPath $OutputPath | Select-Object FullName, Length, LastWriteTime
