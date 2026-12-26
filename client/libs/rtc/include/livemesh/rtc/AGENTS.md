# AGENTS.md (`client/libs/rtc/include/livemesh/rtc/`)

声明单嘉宾 RTC 的端点、收发状态机和媒体管线。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `transport.hpp` | 文件 | 接入地址校验、独立握手/保活状态机与可取消的 UDP socket |
| `media_framing.hpp` | 文件 | H.264 AVCC 带内参数集、RTP 分包与分轨时钟 |
| `pipeline.hpp` | 文件 | 发布/订阅入口、设备选项与脱敏统计 |
