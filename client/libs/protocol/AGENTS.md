# AGENTS.md (`client/libs/protocol/`)

`livemesh_protocol` 静态库为客户端与单元测试提供 RTP 头部与精简 RTCP 解析和序列化、微秒 PTS 到 RTP 时间戳换算，以及 H.264（RFC 6184 单 NALU/FU-A）与 AAC（RFC 3640 AAC-hbr）的 RTP 分包与组帧。不作为跨项目链接依赖。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 定义 `livemesh_protocol` 目标、公开 include 路径与 C++20 要求 |
| `include/` | 目录 | RTP 与 RTCP 公开头文件（头格式、H.264/AAC 负载与收发报告/反馈），详见其内部 AGENTS.md |
| `src/` | 目录 | RTP/RTCP 字节读写、H.264 与 AAC 负载实现及私有辅助函数，详见其内部 AGENTS.md |

## 模块约束

- **命名空间**：一律使用 `livemesh::protocol`，与头文件路径 `livemesh/protocol/` 对齐。
- **不持有的东西**：本层只处理协议格式，不涉及 socket、线程、内存池或业务状态。保持纯函数与纯数据结构，便于单元测试。
- **零内部依赖** `livemesh_protocol` 不得链接房间业务库、`src/` 下任何目标或第三方媒体库。
- **载荷不拷贝**：`RtpHeader` 只描述头部字段，不含 RTP 载荷；载荷由调用方用 `std::span` 切片处理。打包/组帧实例由调用方持有并复用输出缓冲，不打开 socket 或线程。
- **字节序**：RTP/RTCP 多字节字段一律按网络字节序（大端）读写，不得直接 `reinterpret_cast` 到结构体。
- **RTCP 子集**：只处理单数据报中的 SR、RR、Generic NACK 和 PLI，包结构及展开使用固定容量存储，序列化写入调用方缓冲。方向、源匹配、时钟和反馈调度由调用方负责。
- **测试** RTP 头部改动同步更新 `client/tests/rtp_test.cpp`，负载格式改动同步更新 `client/tests/rtp_media_test.cpp`，并确保解析与序列化的往返一致性；RTCP 使用 `client/tests/rtcp_test.cpp` 的独立字节样本和边界验证。
