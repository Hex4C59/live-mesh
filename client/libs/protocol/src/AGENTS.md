# AGENTS.md (`client/libs/protocol/src/`)

本目录实现客户端媒体协议的字节读写、RTP 打包与组帧。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `rtp.cpp` | 文件 | RTP 头解析、序列化与大端读写辅助函数，以及微秒 PTS 到 RTP 时间戳换算 |
| `h264_rtp.cpp` | 文件 | H.264 单 NALU/FU-A 打包、复用缓冲的访问单元重组、乱序/重复/缺包处理与关键帧同步 |
| `aac_rtp.cpp` | 文件 | AAC RFC 3640 AAC-hbr 打包与解包、序号缺口计数与 SSRC 状态处理 |
