# AGENTS.md (`libs/protocol/`)

`cm_protocol` 静态库：客户端与服务端共享的协议层契约，当前包含 RTP 头部解析与序列化。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 定义 `cm_protocol` 目标、公开 include 路径与 C++20 要求 |
| `include/cm/protocol/rtp.hpp` | 文件 | `RtpHeader` / `RtpHeaderExtension` / `RtpStatus`、`parse_rtp_header`、`serialize_rtp_header` |
| `src/rtp.cpp` | 文件 | RTP 头解析与序列化的实现，含大端读写辅助函数 |

## 模块约束

- **命名空间**：一律使用 `cm::protocol`，与头文件路径 `cm/protocol/` 对齐。
- **不持有的东西**：本层只处理协议格式，不涉及 socket、线程、内存池或业务状态。保持纯函数与纯数据结构，便于单元测试。
- **零内部依赖**：`cm_protocol` 不得链接 `cm_room`、`src/` 下任何目标或第三方媒体库。
- **载荷不拷贝**：`RtpHeader` 只描述头部字段，不含 RTP 载荷；载荷由调用方用 `std::span` 切片处理。
- **字节序**：RTP 多字节字段一律按网络字节序（大端）读写，不得直接 `reinterpret_cast` 到结构体。
- **测试**：改动必须同步更新 `tests/rtp_test.cpp`，并确保解析与序列化的往返一致性。
