# Proposal

## Why

[M0](../../../specs/signaling/spec.md) 验证了临时文件中的进房消息，两个产品入口依然启动后退出。[M1.1](../../../../ROADMAP.md#m1-业务闭环) 要让 Windows 客户端连接本机 Go 后台，在没有房间和媒体服务时也能建立并释放可验证的用户会话。

## What Changes

- **首个演示**　在本机启动 Go 进程，用 Windows 控制台客户端以预置测试身份连接。客户端看到连接结果和心跳往返，退出后服务端在线计数恢复。两个不同身份可以同时在线。
- **已确定**　2026-12-19 开发者选择同一身份只保留一条活跃会话。拒绝新连接，不踢掉原会话。旧会话断开或超时释放后可以重新登录。
- **拟议行为**　每条二进制消息承载一个 v1 信封。新增会话建立、业务心跳和错误消息，限制消息大小、认证等待和空闲时间。提供断开原因和脱敏的连接统计。
- **范围外**　房间和成员留到 M1.2。暂不提供生产账号、公网监听、跨进程会话存储、自动恢复、图形界面和真实媒体。未认证的进房请求只验证拒绝。
- **已验收**　2026-12-19 开发者集中确认[验收场景](specs/websocket-session/spec.md)、[设计与默认值](design.md)和[测试计划](tasks.md)，并在[技术验证](tasks.md#验证记录)通过后验收。现行约定见[正式规格](../../../specs/websocket-session/spec.md)。

## Capabilities

### New Capabilities

- `websocket-session`: 本机客户端和 Go 服务端的会话建立、独占登录、存活检查、错误响应与资源回收。

### Modified Capabilities

## Impact

- 计划修改 `cmd/livemesh` 和 `client/src` 入口，扩展共享协议、生成物、双端信令库、传输层、构建依赖与测试。现有 `signaling` 的 6 项离线要求原样保留，进房消息仍须有房间号。
- 拟在 Go 网关引入 `github.com/coder/websocket`，Windows 端使用系统 WinHTTP。两端继续独立构建，另用显式的双进程测试验收。无需 StreamRelay、Redis、数据库或外部账号服务。
