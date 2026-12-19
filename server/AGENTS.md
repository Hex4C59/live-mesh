# AGENTS.md (`server/`)

本目录包含 LiveMesh Go 业务后台的启动入口、内部实现和进程测试。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `mic_test.go` | 文件 | sessiontest 验证本机麦位流程、可见范围、故障与联合演示 |
| `watch_test.go` | 文件 | sessiontest 验证双客户端观看、断线换发、撤权、故障模式和地址规则 |
| `AGENTS.md` | 文件 | 目录索引与后台约束 |
| [`internal/`](internal/AGENTS.md) | 目录 | 会话、信令、房间与模拟媒体适配器，详见其内部 AGENTS.md |
| `main.go` | 文件 | 选择进程内媒体及 RTC 模拟模式和模拟地址规则、读取测试配置、监听回环地址、输出就绪信号与控制停机 |
| `process_test.go` | 文件 | 通过 sessiontest 标签显式验证可选身份配置、两个产品入口的生命周期、日志脱敏与停机计数 |
| `room_test.go` | 文件 | sessiontest 驱动两个独立 Windows 客户端，核对成员变更、异常退出、重登及受控对端下的回复关联与超时 |
| [`live_test.go`](live_test.go) | 文件 | sessiontest 验证双客户端开关播、跨场次隔离、断线重入、脱敏及受控对端下的错误与超时 |

## 模块约束

- 使用仓库根目录的 Go 模块。从根目录执行 `go build -o ./out/livemesh.exe ./server`。
- 入口只负责装配和生命周期管理。业务实现放在本目录的 `internal/` 下，仅供 `server/` 内的 Go 包使用。
- A、B 必需、C 可选的临时凭据通过进程环境传入，运行方法见根目录 README。仅提供回环接入。
- Go 构建不依赖客户端工具链和 StreamRelay 源码。
