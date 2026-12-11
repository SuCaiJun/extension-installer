param([string]$OutputPath)

$ErrorActionPreference = "Stop"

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

New-Item -ItemType Directory -Path (Join-Path $projectRoot "build\windows") -Force | Out-Null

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

Push-Location $projectRoot
try {
    $env:GOOS = "windows"
    $env:GOARCH = "amd64"
    $versionSource = Get-Content (Join-Path $projectRoot "version.go") -Raw
    if ($versionSource -notmatch 'const Version = "([0-9]+(?:\.[0-9]+){0,3})"') {
        throw "version.go 缺少有效的 Version 常量"
    }
    $installerVersion = $Matches[1]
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
    $versionJsPath = Join-Path $projectRoot "frontend\src\installer-version.js"
    $versionJs = "/* generated from version.go by build-windows.ps1 */`nexport const INSTALLER_VERSION = `"$installerVersion`";`n"
    [System.IO.File]::WriteAllText($versionJsPath, $versionJs)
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
    go build -tags production -buildvcs=false -ldflags "-H=windowsgui" -o $OutputPath .
    if ($LASTEXITCODE -ne 0) {
        throw "go build 失败，退出码：$LASTEXITCODE"
    }
} finally {
    foreach ($generated in @($infoJson, (Join-Path $projectRoot $sysoName))) {
        if (Test-Path -LiteralPath $generated) {
            try {
                Remove-Item -LiteralPath $generated
            } catch {
                Write-Warning "清理生成的 Windows 资源失败：$_"
            }
        }
    }
    $env:GOOS = $null
    $env:GOARCH = $null
    Pop-Location
}

Get-Item -LiteralPath $OutputPath | Select-Object FullName, Length, LastWriteTime
