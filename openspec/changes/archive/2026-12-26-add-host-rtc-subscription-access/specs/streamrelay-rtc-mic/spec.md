# Spec Delta: streamrelay-rtc-mic

## MODIFIED Requirements

### Requirement: 真实麦位授权与私发接入信息

`RequestMic` MUST 按 `live_id` 与 `application_id` 构造内部 RTC 流键，分别登记 `rtc_publish`（嘉宾发布）与 `rtc_listen`（主播订阅）两枚 32 字节随机不透明票据；两枚都登记成功才发 `Granted`，`Reference` 保留原发布引用，`Access` 为仅含 `publish_url` 的紧凑 JSON，`SubscribeAccess` 为仅含 `listen_url` 的紧凑 JSON。公开消息、历史与日志 MUST NOT 包含票据或控制令牌。

#### Scenario: AC-132 真实麦位授权
- **GIVEN** 适配器已启用 RTC 且场次处于 `LIVE`，观众已获观看授权，主播在房
- **WHEN** 主播审批麦位触发 `RequestMic`，检查控制面登记、私发给申请人的 `MicUpdated.access` 与私发给主播的 `MicUpdated.subscribe_access`
- **THEN** 控制面新增 `rtc_publish` 与 `rtc_listen` 两枚不同票据，均绑定同一 RTC 流键；仅申请人收到含 `publish_url` 的紧凑 JSON 且不含 `listen_url`；仅主播收到含 `listen_url` 的紧凑 JSON 且不含 `publish_url`；`Reference` 与 `Job` 保持不变

### Requirement: 全量回归与双项目联调

适配器单测、Go 全量测试、客户端 CTest 与双项目真实进程联调 MUST 通过，分别记录真实 RTP 转发、下麦与关播撤权及旧凭据失效。

#### Scenario: AC-135 双项目真实联调
- **GIVEN** Linux StreamRelay 开启 `--rtc-port` 与控制面，Windows Go 后台配置 `--media-provider=streamrelay --rtc-url`，主播客户端真实 RTMP 推流进入 `LIVE`，观众获批麦位
- **WHEN** 用申请人 `MicUpdated.access` 的 `publish_url` 运行 RTP 发送对端，用主播 `MicUpdated.subscribe_access` 的 `listen_url` 运行 RTP 接收对端；再执行观众下麦和主播关播后重放两枚旧票据
- **THEN** 订阅端逐包收到真实 RTP 转发；下麦与关播后旧发布票据与旧订阅票据重放均被 `HELLO_DENIED` 拒绝；日志与控制台不含控制令牌或票据查询参数
