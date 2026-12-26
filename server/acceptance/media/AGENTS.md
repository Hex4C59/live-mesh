# AGENTS.md (`server/acceptance/media/`)

StreamRelay 真实 RTC 麦位与 RTP 转发的双项目联调（`rtc_it`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `rtc_fixture_it_test.go` | 文件 | 管理本次联调的 StreamRelay 子进程，通过公开接口核对分开的发布/订阅接入、端点状态、旧票拒绝及日志脱敏 |
| `rtc_streamrelay_it_test.go` | 文件 | 真实 RTMP 开播、两端分别取得麦位凭据、RTP 转发、下麦/关播撤权与重放拒绝、Windows 主播回房与管理（`AC-135`、`AC-149`～`AC-152`） |
| `rtc_revoke_retry_it_test.go` | 文件 | 真实 StreamRelay RTC 进程加控制面故障代理，验证注入撤权失败后 `RevokeDenied`、自动重试清理、旧票据拒绝与新场次不受影响（`AC-141`） |
| `rtc_windows_media_it_test.go` | 文件 | 两个 Windows 产品进程通过 Go + StreamRelay 验证合成音视频发布与解码、下麦后 HTTP-FLV 继续、再次授权和关播释放（`AC-158`）；不使用脚本收发媒体或提取私发接入 |

## 模块约束

- `rtc_streamrelay_it_test.go` 需要 `LIVEMESH_SR_WSL_DIR` 和隔离的 `LIVEMESH_TEST_DATABASE_URL`（未设置时使用原 `LIVEMESH_DATABASE_URL`，也须是回环测试库）。复用 `processtest` 的真实后台与独立 schema，由 `scripts/itest.ps1` 传入 `LIVEMESH_SERVER`、`LIVEMESH_CLIENT` 及独立的 Linux 可执行文件 `LIVEMESH_SR_WSL_BIN`，不从源码目录寻找程序。`AC-135` 通过两条独立 WS 测试会话分别取值并用外部对端验证 RTP，另用两个 Windows 客户端进程验证审批、主播回房、移除与保留观看；不从控制台提取凭据。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media`。
- `rtc_revoke_retry_it_test.go` 只需要 `LIVEMESH_SR_WSL_DIR`（含 `tools/rtc_peer.py`）与 `LIVEMESH_SR_WSL_BIN`（StreamRelay debug 程序），不需要数据库或客户端二进制。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicRevokeRetryJointAC141`。
