# AGENTS.md (`client/libs/protocol/include/livemesh/protocol/`)

本目录定义端侧 RTP 包头、H.264/AAC RTP 负载格式、精简 RTCP 及 RTP 时钟换算接口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `rtp.hpp` | 文件 | RTP 头、扩展、状态类型、解析/序列化（含非分配式写入）、MTU 常量与微秒 PTS 到 RTP 时间戳换算 |
| `rtcp.hpp` | 文件 | 单包 SR/RR/NACK/PLI 类型、严格解析、调用方缓冲写入及有界 NACK 展开 |
| `h264_rtp.hpp` | 文件 | H.264 打包器/解包器、可复用的包/NALU 输出槽位、访问单元、接收统计与 PT 96/MTU 常量（RFC 6184 单 NALU/FU-A） |
| `aac_rtp.hpp` | 文件 | AAC 打包器/解包器、访问单元结构、接收统计与 PT 97/时钟/1024 样本常量（RFC 3640 AAC-hbr） |
