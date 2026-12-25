# Design: 真实媒体授权与撤权（LiveMesh）

## 1. 总体方案

```text
room.Actor ── MediaJob ──► adapters.StreamRelay ── HTTP + X-Control-Token ──► StreamRelay 控制接口
     ▲                        │  │                                              │
     │                        │  ├─ 生成不透明票据、登记/撤销、轮询就绪          │
     │                        │  └─ 按 stream_key 记录本地票据表                │
     └──── MediaEvent ◄───────┴──────────────────────────────────────────────────┘
                                        ▲
                             客户端直连 StreamRelay（使用服务端下发 access）
```

- 仅 `--media-provider=streamrelay` 且控制面配置齐全时启用真实授权；`mock` 适配器完全不变。
- 适配器状态放在 `adapters.StreamRelay` 内的互斥表：`stream_key -> publishGrant`，`watchID -> watchGrant`，`liveID -> []watchGrant`。`room.Actor` 仍是业务状态的唯一所有者，适配器只维护票据与连接映射。
- 票据由 `crypto/rand` 生成 32 字节随机值并用 base64url 编码；通过 URL 查询参数 `token` 传给 StreamRelay；不写入日志、历史或公开消息。

## 2. 关键参数与流键约定

- 新增启动参数：`--media-control-url`（StreamRelay 控制接口基础地址，如 `http://127.0.0.1:1985`）、`--media-control-token`（控制接口令牌）；支持 `LIVEMESH_MEDIA_CONTROL_URL` 与 `LIVEMESH_MEDIA_CONTROL_TOKEN` 环境变量。
- 仅 `--media-provider=streamrelay` 时校验这两个参数；缺失时启动报错非零退出。`publish_base` 与 `play_base` 继续作为主机与应用路径来源。
- 流键由适配器按 StreamRelay 的规范化字符串 `<vhost>/<app>/<stream>` 构造：RTMP `<publish_base>/<live_id>` 对应 `__defaultVhost__/live/<live_id>`，HTTP `<play_base>/<live_id>.flv` 同理；控制接口登记、撤销与查询均使用该字符串。

## 3. 发布与就绪时序

1. `Publish`：生成 `publish` 票据与 `expires_at_ms`（建议 15 分钟），调用 `POST /control/v1/grants` 登记到流键；成功则私发 `Granted{Access: <publish_url>?token=...}`，并启动后台轮询 `GET /control/v1/streams?stream_key=...`。
2. 轮询间隔 500 ms，直到 `ready=true` 发 `Ready{Reference}`，或超时（与开播操作期限一致，5 秒）发 `PublishDenied`；若查询期间发现 `publishing=false` 且已有过发布，或控制接口明确返回票据失效，立即发 `PublishDenied`。
3. 只有 `Ready` 能使 `PREPARING → LIVE`；`PublishDenied` 使场次 `ENDED`。`Granted` 本身不推进场次。
4. 后续到达的迟到 `Ready` 由 actor 现有的 `op.job != e.Job` 与相位检查丢弃；适配器在发出终态事件后停止该任务的轮询。

## 4. 观看授权与换发

1. `RequestWatch` / `RenewWatch`：生成 `watch` 票据，登记到对应流键，`lifetime` 为 10 分钟；私发 `Granted{Access: <play_url>?token=...}`。
2. `RenewWatch` 带新 `Generation`：先登记新票据再发 `Granted`，随后撤销同 `(live_id, watch_id)` 的旧票据；旧客户端连接被 StreamRelay 主动关闭，新代次使用新票据。
3. 断线 10 秒可恢复窗口沿用 actor 现有逻辑；换发时 actor 已经生成新 `Generation` 与新 `OperationID`，无需修改 `signaling.proto`。

## 5. 撤权

- `RevokeLive`：撤销该 `live_id` 的 `publish` 票据与该场次下全部 `watch` 票据，清理本地表。若撤销接口全部成功发 `Revoked`；任一撤销请求失败（含上游不可达、超时）发 `RevokeDenied`，actor 据此记录 `REVOKE_DENIED`，不伪造撤权成功。
- `RevokeWatch`：撤销该 `WatchID` 对应的票据，成功发 `Revoked`，失败发 `RevokeDenied`；重复撤销时上游返回 `closed=0` 仍视为成功。
- `RevokeMic` 仍回 `MicDenied`（StreamRelay 无 RTC/麦位能力）。

## 6. 客户端改造

- `session::Event` 增加 `access` 字段，或 `Kind::Access` 事件携带发布 access，同时 `Watch` 结构增加 `access`；两者仅在私发授权时出现，不进入快照、历史与公开输出。
- `MediaControlBridge` 新增 `use_access_urls`（对应客户端命令行 `--auto-access`）：开启时严格使用 `Event.access`（`PublishAccess`）与 `Watch.access`（`WatchChanged`）作为目标 URL，无下发 access 不启流；未开启时保留 `--auto-publish-base`/`--auto-play-base` 派生（兼容显式模拟测试配置）。
- `streaming_cli.cpp` 的 `PUBLISH_STARTED` / `PLAY_STARTED` 只输出脱敏 URL（scheme、host、port、path，去掉查询参数）；错误日志与统计不输出 token；`console.cpp` 不再输出 `MOCK_ACCESS_GRANTED`，改为只显示授权已获准。
- HTTP-FLV 播放器解析状态码，收到 `401`/`403` 时停止退避重连并回调上层，避免用已撤销票据无限重连；网络抖动与 5xx 仍按既有退避策略重连。

## 7. 失败、并发与边界

- 控制接口请求使用带超时的 `net/http.Client`；所有错误只影响当前 `MediaJob`，不崩溃、不阻塞 actor 的事件循环。
- 适配器在 `ctx` 取消时停止轮询与 HTTP 请求，事件投递响应取消，停机不等待剩余结果。
- 重复 `Publish`、`Ready` 乱序、`Revoke` 迟到由 actor 现有相关性检查处理；适配器额外校验 `Reference` 与票据代次，旧票据撤销不会误关新代次连接。
- 上游重启后票据全部失效；适配器下次撤权或轮询会收到失败，按 `RevokeDenied`/`PublishDenied` 上报，不自动恢复旧场次。
- 模拟适配器与既有单测继续使用内存测试值，不得以模拟结果证明真实授权。

## 8. 替代方案与代价

- **由 LiveMesh 自签 HMAC 票据让 StreamRelay 离线校验**：省去登记请求，但 WSL 环境无 OpenSSL 开发库，需要自实现密码原语，且撤销仍需本地黑名单与连接表。放弃。
- **只改客户端自动拼接带 token 的 URL，不改会话层**：会绕过服务端私发 access 的权限边界，违背 `ARCHITECTURE.md`。放弃。
- **让 StreamRelay 主动回调 LiveMesh 通知就绪与断流**：需要反向网络与鉴权，超出本变更。就绪采用轮询，代价是最多 500 ms 的就绪确认延迟。

## 9. 验证方法

- Go 单测/进程测试：适配器票据登记、就绪轮询、超时、拒绝、撤权与错误隔离，使用本地可控 HTTP 桩；不把桩测试计入真实联调。
- 客户端单测：会话层 access 透传、媒体桥优先使用下发 URL、脱敏输出、403 停止重连、既有 C1×C3 模拟回归。
- 双项目真实联调：Go 后台 `--media-provider=streamrelay` + WSL StreamRelay 鉴权模式 + Windows 客户端，按 `AC-130` 实际完成发布、观看、关播撤权与凭据脱敏留证。
