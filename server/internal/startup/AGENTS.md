# AGENTS.md (`server/internal/startup/`)

后台进程的启动参数解析、依赖装配、媒体适配器选择与生命周期管理。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `startup.go` | 文件 | `Run(args []string) (int, error)`：解析命令行参数，读取房间资料，装配缓存、榜单、控制存储、网关与可观测性，输出 `READY` 并处理停机 |
| `media_factory.go` | 文件 | `SelectMediaAdapter`：按 `--media-provider` 装配 `adapters.Mock` 或 `adapters.StreamRelay`（含 `--publish-base` / `--play-base` / `--media-control-url` / `--media-control-token` / `--rtc-url` 校验与环境变量回退） |
| `media_factory_test.go` | 文件 | 验证适配器选择、非法基础地址、控制参数缺一、RTC URL 能力与未知提供方拒绝（`AC-118`、`AC-131`） |

## 模块约束

- 只负责装配和生命周期；业务规则留在 `internal/room`、`internal/gateway` 等模块。
- 启动失败返回可打印的错误（含 `START_FAILED` 前缀）与退出码，不调用 `os.Exit`，便于测试与 `server/main.go` 统一分发。
