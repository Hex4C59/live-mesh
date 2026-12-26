#Requires -Version 7.0
# 由 dev.ps1 和 itest.ps1 在各自的脚本作用域中加载；不改用户级或系统级环境。
$CacheRoot = $env:CACHE_ROOT ?? 'E:\Cache'
if (-not [IO.Path]::IsPathFullyQualified($CacheRoot)) { throw 'CACHE_ROOT must be an absolute Windows directory' }
$BuildRoot = Join-Path $CacheRoot 'Build/live-mesh'
$ClientBuild = Join-Path $BuildRoot 'client'
$OutDir = Join-Path $BuildRoot 'out'
$env:GOCACHE = Join-Path $CacheRoot 'Build/go'
$env:GOMODCACHE = Join-Path $CacheRoot 'Packages/go-mod'
$env:GOPATH = Join-Path $CacheRoot 'Build/go-workspace'
$env:TMP = $env:TEMP = Join-Path $CacheRoot 'Temp'
$env:VCPKG_ROOT = 'D:\Dev\Toolchains\vcpkg'
$env:VCPKG_BINARY_SOURCES = 'clear;files,' + (Join-Path $CacheRoot 'Packages/vcpkg') + ',readwrite'
[IO.Directory]::CreateDirectory($env:TMP) | Out-Null

# 传给 wsl.exe 的是独立参数；Windows 开发命令无需先安装或启动 WSL。
function ConvertTo-WslPath([string]$WindowsPath) {
    $path = wsl.exe -e wslpath -u $WindowsPath
    if ($LASTEXITCODE -ne 0 -or -not $path) { throw "Cannot convert $WindowsPath to WSL path" }
    return $path.Trim()
}
$RelaySource = Join-Path (Split-Path -Parent $RepoRoot) 'StreamRelay'
$RelayBinary = Join-Path $CacheRoot 'Build/StreamRelay/debug/streamrelay'
