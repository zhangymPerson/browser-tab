# Install the freshly built bin\btab.exe into a global PATH directory on
# Windows: %USERPROFILE%\.local\bin (override with $env:BTAB_INSTALL_DIR).
# The directory is appended to the user PATH if missing.
$ErrorActionPreference = "Stop"

if (-not $env:BTAB_INSTALL_DIR) {
    $InstallDir = Join-Path $env:USERPROFILE ".local\bin"
} else {
    $InstallDir = $env:BTAB_INSTALL_DIR
}

$Src = Join-Path (Get-Location) "bin\btab.exe"
if (-not (Test-Path $Src)) { throw "未找到 $Src，请先构建（just build-windows）" }
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null

$newVersion = (& $Src version 2>$null)
if (-not $newVersion) { $newVersion = "unknown" }
$target = Join-Path $InstallDir "btab.exe"
if (Test-Path $target) {
    $oldVersion = (& $target version 2>$null)
    if (-not $oldVersion) { $oldVersion = "unknown" }
    Write-Host "检测到已安装版本: $oldVersion → 升级到 $newVersion"
} else {
    Write-Host "未检测到旧版本，全新安装 $newVersion"
}

Copy-Item $Src $target -Force
Write-Host "已安装: $target ($newVersion)"

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$InstallDir*") {
    $sep = ";"
    $newPath = if ($userPath) { "$userPath$sep$InstallDir" } else { $InstallDir }
    [Environment]::SetEnvironmentVariable("Path", $newPath, "User")
    Write-Host "已把 $InstallDir 加入用户 PATH（新终端生效）"
} else {
    Write-Host "$InstallDir 已在用户 PATH 中"
}
