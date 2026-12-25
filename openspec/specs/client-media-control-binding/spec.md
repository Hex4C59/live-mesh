# client-media-control-binding Specification

## Purpose

定义 Windows 客户端 C1 控制面（会话、场次、观看授权与断线恢复事件）驱动 C3 单路媒体面（RTMP 推流与 HTTP-FLV 拉流）自动启停的联动行为、幂等与代次隔离、断线快照对账、三段 TTFF 计时与凭据脱敏要求（`AC-113`–`AC-118`）。

## Requirements

### Requirement: 控制面事件驱动的幂等单路媒体启停

Windows 客户端 SHALL 提供可选的「控制面 → 单路媒体面」桥接层（不破坏 `livemesh_session` 单向依赖边界），根据 `session::Event` 的直播场次与观看授权状态幂等启停 RTMP 推流与 HTTP-FLV 拉流，并在关播、撤权、离房或退出时立即释放资源。

#### Scenario: AC-113 主播开播自动推流与关播/离房停流

- **GIVEN** 客户端以 `--auto-publish-base` 启动并作为主播进入房间
- **WHEN** 收到当前场次进入 `preparing`/`live` 的 `Live` 事件（含重复通知），随后收到 `closing`/`ended` 或 `Left`
- **THEN** 同一 `live_id` 仅启动一次推流；关播或离房时立即触发 `StopPublish` 并归还帧池、关闭连接

#### Scenario: AC-114 观众授权自动拉流、撤权停流与旧代次隔离

- **GIVEN** 客户端以 `--auto-play-base` 启动并进入房间
- **WHEN** 收到 `WatchUpdate`（`state=granted/ready` 且无 `revoke`），随后依次收到旧 `generation` 更新与带 `revoke` 的撤权更新
- **THEN** 同一 `(live_id, generation)` 仅启动一次拉流；旧代次更新被忽略且不重启旧流；收到撤权/拒绝/过期或关播时立即触发 `StopPlay`

#### Scenario: AC-115 断线重连与快照对账防误启

- **GIVEN** 客户端正在推流或拉流
- **WHEN** 收到 `Reconnecting` 后分别收到同场次 `Snapshot` 或已结束/新 `live_id` 的 `Snapshot`
- **THEN** `Reconnecting` 期间不反复重建媒体流；同场次快照保持运行；已结束或换场快照立即停旧流（并在新场次获准时切换）

#### Scenario: AC-116 三段 TTFF 串联与凭据脱敏

- **GIVEN** 观众端通过 C1 授权事件启动自动拉流
- **WHEN** `WatchUpdate(granted)` 到达后收到首个 IDR 并完成首帧渲染
- **THEN** `AvSyncEngine` 独立记录授权时间戳（`auth_granted_at_ms`）、流就绪时间戳（`stream_ready_at_ms`）与首帧时间戳（`first_frame_at_ms`）；日志与输出不包含任何令牌或 `access` 私有值

#### Scenario: AC-117 零警告构建与客户端全量回归

- **GIVEN** 客户端接入 `media_bridge` 与 `--auto-publish-base`/`--auto-play-base` 参数
- **WHEN** 执行 `cmake --build client/build` 与全量 `ctest`
- **THEN** 编译零警告通过，既有 108 项单测与新增 C1×C3 单测全部通过

#### Scenario: AC-118 控制面 + StreamRelay 双端联动端到端实测

- **GIVEN** 本机 Go `live-mesh server`（`--media-provider=streamrelay`）与 WSL `StreamRelay` Origin 均在运行
- **WHEN** 主播端开播自动推流、观众端获准自动拉流，随后主播关播
- **THEN** 双端按信令自动建流与停流，观察到正常解码渲染、TTFF 三段耗时与关播后回环媒体连接归零
