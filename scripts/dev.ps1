#Requires -Version 7.0
<#
.SYNOPSIS
    LiveMesh 本机常用开发命令统一入口，内置已踩过的工具链坑规避规则。
.DESCRIPTION
    子命令：
      doctor    体检工具链与依赖路径（Go、MinGW、gtest DLL、protoc、StreamRelay）
      build     外置构建后台、loadgen、客户端和 signaling_interop
      test      跑 Go build/vet/test 与客户端 CTest；加 -Race 时自动使用 MinGW gcc/g++
      interop   构建并运行 8 项 Go/C++ 离线互通测试（自动处理 TMP 路径过长与 helper 路径）
      gen-proto 按 README 规则重生成 Go Protobuf 类型（自动挑选可用的 protoc 与 protoc-gen-go）
    所有命令只修改当前子进程环境，不改全局 PATH 或用户配置。
.EXAMPLE
    pwsh -NoProfile -File scripts/dev.ps1 doctor
    pwsh -NoProfile -File scripts/dev.ps1 test -Race
    pwsh -NoProfile -File scripts/dev.ps1 interop
    pwsh -NoProfile -File scripts/dev.ps1 gen-proto
#>
[CmdletBinding()]
param(
    [Parameter(Position = 0, Mandatory = $true)]
    [ValidateSet('doctor', 'build', 'test', 'interop', 'gen-proto')]
    [string]$Command,

    [switch]$Race,
    [switch]$SkipClient,
    [string]$Filter = ''
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

$RepoRoot = Split-Path -Parent $PSScriptRoot
Set-Location $RepoRoot
. (Join-Path $PSScriptRoot 'paths.ps1')

$GoBinDir = 'D:\Dev\Runtimes\Go\bin'
$MingwBinDir = 'D:\Dev\Toolchains\MSYS2\mingw64\bin'
$GoExe = Join-Path $GoBinDir 'go.exe'
if (-not (Test-Path $GoExe)) { $GoExe = 'go' }

# 子进程同时需要 MinGW DLL（客户端/libprotobuf/libgtest）和 Go 工具。
function Set-ToolchainPath {
    $goUserBin = Join-Path (& $GoExe env GOPATH) 'bin'
    $extra = @($MingwBinDir, $GoBinDir, $goUserBin, (Join-Path $RepoRoot '.agents/bin')) | Where-Object { Test-Path $_ }
    $env:Path = (($extra -join ';') + ';' + $env:Path)
}

function Invoke-Step {
    param([string]$Name, [scriptblock]$Body)
    Write-Host "==> $Name" -ForegroundColor Cyan
    & $Body
    if ($LASTEXITCODE -ne 0) { throw "$Name failed (exit $LASTEXITCODE)" }
}

function Get-WorkingProtoc {
    # 优先使用本次客户端配置安装的宿主工具；每个候选都实测 --version 和 DLL 加载。
    $candidates = @(
        (Join-Path $ClientBuild 'vcpkg_installed/x64-mingw-dynamic/tools/protobuf/protoc.exe'),
        'D:\Dev\Toolchains\vcpkg\packages\protobuf_x64-mingw-dynamic\tools\protobuf\protoc.exe',
        'D:\Dev\Toolchains\vcpkg\buildtrees\protobuf\x64-mingw-dynamic-rel\protoc.exe'
    )
    foreach ($candidate in $candidates) {
        if (-not (Test-Path $candidate)) { continue }
        $prevPath = $env:Path
        try {
            # 同目录 DLL 优先加入 PATH 与 MinGW 运行库。
            $env:Path = (Split-Path -Parent $candidate) + ';' + $MingwBinDir + ';' + $prevPath
            $ver = & $candidate --version 2>$null
            if ($LASTEXITCODE -eq 0 -and $ver -match '33\.4') {
                return @{ Exe = $candidate; Dir = (Split-Path -Parent $candidate); Version = "$ver".Trim() }
            }
        } catch { }
        finally { $env:Path = $prevPath }
    }
    throw 'No working protoc 33.4 found (checked vcpkg packages and vcpkg_installed).'
}

function Get-ProtocGenGo {
    param([switch]$Install)
    $goBin = Join-Path (& $GoExe env GOPATH) 'bin'
    $candidates = @(
        (Join-Path $RepoRoot '.agents/bin/protoc-gen-go.exe'),
        (Join-Path $goBin 'protoc-gen-go.exe')
    )
    foreach ($candidate in $candidates) {
        if (Test-Path $candidate) { return $candidate }
    }
    if (-not $Install) { return $null }
    Invoke-Step 'install protoc-gen-go@v1.36.12' {
        $env:GOBIN = $goBin
        & $GoExe install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
    }
    $installed = Join-Path $goBin 'protoc-gen-go.exe'
    if (-not (Test-Path $installed)) { throw 'protoc-gen-go.exe not found after install' }
    return $installed
}

Set-ToolchainPath

switch ($Command) {
    'doctor' {
        Write-Host 'Repo: ' $RepoRoot
        Write-Host 'Go:   ' (& $GoExe version)
        $gpp = Join-Path $MingwBinDir 'g++.exe'
        if (Test-Path $gpp) { Write-Host 'g++:  ' (& $gpp --version | Select-Object -First 1) }
        $protoc = Get-WorkingProtoc
        Write-Host 'protoc:' $protoc.Version '(' $protoc.Exe ')'
        $plugin = Get-ProtocGenGo
        Write-Host ('protoc-gen-go: ' + $(if ($plugin) { "$(& $plugin --version)" } else { 'NOT INSTALLED (run gen-proto to install v1.36.12)' }))
        $dllsOk = Test-Path (Join-Path $MingwBinDir 'libstdc++-6.dll')
        Write-Host ('MinGW runtime DLLs on PATH: ' + $dllsOk)
        Write-Host 'Build:' $BuildRoot
        $srDir = ConvertTo-WslPath $RelaySource
        $srBin = ConvertTo-WslPath $RelayBinary
        $srCheck = wsl.exe -e sh -c 'test -x "$1" && test -f "$2/tools/rtc_peer.py" && echo ok' doctor $srBin $srDir 2>$null
        Write-Host ('StreamRelay WSL build + rtc_peer.py (' + $srBin + ', ' + $srDir + '): ' + $(if ($srCheck -eq 'ok') { 'ready' } else { 'MISSING' }))
        $pgOk = wsl.exe -e sh -c 'command -v pg_virtualenv >/dev/null && echo ok' 2>$null
        Write-Host ('WSL pg_virtualenv (disposable PostgreSQL): ' + $(if ($pgOk -eq 'ok') { 'ready' } else { 'MISSING' }))
        return
    }
    'build' {
        [IO.Directory]::CreateDirectory($OutDir) | Out-Null
        Invoke-Step 'go build livemesh' { & $GoExe build -o (Join-Path $OutDir 'livemesh.exe') ./server }
        Invoke-Step 'go build loadgen' { & $GoExe build -o (Join-Path $OutDir 'loadgen.exe') ./server/loadgen }
        Invoke-Step 'cmake build client' { cmake --build $ClientBuild }
        Invoke-Step 'cmake build signaling_interop' { cmake --build $ClientBuild --target signaling_interop }
        return
    }
    'test' {
        Invoke-Step 'go build ./...' { & $GoExe build ./... }
        Invoke-Step 'go vet ./...' { & $GoExe vet ./... }
        if ($Race) {
            # 默认 CC 可能指向不存在的 LLVM clang；MinGW gcc 已通过本仓库 -race 验证。
            $prevCC, $prevCXX = $env:CC, $env:CXX
            try {
                $env:CC = Join-Path $MingwBinDir 'gcc.exe'
                $env:CXX = Join-Path $MingwBinDir 'g++.exe'
                $goArgs = @('test', '-count=1', '-timeout', '120s', '-race', './server/internal/room', './server/internal/adapters', './server/internal/gateway')
                Invoke-Step 'go test -race (room/adapters/gateway)' { & $GoExe @goArgs }
            } finally { $env:CC = $prevCC; $env:CXX = $prevCXX }
        }
        $goTestArgs = @('test', '-count=1', './...')
        if ($Filter) { $goTestArgs += @('-run', $Filter) }
        Invoke-Step 'go test ./...' { & $GoExe @goTestArgs }
        if (-not $SkipClient) {
            Invoke-Step 'cmake build client' { cmake --build $ClientBuild }
            Invoke-Step 'ctest' { ctest --test-dir $ClientBuild --no-tests=error --output-on-failure }
        }
        return
    }
    'interop' {
        Invoke-Step 'build signaling_interop' { cmake --build $ClientBuild --target signaling_interop }
        $helper = (Resolve-Path (Join-Path $ClientBuild 'signaling_interop.exe')).Path
        # 使用短路径，避免 t.TempDir() 超过 helper 的路径限制。
        $tmpRoot = Join-Path $CacheRoot 'Temp'
        New-Item -ItemType Directory -Force -Path $tmpRoot | Out-Null
        $prevTmp, $prevTemp, $prevHelper = $env:TMP, $env:TEMP, $env:LIVEMESH_INTEROP_HELPER
        try {
            $env:TMP = $tmpRoot
            $env:TEMP = $tmpRoot
            $env:LIVEMESH_INTEROP_HELPER = $helper
            Invoke-Step 'Go/C++ interop tests' { & $GoExe test -tags interop -count=1 -v -run '^TestInterop' ./server/internal/signaling }
        } finally {
            $env:TMP = $prevTmp
            $env:TEMP = $prevTemp
            $env:LIVEMESH_INTEROP_HELPER = $prevHelper
        }
        return
    }
    'gen-proto' {
        $protoc = Get-WorkingProtoc
        $plugin = Get-ProtocGenGo -Install
        $prevPluginPath = $env:PATH
        try {
            # PowerShell 原生进程调用不经 Git Bash/MSYS 参数转换，--go_opt=module=... 保持原样。
            $env:PATH = (Split-Path -Parent $plugin) + ';' + $protoc.Dir + ';' + $MingwBinDir + ';' + $prevPluginPath
            Invoke-Step "protoc ($($protoc.Version))" {
                & $protoc.Exe -I shared/protobuf --go_out=. '--go_opt=module=github.com/Hex4C59/live-mesh' shared/protobuf/client/v1/signaling.proto
            }
        } finally { $env:PATH = $prevPluginPath }
        return
    }
}
