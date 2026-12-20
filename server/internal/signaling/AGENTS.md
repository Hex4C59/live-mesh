# AGENTS.md (`server/internal/signaling/`)

业务信令的 Go 接收边界、会话消息校验及离线互通验证。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `contract_test.go` | 文件 | 独立核对 v1 字段、分支和包名 |
| `codec.go` | 文件 | 校验请求方向与信封，接收会话、房间资料查询、进退房、场次、观看查询与麦位命令 |
| `codec_test.go` | 文件 | 独立 Go 解码测试 |
| `interop_test.go` | 文件 | 仅在 interop 标签下与 C++ 交换实际样例并核对结果 |

## 模块约束

- 不在此维护会话或房间状态。
