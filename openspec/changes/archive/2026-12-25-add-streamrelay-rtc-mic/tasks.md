# Tasks: StreamRelay 适配器真实 RTC 麦位授权（LiveMesh）

- [x] T1 写失败测试：`server/internal/adapters/streamrelay_rtc_test.go`（`AC-131`–`AC-134`）、`server/media_factory_test.go`（`--rtc-url` 选择）
- [x] T2 实现 `streamrelay.go` 的 `RTCURL`、`SupportsRTC`、`RequestMic` / `RevokeMic` / `RevokeLive` RTC 票据流程
- [x] T3 接入 `server/main.go`、`server/media_factory.go` 的 `--rtc-url` / `LIVEMESH_RTC_URL`
- [x] T4 跑 `go build ./...`、`go vet ./...`、`go test ./...` 与客户端 CTest 零回归
- [x] T5 双项目真实联调 `server/rtc_streamrelay_it_test.go`（`rtc_it` 标签）：真实 RTMP 开播、麦位授权、RTP 转发、下麦/关播撤权与旧凭据重放拒绝
- [x] T6 同步 `README.md`、`ARCHITECTURE.md`、`ROADMAP.md` 与各级 `AGENTS.md`

## 验证记录（Verified → Accepted 2026-12-25）

- **Go 侧**：`go build ./...`、`go vet ./...`、`go test ./...` 全绿；`server/internal/adapters` 新增 `AC-131`–`AC-134` 桩测试。
- **客户端侧**：`cmake --build client/build`、`ctest --test-dir client/build --output-on-failure` **116/116** 通过（零回归）。
- **双项目真实联调（AC-135）**：`MSYS_NO_PATHCONV=1 LIVEMESH_SR_WSL_DIR=/mnt/d/Projects/Applications/StreamRelay LIVEMESH_DATABASE_URL=<dsn> go test -tags rtc_it ./server -run TestStreamRelayRTCMicJointAC135 -count=1 -v`。
  - 环境：Windows Go 后台 `--media-provider=streamrelay --rtc-url` + Windows 客户端真实合成源 RTMP 推流 + WSL StreamRelay `--rtc-port` + 独立 PostgreSQL schema + `tools/rtc_peer.py`。
  - 实测：主播真实推流进入 `LIVE`（StreamRelay `ready=true`）；观众获批麦位后 `MicUpdated.access` 私发含 `publish_url`/`listen_url` 的紧凑 JSON；嘉宾 RTP 发布经 StreamRelay 转发，订阅端 `RECEIVED 3`；下麦与关播撤权均回报 `SUCCEEDED`，旧票据重放得到 `HELLO_DENIED`；日志与控制台无控制令牌或 `token=` 查询参数泄漏。
- **未验证项**：Windows C4 客户端四宫格、多路解码与 `listen_url` 分发；StreamRelay 重启后票据持久化；RTC 长时容量与多实例部署；跨物理机实测。
