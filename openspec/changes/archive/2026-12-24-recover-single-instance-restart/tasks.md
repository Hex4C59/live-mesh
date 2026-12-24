# Tasks

**M2.6c · Implemented 待验收**　以下任务按可独立验证的行为拆分，严格遵循「红灯 → 绿灯 → 重构」TDD 流程。

## 1. 控制存储启动恢复与历史回查（`server/internal/controlstore`）

- [x] 1.1 扩展 `controlstore` 启动恢复接口 `OpenAndRecover` / `RecoverRoom`：保留 `CONTROL_NOT_INITIALIZED` 与 `INVALID_CONTROL_STATE` 硬拦截，对合法的活动场次与未决操作执行单事务收敛与装载（覆盖 `AC-54`、`AC-67`、`dbtest`）。
- [x] 1.2 实现重启收敛规则：终止崩溃前的 `WAITING`/`RESERVED`/`ACTIVE` 麦位（公开席位推进 `seat_revision`）与 `REQUESTING`/`GRANTED`/`RECOVERABLE`/`RENEWING` 观看记录，按需在同事务登记 `REVOKE_MIC`/`REVOKE_WATCH` 意图（覆盖 `AC-68`、`AC-69`、`dbtest`）。
- [x] 1.3 实现未决操作核对规则：`PUBLISH` 绝不自动重发并转为未决状态；已派发的撤权标记 `UNCERTAIN`/`PENDING`；未派发 `INTENT` 撤权保留待派发；补充按房间/身份/编号回查历史操作、观看与麦位的存储方法（覆盖 `AC-64`、`AC-66`、`AC-70`、`dbtest`）。

## 2. 房间 Actor、模拟适配器与网关恢复装配（`server/internal/room`, `adapters`, `gateway`, `server/main.go`）

- [x] 2.1 在 `room.Actor` 新增 `NewWithRecovery` 装配路径：装载恢复的 `LiveRecord` 与未决操作，在线成员与 `event_seq` 从空/0 起步；支持历史 `op`、`watch-status`、`mic-status`、`result` 跨重启回查 PostgreSQL（覆盖 `AC-64`、`AC-65`、`AC-66`、`AC-74`）。
- [x] 2.2 在 `room.Actor` 实现恢复后的迟到通知处理与 `INTENT` 撤权单次派发：仅匹配且未决的旧操作可更新；`PREPARING` 迟到匹配 `Ready` 推进至 `LIVE` 且不重发私有发布接入；`ENDED` 场次拒绝新授权且 `S1` 迟到确认不影响新场 `L2`（覆盖 `AC-64`、`AC-66`、`AC-70`）。
- [x] 2.3 为 `adapters.Mock` 增加活动场次 `media_ref` 预置能力（无 `Publish` 调用），并在 `server/main.go` 与 `gateway` 接入 `OpenAndRecover`、恢复场次互动资格快照及新榜单实例绑定（覆盖 `AC-65`、`AC-72`）。

## 3. 客户端快照衔接与跨进程重启演练（`server/recovery_test.go` 等）

- [x] 3.1 验证客户端在后台重启后旧 `Resume` 凭据/游标被拒绝，普通登录加 `JoinRoom` 收到含恢复场次的完整快照与新基线，且重启后本进程内短暂断线仍可走 M2.6a 补发与快照（覆盖 `AC-41`、`AC-71`、`sessiontest`）。
- [x] 3.2 验证恢复为 `LIVE` 的场次在重启后可正常发弹幕、点赞（总赞从 0 计起）、查个人榜与热度榜，且关播时正常结算与清理（覆盖 `AC-72`、`cachetest,sessiontest`）。
- [x] 3.3 编写并执行三次真实进程终止与同库重启端到端测试（发布结果未回、已开播、已关播但撤权未确认），核对真实 Go 后台与 Windows 客户端 A/B/C 输出、无重复发布、无幽灵成员、迟到通知隔离及日志脱敏（覆盖 `AC-73`、`AC-74`）。

## 4. 全量回归与文档自审

- [x] 4.1 运行全量回归：`go vet ./...`、`go test -count=1 ./server/...`、`go test -race`、C++ `ctest`、`interop`、`dbtest`、`cachetest`、`sessiontest` 与 `cachetest,sessiontest`。
- [x] 4.2 同步受影响包的 `AGENTS.md`，记录验证证据并提交开发者验收（未验收前不修改 `openspec/specs/` 或归档）。
