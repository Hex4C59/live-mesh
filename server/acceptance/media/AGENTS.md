# AGENTS.md (`server/acceptance/media/`)

StreamRelay 真实 RTC 麦位与 RTP 转发的双项目联调（`rtc_it`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `rtc_streamrelay_it_test.go` | 文件 | 真实 RTMP 开播、麦位票据授权、RTP 转发、下麦/关播撤权与旧凭据重放拒绝（`AC-135`） |
| `rtc_revoke_retry_it_test.go` | 文件 | 真实 StreamRelay RTC 进程加控制面故障代理，验证注入撤权失败后 `RevokeDenied`、自动重试清理、旧票据拒绝与新场次不受影响（`AC-141`） |

## 模块约束

- `rtc_streamrelay_it_test.go` 需要 WSL 中的 StreamRelay 构建产物、`LIVEMESH_DATABASE_URL` 与 `LIVEMESH_SR_WSL_DIR`；使用独立 PostgreSQL schema，不触碰其他测试数据。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicJointAC135`。
- `rtc_revoke_retry_it_test.go` 只需要 `LIVEMESH_SR_WSL_DIR`（StreamRelay debug 构建与 `tools/rtc_peer.py`），不需要数据库或客户端二进制。运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicRevokeRetryJointAC141`。
