# AGENTS.md (`client/libs/rtc/`)

`livemesh_rtc` 编排 Windows 客户端单嘉宾 RTP 发布与订阅，作为外部 RTC 服务的端点，不实现媒体转发。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 静态库目标、公开头文件路径与依赖 |
| [`include/`](include/AGENTS.md) | 目录 | RTC 公开接口 |
| [`src/`](src/AGENTS.md) | 目录 | UDP、时钟、媒体收发与资源生命周期 |

## 模块约束

- 只依赖协议、端侧媒体、编解码和系统库，不依赖业务会话或 Protobuf。应用桥选择角色和本地任务代次。
- 每次独立授权只有一个 UDP socket，不用旧票重连，不在日常输出中写地址、票据或媒体内容。
- 仅供已授权的本地实验；现有上游协议无加密、抖动缓冲、音画同步、RTCP 或混音。
