# AGENTS.md (`internal/gateway/`)

本机二进制 WebSocket 接入和单进程会话管理。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与职责 |
| `server.go` | 文件 | 回环监听、服务生命周期与连接回收 |
| `server_test.go` | 文件 | 监听边界与会话行为测试 |
| `lifecycle_test.go` | 文件 | 可控时钟、传输失败及脱敏断言 |
| `session.go` | 文件 | 独占登记、心跳、限时读写和归属清理 |

## 模块约束

- 只在回环网络使用测试凭据。协议解析归 internal/signaling，网关持有连接到身份的绑定。
