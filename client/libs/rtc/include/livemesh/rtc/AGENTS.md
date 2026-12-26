# AGENTS.md (`client/libs/rtc/include/livemesh/rtc/`)

声明单嘉宾 RTC 的端点、收发状态机和媒体管线。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `transport.hpp` | 文件 | 接入校验、握手保活状态机、RTP/RTCP 角色门控与可取消 UDP socket |
| `media_framing.hpp` | 文件 | H.264 带内参数集、RTP 分包、同源 SR 映射与分轨时钟 |
| `jitter_buffer.hpp` | 文件 | 单轨有界重排、缺口反馈、RR 及播放期限接口 |
| `publish_feedback.hpp` | 文件 | 原 RTP 历史、重传预算、SR/RR、PLI 合并、视频目标码率与编码预算门控接口 |
| `playout.hpp` | 文件 | PCM 所有权、设备或虚拟消费时钟、积压上限、连续播放和偏移窗口 |
| `pipeline.hpp` | 文件 | 发布/订阅入口、设备选项与分窗口脱敏统计 |
