# Tasks: 失败票据撤权记录与重试（LiveMesh）

## 1. 批量撤权逐张尝试与如实回报（AC-133、AC-136）

- [x] 1.1 先写失败测试：扩展 `server/internal/adapters/streamrelay_control_test.go` 的 `controlStub`（撤销调用计数、按票据注入失败），新增 `RevokeMic` 与 `RevokeLive` 首/中/末张失败的桩测试，运行 `go test ./server/internal/adapters/ -run StreamRelay -count=1` 确认现行实现提前返回的失败原因
- [x] 1.2 在 `streamrelay.go` 新增 `revokeBatch`，让 `RevokeMic`/`RevokeLive`/`RevokeWatch` 逐张尝试全部票据并按全部确认结果发 `Revoked`/`RevokeDenied`，回归 1.1 与既有 `AC-131`–`AC-135` 用例通过
- [x] 1.3 将 `RenewWatch` 旧票据撤销、`pollReady` 超时/查询失败撤销与 `RequestMic` 失败清理撤销改走同一路径并补失败用例，回归通过
- [x] 1.4 更新 `server/internal/adapters/AGENTS.md` 的适配器职责说明

## 2. 待重试记录与定时重试（AC-137、AC-140）

- [x] 2.1 写失败测试：注入一次撤权失败后恢复控制面并缩短 `RevokeRetryInterval`，断言失败票据被重试撤销、记录移除、无额外 `MediaEvent`，确认失败原因
- [x] 2.2 在 `streamRelayState` 增加 `pendingRevokes` 与上限/到期淘汰，在 `Run` 的 `select` 增加重试 ticker 与单次尝试超时，回归 2.1 通过
- [x] 2.3 写失败测试：控制面持续不可用直到票据过期，断言到期后停止重试并移除记录、待重试表不超上限、新任务不被阻塞；实现并回归通过

## 3. 重复撤权与新场次隔离（AC-138、AC-139）

- [x] 3.1 写失败测试：首次 `RevokeMic`/`RevokeLive` 回报 `RevokeDenied` 后，恢复前重复撤权仍回报 `RevokeDenied`、恢复后回报 `Revoked`，确认失败原因并实现通过
- [x] 3.2 写失败测试：L1 待重试票据重试期间 L2 开播并授权/撤权，断言 L2 票据与事件不变，确认失败原因并实现通过
- [x] 3.3 检查测试输出、事件与错误文本不含票据原文与控制令牌

## 4. 回归、文档与双项目联调（AC-141）

- [x] 4.1 同步 `README.md`、`ARCHITECTURE.md`、`ROADMAP.md` 与 `server/internal/adapters/AGENTS.md` 的撤权重试说明
- [x] 4.2 运行 `go build ./...`、`go vet ./...`、`go test ./...` 与客户端 `cmake --build client/build`、`ctest --test-dir client/build --output-on-failure` 零回归
- [x] 4.3 与 StreamRelay `harden-rtc-session-reliability` 真实进程联调：注入一次撤权失败并恢复控制面，验证重试清理、旧票据 `HELLO_DENIED` 与新场次不受影响，记录双方版本与证据

## Workflow follow-up

- 开发者验收后同步 `openspec/specs/real-media-authorization/spec.md`、`openspec/specs/streamrelay-rtc-mic/spec.md` 并归档本变更。

## 验证记录（Verified → Accepted 2026-12-26）

- **开发者验收**：2026-12-26 明确验收本变更。

- **Go 侧**：`go build ./...`、`go vet ./...`、`go test ./... -count=1` 全绿；`server/internal/adapters` 新增 `streamrelay_revoke_retry_test.go` 覆盖 `AC-133`（修订）与 `AC-136`–`AC-140`，原有 `AC-112`/`AC-119`–`AC-135` 用例零回归。`CC=gcc CXX=g++ go test -race ./server/internal/adapters/ -count=1` 通过（无数据竞争）。
- **红灯记录**：实现前 8 项新测试均按预期失败（`RevokeMic`/`RevokeLive` 首张失败即返回、`RevokeMic` 重复撤权误报 `Revoked`、无重试/上限/到期、内部撤销失败丢失）。
- **客户端侧**：`cmake --build client/build` 无改动；将 MinGW `bin` 加入 PATH 后 `ctest --test-dir client/build --output-on-failure` **116/116** 通过（未加入 PATH 时因缺少运行库 DLL 返回 `0xc0000139`，属环境问题）。
- **双项目联调（AC-141）**：`MSYS_NO_PATHCONV=1 LIVEMESH_SR_WSL_DIR=/mnt/d/Projects/Applications/StreamRelay go test -tags rtc_it -count=1 -v ./server/acceptance/media -run TestStreamRelayRTCMicRevokeRetryJointAC141` 通过（2.33s）。真实 StreamRelay debug 进程前加回环控制代理：注入撤权失败后 `RevokeMic` 回报 `RevokeDenied` 且旧票据仍有效；恢复后自动重试使旧发布/订阅票据 `HELLO` 均被拒；新场次 L2 票据保持有效并可正常撤权；StreamRelay 日志无控制令牌与票据。
- **既有联合回归（AC-135）**：重建 `out/livemesh.exe` 后以 `LIVEMESH_DATABASE_URL=postgres://livemesh_it:***@127.0.0.1:5432/livemesh_it?sslmode=disable` 运行 `TestStreamRelayRTCMicJointAC135` 通过（5.24s）：真实 RTMP 开播进入 `LIVE`、麦位授权、RTP 转发 `RECEIVED 3`、下麦与关播旧票据重放被拒。
- **未验证项**：待重试记录跨进程重启持久化（非目标，依赖票据 TTL）；真实 Windows 客户端连麦画面与声音（C4.2+）；StreamRelay 重启后票据持久化。
