# AGENTS.md (`cmd/livemesh/`)

本目录提供 LiveMesh Go 业务后台的启动入口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.go` | 文件 | 打印骨架提示后退出，用于核对启动链路 |

## 模块约束

- 从仓库根目录运行 `go run ./cmd/livemesh`。当前没有端口监听或业务服务。
- Go 构建不依赖客户端工具链和 StreamRelay 源码。
