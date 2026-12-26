# AGENTS.md (`server/internal/processtest/`)

黑盒进程验收测试的共享夹具：启动真实 `livemesh.exe` 与 `live_mesh_client.exe`、驱动控制台客户端、构造 WebSocket 对端与隔离的 PostgreSQL/Redis 环境。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `harness.go` | 文件 | 导出 `Console` / `StartConsole`（控制台客户端驱动，可传入合成源及自动媒体参数）、`StartServer` 系列（真实服务进程）、`Send` / `PeerServer` / `RunPeer`（受控 WS 对端）、`Maintenance` / `InitProfile` / `ChildEnv`（离线维护命令）、`ExpectGrant` / `StartWatching` / `StartMic` / `ApplyMic` / `ApproveMic` / `StopFirst`（业务步骤辅助）、`ProxyRecovery` / `Bridge`（断线代理）等 |

## 模块约束

- build tag 为 `sessiontest || cachetest || dbtest || rtc_it`，仅被 `server/acceptance/` 下的测试包通过 dot-import 使用；生产代码不得导入。
- 夹具只通过真实进程和公开协议工作，不导入房间、网关等内部真值；凭据与令牌不得出现在日志或错误输出中。
- 新增跨包共享的辅助函数放这里并导出；只在一个测试包内使用的辅助函数留在该测试包中，不提前上提。
- 依赖的环境变量：`LIVEMESH_SERVER`、`LIVEMESH_CLIENT`、`LIVEMESH_TEST_DATABASE_URL`、`LIVEMESH_TEST_REDIS_URL`；缺失时显式失败。
