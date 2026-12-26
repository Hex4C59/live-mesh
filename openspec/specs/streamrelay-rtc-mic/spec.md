# streamrelay-rtc-mic Specification

## Purpose

定义 LiveMesh `streamrelay` 适配器在配置 `--rtc-url` 与真实控制面后，通过 StreamRelay 最小 RTP/SFU 能力完成真实麦位授权、分别私发嘉宾发布与主播订阅紧凑 JSON 接入信息以及按上游结果撤权的行为契约（`AC-131`–`AC-135`，`AC-133` 含双票据全部尝试与失败票据重试）。

## Requirements

### Requirement: RTC 能力开关与兼容

`streamrelay` 适配器 SHALL 仅在 `ControlURL`、`ControlToken` 与合法 `RTCURL`（`rtc://host:port`）同时具备时使 `SupportsRTC()` 返回 `true`；缺少任一条件时返回 `false`，`RequestMic` 仍返回 `MicDenied`，`mock` 适配器行为保持不变。

#### Scenario: AC-131 能力开关与兼容
- **GIVEN** `streamrelay` 适配器分别处于空配置、仅有 `RTCURL`、仅有控制面、控制面加非法 `RTCURL`、控制面加合法 `RTCURL` 五种配置
- **WHEN** 查询 `SupportsRTC()` 并发送 `RequestMic`
- **THEN** 仅最后一种返回 `true` 且可签发真实 RTC 授权，其余返回 `false` 与 `MicDenied`

### Requirement: 真实麦位授权与私发接入信息

`RequestMic` MUST 按 `live_id` 与 `application_id` 构造内部 RTC 流键，分别登记 `rtc_publish`（嘉宾发布）与 `rtc_listen`（主播订阅）两枚 32 字节随机不透明票据；两枚都登记成功才发 `Granted`，`Reference` 保留原发布引用，`Access` 为仅含 `publish_url` 的紧凑 JSON，`SubscribeAccess` 为仅含 `listen_url` 的紧凑 JSON。公开消息、历史与日志 MUST NOT 包含票据或控制令牌。

#### Scenario: AC-132 真实麦位授权
- **GIVEN** 适配器已启用 RTC 且场次处于 `LIVE`，观众已获观看授权，主播在房
- **WHEN** 主播审批麦位触发 `RequestMic`，检查控制面登记、私发给申请人的 `MicUpdated.access` 与私发给主播的 `MicUpdated.subscribe_access`
- **THEN** 控制面新增 `rtc_publish` 与 `rtc_listen` 两枚不同票据，均绑定同一 RTC 流键；仅申请人收到含 `publish_url` 的紧凑 JSON 且不含 `listen_url`；仅主播收到含 `listen_url` 的紧凑 JSON 且不含 `publish_url`；`Reference` 与 `Job` 保持不变

### Requirement: 下麦与关播撤权结果

`RevokeMic` SHALL 撤销该麦位的两枚 RTC 票据并按上游实际结果回报 `Revoked` 或 `RevokeDenied`；两张票据 MUST 都被尝试，单张失败 MUST NOT 跳过另一张并 MUST 记入待重试记录。`RevokeLive` SHALL 额外撤销该场次全部活动 RTC 票据并遵循同样的全部尝试与失败重试规则。重复撤销同一麦位 MUST 在全部票据确认后幂等回报 `Revoked`，仍有待重试票据时 MUST 回报 `RevokeDenied`。上游撤销失败不得伪造 `Revoked`。

#### Scenario: AC-133 下麦与关播撤权
- **GIVEN** 麦位已获批且两枚 RTC 票据处于活动状态
- **WHEN** 观众下麦；另一次重新获批后主播关播；再注入一次上游撤销失败
- **THEN** 下麦尝试并撤销两枚票据后回报 `Revoked`；关播尝试并撤销同场次全部 RTC 票据；上游撤销失败时其余票据仍被尝试，整体回报 `RevokeDenied`，失败票据进入重试且不伪造成功

### Requirement: 控制面失败隔离

登记任一票据失败、票据随机生成失败或生成接入 JSON 失败时，适配器 MUST 清理已登记票据并回报 `MicDenied`，不得影响普通观看授权、已有麦位或正在进行的发布。

#### Scenario: AC-134 登记失败隔离
- **GIVEN** 控制接口拒绝 `rtc_listen` 票据登记
- **WHEN** 处理 `RequestMic`
- **THEN** 已登记的 `rtc_publish` 票据被撤销，适配器回报保留原 `Reference` 的 `MicDenied`，其他连接与场次状态不变

### Requirement: 全量回归与双项目联调

适配器单测、Go 全量测试、客户端 CTest 与双项目真实进程联调 MUST 通过，分别记录真实 RTP 转发、下麦与关播撤权及旧凭据失效。

#### Scenario: AC-135 双项目真实联调
- **GIVEN** Linux StreamRelay 开启 `--rtc-port` 与控制面，Windows Go 后台配置 `--media-provider=streamrelay --rtc-url`，主播客户端真实 RTMP 推流进入 `LIVE`，观众获批麦位
- **WHEN** 用申请人 `MicUpdated.access` 的 `publish_url` 运行 RTP 发送对端，用主播 `MicUpdated.subscribe_access` 的 `listen_url` 运行 RTP 接收对端；再执行观众下麦和主播关播后重放两枚旧票据
- **THEN** 订阅端逐包收到真实 RTP 转发；下麦与关播后旧发布票据与旧订阅票据重放均被 `HELLO_DENIED` 拒绝；日志与控制台不含控制令牌或票据查询参数
