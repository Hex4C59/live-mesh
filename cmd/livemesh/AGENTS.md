# AGENTS.md (`cmd/livemesh/`)

本目录提供 LiveMesh Go 业务后台的启动入口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `main.go` | 文件 | 读取测试配置、监听回环地址、输出就绪信号与控制停机 |
| `process_test.go` | 文件 | 通过 sessiontest 标签显式验证两个产品入口的生命周期 |
| `room_test.go` | 文件 | sessiontest 驱动两个独立 Windows 客户端，核对成员变更、异常退出、重登及受控对端下的回复关联与超时 |

## 模块约束

- 两份临时凭据通过进程环境传入，运行方法见根目录 README。仅提供回环接入。
- Go 构建不依赖客户端工具链和 StreamRelay 源码。
