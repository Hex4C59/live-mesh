# AGENTS.md (`server/acceptance/media/`)

StreamRelay 真实 RTC 麦位与 RTP 转发的双项目联调（`rtc_it`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `rtc_fixture_it_test.go` | 文件 | 管理本次联调的 StreamRelay 子进程，通过公开接口核对分开的发布/订阅接入、端点状态、旧票拒绝及日志脱敏 |
| `rtc_streamrelay_it_test.go` | 文件 | 真实 RTMP 开播、两端分别取得麦位凭据、RTP 转发、下麦/关播撤权与重放拒绝、Windows 主播回房与管理（`AC-135`、`AC-149`～`AC-152`） |
| `rtc_revoke_retry_it_test.go` | 文件 | 真实 StreamRelay RTC 进程加控制面故障代理，验证注入撤权失败后 `RevokeDenied`、自动重试清理、旧票据拒绝与新场次不受影响（`AC-141`） |
| `rtc_windows_media_it_test.go` | 文件 | 两个 Windows 产品进程通过 Go + StreamRelay 验证合成音视频发布与解码、下麦后 HTTP-FLV 继续、再次授权和关播释放（`AC-158`）；共享控制台流程持续读取项目两端日志，不提取私发接入 |
| `rtc_impairment_it_test.go` | 文件 | 仅用 stdin/JSON 操控 StreamRelay 回环 UDP 损伤工具，核对阶段、计数、退出及 Windows/WSL 时钟偏差区间 |
| `rtc_weak_network_it_test.go` | 文件 | 复用 `AC-158` 控制流程的真实 `AC-167` 双进程弱网对照、补发、PLI、限带和短断 |
| `rtc_weak_network_stats_it_test.go` | 文件 | `AC-167` 控制台指标解析、最近秩 P95 和保守恢复判定及假数据测试 |

## 模块约束

- `rtc_streamrelay_it_test.go` 需要 `LIVEMESH_SR_WSL_DIR` 和隔离的 `LIVEMESH_TEST_DATABASE_URL`（未设置时使用原 `LIVEMESH_DATABASE_URL`，也须是回环测试库）。复用 `processtest` 的真实后台与独立 schema，由 `scripts/itest.ps1` 传入 `LIVEMESH_SERVER`、`LIVEMESH_CLIENT` 及独立的 Linux 可执行文件 `LIVEMESH_SR_WSL_BIN`，不从源码目录寻找程序。`AC-135` 通过两条独立 WS 测试会话分别取值并用外部对端验证 RTP，另用两个 Windows 客户端进程验证审批、主播回房、移除与保留观看；不从控制台提取凭据。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media`。
- `rtc_revoke_retry_it_test.go` 只需要 `LIVEMESH_SR_WSL_DIR`（含 `tools/rtc_peer.py`）与 `LIVEMESH_SR_WSL_BIN`（StreamRelay debug 程序），不需要数据库或客户端二进制。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicRevokeRetryJointAC141`。
- `AC-167` 同 `AC-158` 使用当次构建的客户端与后台、隔离的回环 PG，另需 WSL 源目录中的 `tools/rtc_impairment.py` 和已验证的支持 RTCP 的 StreamRelay。优先用 `pwsh -NoProfile -File scripts/itest.ps1 -Tags rtc_it -VerboseGo -Timeout 600s`；环境已备好时在 PowerShell 加载 `. E:\env.ps1`，执行 `go test -tags rtc_it -count=1 -v -timeout 600s ./server/acceptance/media -run '^TestStreamRelayWindowsRTCWeakNetworkAC167$'`。可追加 `/baseline` 或 `/one-second-outage` 等子测试过滤。
- `AC-167` 各子测试使用独立后台 schema、上游与一对产品客户端，仅 `--rtc-url` 经损伤端口。基线双轨稳定后预热至少 5 秒、汇总覆盖 30 秒的完整统计窗口；另测下行 1/5/10% 丢包与 20/50/100 ms 附加抖动、上下行单包补发、下行视频突发丢包与 PLI、上行限带再释放及双向一秒短断。限带预算按同次实测视频原包速率的 45% 加 120 kbps 音频和报文开销设置，并记录实际命中。正常 P95 与短断恢复分别采用合并直方图最近秩及工具时钟校准区间；不当作实机听看或局域网结果。仅假数据验证：`go test -tags rtc_it ./server/acceptance/media -run '^TestWeakRTC'`。
