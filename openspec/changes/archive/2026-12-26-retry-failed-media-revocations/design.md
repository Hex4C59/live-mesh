# Design: 失败票据撤权记录与重试（LiveMesh）

## Context

现状与问题见 `proposal.md`。`adapters.StreamRelay` 的 `Run` 单协程串行处理 `room.MediaJob` 并维护 `streamRelayState`（`server/internal/adapters/AGENTS.md` 约束：票据状态只在 `Run` 内串行维护，票据与控制令牌不得进入 `Reference`、日志或公开消息）。控制面客户端 `srvClient()` 超时 2 秒；StreamRelay 的 `POST /control/v1/grants/revoke` 对未知或已撤销票据返回 `200 {"ok":true,"closed":0}`，可安全重复调用。房间侧只接受活动操作的结果，`RevokeDenied` 记为 `FAILED`/`REVOKE_DENIED`，非活动操作的迟到事件被忽略。

## Goals / Non-Goals

- Goals：批内全部票据都被尝试；未全部确认不报 `Revoked`；失败票据在内存中保留并按间隔重试；重试与新场次和其他授权隔离；重试有界、到期停止、不泄密。
- Non-Goals：见 `proposal.md` 非目标；不修改房间状态机、控制态持久化、`mock` 适配器或协议。

## Decisions

### 1. 待重试表放在适配器 `Run` 协程内

- 在 `streamRelayState` 增加 `pendingRevokes map[string]pendingRevoke`，键为票据原文（只在内存中，不进入事件或日志）。记录字段：`token`、`live`、`appID`、`watchID`、`expiresAt`（签发时间加对应 TTL：`publish`/`rtc_*` 15 分钟，`watch` 10 分钟）、`nextAt`、`attempts`。
- 所有读写都在 `Run` 协程内完成，不加锁，延续现有状态归属约束。
- 备选：独立 goroutine + 互斥锁并行重试。放弃原因是会打破「票据状态只在 `Run` 内维护」的约束，并使退出取消与 `events` 写入顺序复杂化。

### 2. 批量撤销：逐张尝试，全部确认才报成功

- 新增 `revokeBatch(ctx, st, tokens []pendingRevoke) bool`：对每张票据调用 `revokeGrant`；成功则从 `pendingRevokes` 删除；失败则写入或更新待重试记录（`nextAt = now + retryInterval`，`attempts++`）并继续下一张；返回是否全部确认。
- `RevokeMic`：取 `rtcByID[j.ApplicationID]`（若存在）的 `publishToken`/`listenToken`，并合并 `pendingRevokes` 中 `live == j.LiveID && appID == j.ApplicationID` 的记录；删除 `rtcByID` 后调用 `revokeBatch`。
- `RevokeLive`：取 `publish`、`watchByLive`、`rtcByID` 中该场次的全部票据，并合并 `pendingRevokes` 中 `live == j.LiveID` 的记录；清理场次内存表并取消 `publishStop` 后调用 `revokeBatch`。
- `RevokeWatch`：取 `watchByID[j.WatchID]`（若存在）并合并 `watchID == j.WatchID` 的待重试记录；删除记录后调用 `revokeBatch`。
- `RevokeMic`/`RevokeLive`/`RevokeWatch` 在 `revokeBatch` 返回真时发 `Revoked`，否则发 `RevokeDenied`；内存表无记录且无待重试记录时按现有幂等语义发 `Revoked`。
- `RenewWatch` 撤销旧票据、`pollReady` 超时/查询失败的撤销、`RequestMic` 登记失败清理的撤销统一走 `revokeBatch`，但不发事件。

### 3. 重复撤权合并待重试票据

- 重复的 `RevokeMic`/`RevokeLive`/`RevokeWatch` 通过上述归属匹配把仍待重试的票据纳入同一批次同步重试：仍失败则继续回报 `RevokeDenied`（满足「未确认时不报整场成功」），全部确认后回报 `Revoked`（保持 AC-133 幂等语义）。
- 归属匹配使用 `live`、`appID`、`watchID` 而不是仅凭票据，确保旧场次的待重试记录不会被新场次撤权误取。

### 4. 重试由 `Run` 的定时器调度，尝试在辅助协程执行，不发事件

- `Run` 的 `select` 增加 `time.Ticker`，间隔取新增可选字段 `StreamRelay.RevokeRetryInterval`（`<= 0` 时默认 1 秒；测试可设为毫秒级）。
- 每次 tick 在 `Run` 内收集 `nextAt <= now` 且 `expiresAt > now` 的记录（每 tick 上限 16 张），把这些记录的 `nextAt` 推迟一个间隔后交给辅助协程 `runRetryAttempts` 逐张调用 `revokeGrant`（每次尝试 `context.WithTimeout(ctx, 2*time.Second)`），结果经 `retryResults` 通道送回 `Run`：成功删除记录；失败且记录仍在时更新 `attempts` 与 `nextAt`；到达 `expiresAt` 的记录在 tick 时直接删除并停止重试。这样控制面挂起时不会阻塞 `jobs` 处理，而待重试表仍只在 `Run` 内修改。
- 重试成功只清理上游与内存记录，**不发送 `MediaEvent`**：房间已把该操作记为 `FAILED`/`REVOKE_DENIED`，非活动操作的迟到事件会被忽略；重发事件只会制造重复或误导性结果。
- 新场次的任务在 `select` 中与 tick 交替处理；重试按票据逐一撤销，不会读取或修改其他场次的 `publish`/`watchByLive`/`rtcByID` 记录，因此不影响新场次。

### 5. 有界与到期

- `pendingRevokes` 设数量上限（如 1024）；达到上限时按 `expiresAt` 最早者淘汰，防止控制面长时间不可用时无界增长。票据到期后记录移除，不再请求；上游票据本身也会被 StreamRelay 过期扫描清除。
- 重试间隔固定，不做指数退避；每次 tick 限量避免大量失败票据长时间占用 `Run`。

### 6. 不持久化待重试记录

- 待重试表仅在内存；适配器或进程重启后丢失，未撤销票据由 10–15 分钟 TTL 自然过期，房间控制库已记录操作 `FAILED`/`REVOKE_DENIED`。如需跨重启重试需另立变更设计持久化。

## 接口与配置

- `StreamRelay` 新增可选字段 `RevokeRetryInterval time.Duration`（默认 1 秒），由 `server/internal/startup/media_factory.go` 保持零值即可，测试直接构造适配器设置短间隔。
- 不新增 CLI 参数、不修改 `signaling.proto`、不修改 StreamRelay 控制接口。

## Risks / Trade-offs

- 重试尝试在辅助协程执行、结果经通道送回 `Run` → 控制面挂起时不会阻塞新任务；同一票据在尝试期间可能被重复撤权请求同步再试一次（幂等），迟到的失败结果不会复活已被确认撤销的记录。
- 重复撤权在未确认时从 `Revoked` 变为 `RevokeDenied` → 符合「未确认时不报整场成功」，但依赖旧行为的调用方需知悉；房间仅对活动撤权操作消费结果，通常无影响。
- 不持久化 → 重启丢失待重试记录，由 TTL 限制暴露窗口；已在待确认事项中列明。
- 票据原文作为内存 map 键 → 不进入 `Reference`、事件、日志或错误文本；测试检查输出脱敏。

## 验证方法

- 在 `server/internal/adapters/streamrelay_control_test.go` / `streamrelay_rtc_test.go` 的 `controlStub` 上增加按票据注入失败、撤销调用计数与按序失败/恢复能力；测试设置 `RevokeRetryInterval` 为毫秒级并用轮询等待重试完成。
- 覆盖 `AC-133`（修订）与 `AC-136`–`AC-141`：批内首/中/末张失败仍尝试其余、自动重试与事件静默、新场次隔离、未确认前重复撤权、到期停止与上限、全量回归与双项目联调。
- 运行 `go build ./...`、`go vet ./...`、`go test ./...` 与客户端 `cmake --build client/build`、`ctest --test-dir client/build --output-on-failure` 零回归；联调与 StreamRelay `harden-rtc-session-reliability` 真实进程单独留证。
