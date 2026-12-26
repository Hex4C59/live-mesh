# AGENTS.md (`client/libs/rtc/src/`)

实现 Windows 单嘉宾 RTC 端点与本地媒体管线。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `transport.cpp` | 文件 | 严格解析不透明接入字段、异步解析 IPv4 地址、UDP 连接、HELLO、PING 与取消处理 |
| `media_framing.cpp` | 文件 | AVCC/参数集提取、复用分包缓冲、RTP 回绕和固定 AAC 样本时钟 |
| `pipeline.cpp` | 文件 | 绑定同一 UDP socket 的采集/编码/发送和接收/解码/渲染；有界缓冲、任务取消与资源回收 |

## 模块约束

- UDP 就绪前不收发媒体，丢弃数据不重试旧票；不以超时推断撤权。
- 单工作器拥有 socket、MF 实例及播放设备；跨线程只交接池中媒体帧，不在媒体热路径逐帧记录。
