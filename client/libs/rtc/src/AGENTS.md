# AGENTS.md (`client/libs/rtc/src/`)

实现 Windows 单嘉宾 RTC 端点与本地媒体管线。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `transport.cpp` | 文件 | 接入字段校验、异步 IPv4 解析、UDP 连接、HELLO/PING、RTP/RTCP 分流与取消 |
| `media_framing.cpp` | 文件 | AVCC/参数集提取、复用分包缓冲、RTP 回绕、SR 同步与 AAC 样本时钟 |
| `publish_feedback.cpp` | 文件 | 每轨发送报告、原包重传缓存与预算、PLI 合并、有效 RR、码率迟滞与降速后的视频编码预算 |
| `jitter_buffer.cpp` | 文件 | 分轨扩展序号、重排/去重、适应性播放期限、合并 NACK 和 RR |
| `playout.cpp` | 文件 | 短写续写、补静音、消费时钟与 PCM 积压上限、真实连续播放区间及呈现偏移直方图 |
| `pipeline.cpp` | 文件 | 单 socket 工作器：采集编码、反馈与补发、缓冲解码、非阻塞同步呈现、任务取消和池回收 |
| `pipeline_steps.hpp` | 文件 | 工作器和管线快测共用的发送确认、视频输入门控、分轨出队与非阻塞呈现；不公开为库 API |

## 模块约束

- UDP 就绪前不收发媒体，丢弃数据不重试旧票；不以超时推断撤权。
- 单工作器拥有 socket、MF 实例及播放设备；跨线程只交接池中媒体帧，不在媒体热路径逐帧记录。
