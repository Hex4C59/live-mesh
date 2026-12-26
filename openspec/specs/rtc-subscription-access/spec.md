# rtc-subscription-access Specification

## Purpose

定义 LiveMesh 在单嘉宾 RTC 麦位场景下主播专属订阅凭据的签发、隔离、释放与撤权、离房重连不重放、Windows 客户端校验以及 mock 兼容与全量回归（`AC-149`–`AC-153`）。

## Requirements

### Requirement: 主播专属订阅凭据签发与隔离

`streamrelay` 适配器 SHALL 在获批麦位时按订阅者分别登记票据：为获批嘉宾登记 `rtc_publish` 票据，为主播登记独立的 `rtc_listen` 票据，两枚票据 MUST 不同、均绑定该麦位 RTC 流键且都登记成功才回报 `Granted`。适配器 MUST 通过 `MediaEvent.Access` 返回仅含 `publish_url` 的紧凑 JSON，通过 `MediaEvent.SubscribeAccess` 返回仅含 `listen_url` 的紧凑 JSON。房间 MUST 将 `Access` 只私发给申请人原进房连接，将 `SubscribeAccess` 只私发给主播连接（`MicUpdated.subscribe_access`）；公开消息、快照、历史与日志 MUST NOT 包含票据、URL 或控制令牌。

#### Scenario: AC-149 主播专属订阅票据签发与隔离

- **GIVEN** `streamrelay` 适配器启用 RTC 且场次 `LIVE`，A 主播在房，观众 B 已获观看授权并获批麦位，C 为另一在房观众
- **WHEN** 审批通过并确认麦位 `ACTIVE`，检查控制面登记、B 与 A 收到的 `MicUpdated` 以及 C、公开快照与日志
- **THEN** 控制面新增 `rtc_publish` 与 `rtc_listen` 两枚不同票据，均绑定同一麦位 RTC 流键；B 原进房连接仅收到一次 `access`，为仅含 `publish_url` 的紧凑 JSON 且不含 `listen_url`；A 连接仅收到一次 `subscribe_access`，为仅含 `listen_url` 的紧凑 JSON 且不含 `publish_url`；两值使用不同票据
- **AND** C 与其他连接收不到任何接入值；公开快照、历史、查询与日志不含票据、URL 或控制令牌

### Requirement: 订阅凭据随麦位释放与撤权

`RevokeMic` 与 `RevokeLive` SHALL 将同一麦位的嘉宾发布票据与主播订阅票据一并逐张尝试撤销；任一票据未确认时 MUST 回报 `RevokeDenied` 并进入失败重试，全部确认后才回报 `Revoked`；确认撤销后两枚旧票据的 `HELLO` MUST 均被拒绝。麦位因下麦、移除、嘉宾离房、失去观看资格或关播而结束时，房间 MUST 取消尚未投递的主播订阅接入。主播客户端 MUST 在收到麦位结束、席位清空或场次结束时停止订阅并释放本地资源（媒体侧动作由 C4.2 实现与验证，本前置变更只交付会话事件）。

#### Scenario: AC-150 主播订阅凭据随麦位释放与撤权

- **GIVEN** B 在麦且 A 已收到主播订阅凭据，控制面可撤销票据
- **WHEN** 分别执行 B 主动下麦、A 移除 B、B 断线或失去观看资格、以及 A 关播；再注入一次撤销失败后恢复控制面
- **THEN** 每种结束路径都尝试撤销 B 的发布票据与 A 的订阅票据；全部确认后两枚旧票据 `HELLO` 均返回 `HELLO_DENIED`，对应发布与订阅端点断开；未确认时回报 `RevokeDenied` 并按既有规则重试
- **AND** 结束前尚未投递给 A 的 `subscribe_access` 被取消，结束通知不含任何接入值；普通观看资格按原规则保留或结束

### Requirement: 主播离房、重连与私有接入不重放

主播离房或断线时房间 SHALL 保留已确认且在麦的嘉宾，并取消未投递的主播订阅接入；主播重新进房时 MUST 只收到席位与申请状态，不得重放 `subscribe_access`、申请人 `access` 或旧审批接入。主播离房 MUST NOT 单独撤销其订阅票据，该票据随麦位结束、关播撤销或票据 TTL 失效。

#### Scenario: AC-151 主播离房、重连与私有接入不重放

- **GIVEN** B 在麦且 A 已收到主播订阅凭据；另一次 A 离房时 `subscribe_access` 尚未投递
- **WHEN** A 离房或断线，随后重新进房；另重放旧版本与重复的 `MicUpdated`
- **THEN** A 离房时未投递的 `subscribe_access` 被取消；A 重进后只收到 B 在麦状态与可管理席位所需的申请号，不重放任何接入值；B 的发布凭据不受影响并可继续在麦；重复或旧版本通知不重复交付接入，也不产生协议错误

### Requirement: 客户端方向校验与凭据隔离

Windows 客户端会话 SHALL 解析 `MicUpdated.subscribe_access` 并在 `session::Mic` 中保留本次私发接入值：仅主播在麦位 `ACTIVE`、`status.user_id` 等于公开席位用户且场次匹配时 MUST 接受并交付一次；非主播收到非空 `subscribe_access`、主播收到非空 `access`、或主播在非 `ACTIVE`/席位不匹配时收到 `subscribe_access` MUST 按协议关联错误拒绝且不交付接入。公开视图、快照与日志 MUST NOT 包含接入值。

#### Scenario: AC-152 客户端方向校验与凭据隔离

- **GIVEN** Windows 客户端会话分别以主播 A 与观众 B 身份进房，场次 `LIVE` 且公开席位为 B
- **WHEN** 向 A 注入非空 `access`、向 B 注入非空 `subscribe_access`、向 A 注入非 `ACTIVE` 或席位用户不匹配的 `subscribe_access`；再向 A 注入合法的 `ACTIVE` `subscribe_access`、向 B 注入合法的 `ACTIVE` `access`，并重放旧版本更新
- **THEN** 非法方向、状态或席位组合抛出协议关联错误且不交付接入；合法更新分别只在对应事件中交付一次对应接入值，公开视图不含接入值；重复或旧版本更新不重复交付接入

### Requirement: mock 兼容与全量回归

`mock` 适配器 MUST 保持既有行为（不返回 `SubscribeAccess`，主播只收到状态更新）；`AC-131`–`AC-148` 的既有语义 MUST 在按新接入字段更新 `AC-132`、`AC-135` 后保持；Go 全量测试、客户端零警告构建与全量 CTest MUST 通过。

#### Scenario: AC-153 mock 兼容与全量回归

- **GIVEN** `mock` 适配器、既有 RTC 麦位场景与新增字段
- **WHEN** 运行 `go build ./...`、`go vet ./...`、`go test ./...` 与客户端 `cmake --build client/build`、`ctest --test-dir client/build --output-on-failure`
- **THEN** `mock` 麦位授权仍只向申请人私发接入、主播仅收到无接入状态更新；既有场景与新增场景全部通过，客户端零警告构建，CTest 全量通过
