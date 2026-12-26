#Requires -Version 7.0
<#
.SYNOPSIS
    在一次性 PostgreSQL（可选临时 Redis）里跑 sessiontest / dbtest / cachetest / rtc_it 集成测试。
.DESCRIPTION
    用 WSL pg_virtualenv 起独立的 PostgreSQL 16 临时集群（结束自动销毁，不碰日常库）。
    WSL 通过位置参数直接调用 Windows 的 go.exe，不拼接批处理命令。WSLENV 传递测试库、
    后台、客户端及 StreamRelay 路径；Windows 子进程的 PATH 优先使用 MinGW 运行库。
.PARAMETER Tags
    Go build tag，如 sessiontest、rtc_it、dbtest、'sessiontest,cachetest'。默认 sessiontest。
.PARAMETER Run
    -run 正则，默认 '.'（该 tag 下全部用例）；建议日常先传 '^TestMic' 或 'AC141$' 等窄范围。
.PARAMETER Package
    包路径，默认按 Tags 推断（rtc_it -> ./server/acceptance/media，dbtest -> ./server/...，其余 -> ./server/acceptance/...）。
.PARAMETER Timeout
    go test -timeout，默认 240s。
.PARAMETER WithRedis
    在 WSL 回环随机端口额外启动临时 Redis（用于 cachetest 或 M3 多实例测试），自动设 LIVEMESH_TEST_REDIS_URL。
.PARAMETER StreamRelayDir
    StreamRelay 源码的 WSL 绝对路径（rtc_it 需要），默认同级 StreamRelay。
.PARAMETER StreamRelayBin
    Linux 可执行文件的绝对路径，默认使用外置缓存中的 StreamRelay debug 构建。
.PARAMETER VerboseGo
    给 go test 加 -v。
.PARAMETER SkipBuild
    跳过默认构建，仅在已确认当前代码的二进制为最新时使用。
.EXAMPLE
    pwsh -NoProfile -File scripts/itest.ps1 -Run '^TestMic' -Package ./server/acceptance/mic
    pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -Run 'AC141$' -VerboseGo
    pwsh -NoProfile -File scripts/itest.ps1 -Tags sessiontest -WithRedis -Package ./server/acceptance/recovery -Run TestMultiInstanceCrossGatewayFlow
#>
[CmdletBinding()]
param(
    [string]$Tags = 'sessiontest',
    [string]$Run = '.',
    [string]$Package = '',
    [string]$Timeout = '240s',
    [switch]$WithRedis,
    [string]$StreamRelayDir = '',
    [string]$StreamRelayBin = '',
    [switch]$VerboseGo,
    [switch]$SkipBuild
)

Set-StrictMode -Version Latest
$ErrorActionPreference = 'Stop'

if (-not $Package) {
    if ($Tags -eq 'rtc_it') { $Package = './server/acceptance/media' }
    elseif ($Tags -like '*dbtest*') { $Package = './server/...' }
    else { $Package = './server/acceptance/...' }
}

# \z 匹配实际末尾（$ 也能匹配末尾换行之前）；在构建或启动 WSL 前拒绝错误参数。
if ($Tags -notmatch '\A[A-Za-z0-9_]+(?:,[A-Za-z0-9_]+)*\z') { throw 'Invalid -Tags value' }
if ($StreamRelayDir -and $StreamRelayDir -notmatch '\A/[A-Za-z0-9_/.-]+\z') { throw 'Invalid -StreamRelayDir value' }
if ($StreamRelayBin -and $StreamRelayBin -notmatch '\A/[A-Za-z0-9_/.-]+\z') { throw 'Invalid -StreamRelayBin value' }
if ($Package -notmatch '\A[A-Za-z0-9_./][A-Za-z0-9_./-]*\z') { throw 'Invalid -Package path' }
if ($Timeout -cnotmatch '\A[0-9]+(ms|s|m|h)\z') { throw 'Invalid -Timeout duration' }
if ($Run -match '[\x00-\x1f\x7f]') { throw 'Invalid control character in -Run' }

$RepoRoot = Split-Path -Parent $PSScriptRoot
. (Join-Path $PSScriptRoot 'paths.ps1')
if (-not $StreamRelayDir) { $StreamRelayDir = ConvertTo-WslPath $RelaySource }
if (-not $StreamRelayBin) { $StreamRelayBin = ConvertTo-WslPath $RelayBinary }
$results = Join-Path $CacheRoot 'TestResults/live-mesh'
[IO.Directory]::CreateDirectory($results) | Out-Null
if (-not $SkipBuild) {
    & (Join-Path $PSScriptRoot 'dev.ps1') build
}

$goExe = 'D:\Dev\Runtimes\Go\bin\go.exe'
if (-not (Test-Path -LiteralPath $goExe)) { $goExe = (Get-Command go.exe -CommandType Application).Source }
$goArgs = @('test', '-tags', $Tags, '-run', $Run, '-timeout', $Timeout, '-count=1')
if ($VerboseGo) { $goArgs += '-v' }
$goArgs += $Package

# 保持 shell 存活到 go.exe 返回，以便无论测试成败都执行 EXIT，且只回收自己的 Redis。
$runner = @'
set -eu
: "${PGUSER:?}" "${PGPASSWORD:?}" "${PGPORT:?}" "${PGDATABASE:?}"
go_exe=$(wslpath -u "$1")
export LIVEMESH_SR_WSL_DIR="$2"
with_redis=$3
export LIVEMESH_SR_WSL_BIN="$4"
cache=$(wslpath -u "$5")
shift 5
export LIVEMESH_TEST_DATABASE_URL="postgresql://${PGUSER}:${PGPASSWORD}@127.0.0.1:${PGPORT}/${PGDATABASE}?sslmode=disable"
export LIVEMESH_SERVER="$cache/Build/live-mesh/out/livemesh.exe"
export LIVEMESH_LOADGEN="$cache/Build/live-mesh/out/loadgen.exe"
export LIVEMESH_CLIENT="$cache/Build/live-mesh/client/live_mesh_client.exe"
export LIVEMESH_TEST_RESULTS="$cache/TestResults/live-mesh"
export GOCACHE="$cache/Build/go" GOMODCACHE="$cache/Packages/go-mod" GOPATH="$cache/Build/go-workspace"
export TMP="$cache/Temp" TEMP="$cache/Temp"
export WSLENV='LIVEMESH_TEST_DATABASE_URL/w:LIVEMESH_SERVER/wp:LIVEMESH_LOADGEN/wp:LIVEMESH_CLIENT/wp:LIVEMESH_TEST_RESULTS/wp:LIVEMESH_SR_WSL_DIR/w:LIVEMESH_SR_WSL_BIN/w:GOCACHE/wp:GOMODCACHE/wp:GOPATH/wp:TMP/wp:TEMP/wp'
if [ "$with_redis" = 1 ]; then
    redis_port=$(python3 -I -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1",0)); print(s.getsockname()[1])')
    redis-server --bind 127.0.0.1 --port "$redis_port" --save '' --appendonly no --loglevel warning --daemonize no &
    redis_pid=$!
    cleanup() { kill -TERM "$redis_pid" 2>/dev/null || true; wait "$redis_pid" 2>/dev/null || true; }
    trap cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    trap 'exit 129' HUP
    # 随机端口的分配与绑定不是原子操作，只使用本次子进程提供的服务。
    for _ in $(seq 1 50); do
        pid=$(redis-cli -h 127.0.0.1 -p "$redis_port" --raw INFO server 2>/dev/null | tr -d '\r' | sed -n 's/^process_id://p')
        if [ "$pid" = "$redis_pid" ]; then break; fi
        kill -0 "$redis_pid" 2>/dev/null || break
        sleep 0.1
    done
    if [ "$pid" != "$redis_pid" ]; then printf '%s\n' 'Temporary Redis not ready' >&2; exit 1; fi
    export LIVEMESH_TEST_REDIS_URL="redis://127.0.0.1:$redis_port/0"
    export WSLENV="${WSLENV}:LIVEMESH_TEST_REDIS_URL/w"
fi
"$go_exe" "$@"
'@

# 使用 ArgumentList，避免旧版 PowerShell 原生命令传参规则剥掉 shell 内的引号。
$start = [System.Diagnostics.ProcessStartInfo]::new('wsl.exe')
$start.UseShellExecute = $false
$start.Environment['PATH'] = 'D:\Dev\Toolchains\MSYS2\mingw64\bin;' + $env:Path
$start.Environment.Remove('LIVEMESH_TEST_REDIS_URL') | Out-Null
$wslArgs = @('--cd', $RepoRoot, '-e', 'pg_virtualenv', '-t', '-v', '16', 'sh', '-c',
    ($runner -replace "`r`n", "`n"), 'itest', $goExe, $StreamRelayDir, [int]$WithRedis.IsPresent, $StreamRelayBin, $CacheRoot)
foreach ($value in ($wslArgs + $goArgs)) { $start.ArgumentList.Add($value) }

Write-Host "==> itest tags=[$Tags] run=[$Run] pkg=[$Package] redis=$([bool]$WithRedis)" -ForegroundColor Cyan
$process = [System.Diagnostics.Process]::Start($start)
try {
    $process.WaitForExit()
    if ($process.ExitCode -ne 0) { throw "itest failed (exit $($process.ExitCode))" }
} finally {
    $process.Dispose()
}
