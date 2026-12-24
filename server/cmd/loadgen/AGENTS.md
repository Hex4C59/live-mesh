# AGENTS.md (`server/cmd/loadgen/`)

本目录实现 LiveMesh M4 自研 Go 压测工具，严格通过外部二进制 WebSocket + Protobuf v1 协议向网关施压，不绕过网络协议调用内部房间包。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `stats.go` | 文件 | 延迟分位统计（P50/P95/P99）、SLO 预算判定、首个失守指标识别与压测机自身资源采样 |
| `main.go` | 文件 | 外部协议 WebSocket+Protobuf 压测客户端与六类压测场景驱动入口 |
| `stats_test.go` | 文件 | 延迟分位、SLO 预算与报告格式单元测试（`AC-91`、`AC-96`） |

## 模块约束

- 仅依赖 `generated/go/client/v1`、`github.com/coder/websocket` 与 `google.golang.org/protobuf`，严禁引入 `server/internal/room` 等内部业务包。
- 压测输出严禁包含登录凭据或原始会话号。
