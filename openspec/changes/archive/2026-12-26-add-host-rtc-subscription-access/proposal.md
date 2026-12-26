# Proposal: 主播 RTC 订阅凭据交付与隔离（C4.2 前置）

## Why

C4.2 要求主播订阅嘉宾的 RTP 流，但现行 `MicUpdated.access` 只向获批嘉宾私发含 `publish_url` 与 `listen_url` 的整份接入信息，主播没有独立的订阅凭据。路线图明确要求 C4.2 前先确定主播如何取得和释放订阅权限，不能转交嘉宾的整份接入信息；C4.4 再扩展到多席位。

本变更按「一人一票、按订阅者签发」补齐主播订阅凭据：嘉宾只拿到发布票，主播拿到自己独立的订阅票，凭据在麦位确认时私发给对应连接，随麦位结束或关播一并撤销。

## 现状（已核对）

- `server/internal/adapters/streamrelay.go`：`processRequestMic` 为同一 RTC 流键登记 `rtc_publish` 与 `rtc_listen` 两枚票据，并把 `publish_url` 与 `listen_url` 一起写入 `MediaEvent.Access`；`rtcByID` 同时保存两枚票据，`RevokeMic`/`RevokeLive` 已对两枚票据逐张撤销并进入失败重试。
- `server/internal/room/media.go`：`MediaEvent` 只有 `Reference`、`Access` 两个接入字段；`consumeMic` 要求 `e.Access != ""` 才提交授权。
- `server/internal/room/mic.go`：`notifyMic` 只把 `access` 私发给指定接收人；授权确认时向申请人发送 `access`、向主播发送空 `access` 的状态更新；`delivery`/`invalidate` 按成员与 `speaking` 用途取消未投递接入；下麦与结束路径只取消申请人的待投递接入。主播离房时已确认在麦的嘉宾保留（`AC-63`），主播重进只收到状态通知。
- `shared/protobuf/client/v1/signaling.proto`：`MicUpdated.access` 注释为「只向获批观众投递一次」。
- `client/libs/session/src/session.cpp`：`MicUpdate` 校验主播收到非空 `access` 为协议关联错误；`session::Mic` 不保存私发接入值。
- `server/internal/adapters/mock.go`：麦位授权只返回一个模拟 `Access`，不返回订阅接入。
- `server/internal/room/control.go`：所有 `MediaJob` 必须先经控制态持久化操作并赢得 `ClaimDispatch` 才能派发（M2.6b）。
- 现行规格：`streamrelay-rtc-mic` 的 `AC-132`、`AC-135`，`mic-seats` 的 `AC-12`、`AC-17`、`AC-63`。

## What Changes

1. **协议**：`MicUpdated` 新增 `string subscribe_access = 4`，保持 `access` 只面向获批申请人的语义；重新生成 Go 类型，C++ 类型随构建生成。
2. **StreamRelay 适配器**：
   - `RequestMic` 登记两枚独立票据：嘉宾的 `rtc_publish` 与主播的 `rtc_listen`，均绑定该麦位 RTC 流键；`MediaEvent.Access` 只返回 `{"publish_url":"..."}`，新增 `MediaEvent.SubscribeAccess` 返回 `{"listen_url":"..."}`。
   - `RevokeMic`/`RevokeLive` 继续逐张撤销两枚票据，失败进入既有待重试记录；`rtcByID` 结构与重试逻辑不变。
   - `mock` 适配器保持不变，不返回 `SubscribeAccess`。
3. **房间**：
   - `MediaEvent` 增加 `SubscribeAccess`；麦位确认 `ACTIVE` 时把 `Access` 只私发给申请人、把 `SubscribeAccess` 只私发给主播（`MicUpdated.subscribe_access`）。
   - 下麦、移除、离房、失去观看资格与关播等结束路径同时取消未投递的主播订阅接入；主播重进不重放任何接入值；`mock` 下主播仍只收到无接入状态更新。
4. **Windows 客户端会话**：
   - 解析 `MicUpdated.subscribe_access` 并在 `session::Mic` 中保留本次私发接入值（`access` 与 `subscribe_access`，只在私发更新时非空）。
   - 校验方向与状态：非主播收到非空 `subscribe_access`、主播收到非空 `access`、主播在非 `ACTIVE` 或公开席位用户不匹配时收到 `subscribe_access` 均按协议关联错误拒绝；合法主播订阅接入只随该条 `ACTIVE` 更新交付一次。
5. **测试与联调**：更新 `AC-132`、`AC-135`、`AC-12` 相关单测与 `rtc_it` 联调；新增 `AC-149`–`AC-153` 覆盖签发隔离、释放撤权、主播离房与不重放、客户端校验、mock 兼容与全量回归。

## 非目标

- 不实现客户端 UDP/RTP 收发、媒体桥接、订阅管理界面或音画同步（归属 C4.2/C4.3）。
- 不新增显式订阅/退订命令；主播断线重连后不自动恢复订阅凭据（沿用 M2.6a 不重放私有接入）。
- 不在主播离房时单独撤销其订阅票据：房间派发媒体动作前必须先持久化操作意图，新增独立撤销操作类型需要扩展控制态操作种类与数据库约束；本变更让主播订阅票据随麦位结束、关播撤销或票据 TTL 失效，并取消未投递凭据（见已确认事项）。
- 不实现 C4.4 多嘉宾互订或按订阅者单独撤销。
- 不改变 `mock` 适配器行为，不修改 `AC-131`、`AC-133`、`AC-134` 语义。

## 受影响能力

- 新增能力 `rtc-subscription-access`（`AC-149`–`AC-153`）。
- 修改现行规格 `streamrelay-rtc-mic`（`AC-132`、`AC-135`）与 `mic-seats`（`AC-12`）。

## 已确认事项（2026-12-26）

开发者已确认本提案、AC-149～AC-153、AC-12/132/135 修订及以下取舍。本次只交付凭据和会话信令；客户端真实收发与资源释放属于 C4.2。

1. **主播离房时的订阅票**：不单独撤票，不扩展持久化操作或数据库约束。主播离房只取消未投递接入；已发票据由麦位结束/关播的 `RevokeMic`/`RevokeLive` 撤销，最长受自签发起 15 分钟的 TTL 限制。
2. **主播重连**：沿用「不重放私有接入」，主播重进只看到席位状态，不自动拿回 `subscribe_access`；如需自动恢复，另行设计显式订阅命令。
3. **接入值形状**：嘉宾 `access` 为 `{"publish_url":"..."}`（去掉未使用的 `listen_url`），主播 `subscribe_access` 为 `{"listen_url":"..."}`；`session::Mic` 定义两个字段，私发事件至多携带其中一个，状态缓存不留接入值。
4. **字段命名**：`MicUpdated.subscribe_access = 4`（不新增独立消息类型）。

## 验收编号

- `AC-149` 主播专属订阅票据签发与隔离：适配器登记嘉宾 `rtc_publish` 与主播 `rtc_listen` 两枚不同票据；申请人只收到 `publish_url`，主播只收到 `listen_url`，其他成员、公开快照、历史与日志无接入值。
- `AC-150` 主播订阅凭据随麦位释放与撤权：下麦、移除、离房、失去观看资格与关播均撤销两枚票据并取消未投递订阅接入；撤销失败按既有规则重试且不伪造成功。
- `AC-151` 主播离房、重连与私有接入不重放：主播离房取消未投递订阅接入，重进只收到状态与申请号，不重放任何接入值；嘉宾发布凭据不受影响。
- `AC-152` 客户端方向校验与凭据隔离：客户端按身份、状态与公开席位校验 `access`/`subscribe_access`，非法组合按协议错误拒绝；合法值只在对应事件中交付一次。
- `AC-153` mock 兼容与全量回归：`mock` 行为不变，Go 与客户端全量构建测试通过；`AC-132`、`AC-135` 按新字段更新后通过。
