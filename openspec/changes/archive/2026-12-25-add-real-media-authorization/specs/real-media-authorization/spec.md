# Spec Delta: real-media-authorization

## Purpose

定义 LiveMesh 对接 StreamRelay 访问控制时的真实发布与观看授权、基于上游真实媒体状态的就绪确认、按上游实际执行结果回报的单观众与整场撤权、客户端服务端下发接入信息透传与凭据脱敏行为（`AC-119`–`AC-130`）。

## ADDED Requirements

### Requirement: 基于上游票据的真实发布授权

当 `--media-provider=streamrelay` 且控制面配置齐全时，适配器 SHALL 为每次 `Publish` 生成不透明 `publish` 票据并向 StreamRelay 登记，私发带票据的 RTMP URL；发出接入信息时 MUST NOT 推进场次到 `LIVE`，只有上游确认真实就绪后才发 `Ready`。

#### Scenario: AC-119 真实发布授权私发且不伪造就绪

- **GIVEN** Go 后台接入开启鉴权的 StreamRelay，主播已获准开播，房间另有观众
- **WHEN** 后台处理 `Publish`，检查两条 WebSocket 连接收到的全部消息
- **THEN** 仅发起开播的原主播收到一次 `PublishAccess`，其 `access` 为带 `publish` 票据的 RTMP URL；观众与公开快照不含该值
- **AND** 在 StreamRelay 确认真实推流就绪前，场次保持 `PREPARING`，不发送 `Ready`

#### Scenario: AC-120 真实就绪后才进入 LIVE

- **GIVEN** 主播已收到 `PublishAccess` 但尚未推送媒体，StreamRelay 的 `ready=false`
- **WHEN** 客户端使用下发地址推流并发送视频配置与 IDR，使 StreamRelay 的 `ready=true`
- **THEN** 适配器轮询到就绪并向 actor 发 `Ready`，场次进入 `LIVE`，观众开始收到观看授权
- **AND** 轮询时间与真实媒体到达时间一致，不因推流连接建立而提前就绪

#### Scenario: AC-121 发布拒绝、超时与迟到状态隔离

- **GIVEN** 主播已收到 `PublishAccess`
- **WHEN** 分别让 StreamRelay 一直无真实推流直至操作超时、票据登记失败、以及终态后收到迟到的 `Ready` 或 `PublishDenied`
- **THEN** 前两种分别发 `PublishDenied` 并使场次为 `ENDED`，开播操作返回失败；迟到事件不改变已结束或新场次状态

### Requirement: 真实观看授权与换发

适配器 SHALL 为每个 `RequestWatch` / `RenewWatch` 生成并登记 `watch` 票据，私发带票据的 HTTP-FLV URL；换发时先发新票据再撤销旧票据，且旧票据撤销 MUST NOT 影响其他观众。

#### Scenario: AC-122 真实观看授权私发

- **GIVEN** 场次已进入 `LIVE`，观众已在房
- **WHEN** 后台处理 `RequestWatch` 并检查两条连接与历史记录
- **THEN** 仅该观众收到一次 `WatchChanged.access`，其值为带 `watch` 票据的 HTTP-FLV URL；公开名单、`WatchStatus` 查询和历史均不含 `access`

#### Scenario: AC-123 断线恢复窗口内换发并撤销旧票据

- **GIVEN** 观众已持有票据 T1 并正在观看，随后断开 WebSocket 但仍在 10 秒可恢复窗口内
- **WHEN** 观众重新进房触发 `RenewWatch`，随后 T1 尝试继续播放，另一观众持 T2 正常观看
- **THEN** 观众收到带新票据 T2' 的新代次 `WatchChanged.access`，T1 被 StreamRelay 撤销且连接关闭；另一观众不受影响

### Requirement: 按真实上游结果撤权

适配器 SHALL 在 `RevokeLive` 时撤销该场次发布票据与全部观看票据，在 `RevokeWatch` 时撤销指定观看票据，并按 StreamRelay 的实际撤销结果返回 `Revoked` 或 `RevokeDenied`。

#### Scenario: AC-124 关播撤销整场授权与连接

- **GIVEN** 主播以票据 Tpub 推流，两名观众分别以 T1、T2 观看同一场次
- **WHEN** 主播执行关播，后台派发单个 `RevokeLive`
- **THEN** 适配器撤销 Tpub、T1、T2，StreamRelay 关闭发布与全部观看连接，订阅者收到流结束；后台收到 `Revoked`，关播操作成功
- **AND** 关闭后旧票据无法重新发布或播放，新场次重新授权不受影响

#### Scenario: AC-125 单观众撤权与幂等

- **GIVEN** 两名观众分别持有 T1、T2 正在观看
- **WHEN** 后台因观众离房或撤权派发 `RevokeWatch`，随后对同一票据重复撤权
- **THEN** T1 的连接被关闭且不能继续播放，T2 持续收流；重复撤权仍得到 `Revoked`

#### Scenario: AC-128 上游不可用时不伪造结果

- **GIVEN** 后台已配置 StreamRelay 控制面
- **WHEN** StreamRelay 控制接口不可达、超时或返回错误，分别发生在发布登记、观看登记、就绪轮询和撤权阶段
- **THEN** 对应阶段分别发 `PublishDenied`、`WatchDenied` 或 `RevokeDenied`，关闭未完成的轮询；不发送 `Ready` 或 `Revoked`，不输出票据值

### Requirement: 客户端使用服务端下发的接入信息并脱敏

Windows 客户端 SHALL 将服务端私发的 `PublishAccess.access` 与 `WatchChanged.access` 透传给媒体桥并直接用作目标 URL；真实模式下 MUST NOT 自行派生地址，终端输出与日志 MUST NOT 包含任何票据或 `access` 原文。HTTP-FLV 播放器收到 `401`/`403` 时 MUST 停止退避重连，交由控制面重新授权。

#### Scenario: AC-126 会话层透传 access、媒体桥使用下发 URL 且脱敏

- **GIVEN** Windows 客户端以真实媒体授权模式运行
- **WHEN** 主播收到 `PublishAccess`、观众收到带 `access` 的 `WatchChanged`，随后启动推流与拉流
- **THEN** 媒体桥使用服务端下发的完整 URL 启停推流与拉流；`PUBLISH_STARTED` / `PLAY_STARTED` 及所有日志只输出脱敏地址（去除查询参数），不输出 token 或 `MOCK_ACCESS_GRANTED`

#### Scenario: AC-127 收到 401/403 停止自动重连

- **GIVEN** 观众已启动 HTTP-FLV 拉流，随后票据被撤销
- **WHEN** StreamRelay 返回 `401` 或 `403`
- **THEN** 播放器停止退避重连并报告认证失败；控制面重新授权后才启动新代次拉流

### Requirement: 回归与双项目真实联调

变更 SHALL 保持 `mock` 适配器与既有 C1–C3 模拟规格不变，并通过 Go 与客户端全量回归；真实授权能力须由双项目实际互通单独留证，模拟结果不得计入真实联调。

#### Scenario: AC-129 全量回归与模拟隔离

- **GIVEN** 完成 Go 与 Windows 客户端构建环境
- **WHEN** 执行 `go build ./...`、`go test ./...`、`cmake --build client/build` 与 `ctest --test-dir client/build --output-on-failure`
- **THEN** 全部通过；`--media-provider=mock` 的既有模拟授权、就绪与撤权行为不变

#### Scenario: AC-130 双项目真实授权联调实测

- **GIVEN** Go `live-mesh server` 以 `--media-provider=streamrelay` 运行，WSL StreamRelay 以鉴权模式运行，Windows 客户端以真实模式运行
- **WHEN** 主播开播、观众获准观看、主播关播，随后旧票据尝试重连
- **THEN** 仅真实推流就绪后进入 `LIVE`，观众按服务端下发 URL 正常收流；关播后发布与观看连接全部断开，旧票据重连被拒；联调记录包含双方版本、实际覆盖操作与脱敏证据
