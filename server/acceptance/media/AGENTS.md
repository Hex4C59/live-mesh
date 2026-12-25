# AGENTS.md (`server/acceptance/media/`)

StreamRelay 真实 RTC 麦位与 RTP 转发的双项目联调（`rtc_it`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `rtc_streamrelay_it_test.go` | 文件 | 真实 RTMP 开播、麦位票据授权、RTP 转发、下麦/关播撤权与旧凭据重放拒绝（`AC-135`） |

## 模块约束

- 需要 WSL 中的 StreamRelay 构建产物、`LIVEMESH_DATABASE_URL` 与 `LIVEMESH_SR_WSL_DIR`；使用独立 PostgreSQL schema，不触碰其他测试数据。
- 运行：`go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicJointAC135`。
