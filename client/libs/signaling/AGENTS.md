# AGENTS.md (`client/libs/signaling/`)

独立的 Protobuf 业务信令库。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 从 [共享协议](../../../shared/protobuf/client/v1/signaling.proto)生成 C++ 类型并构建 livemesh_signaling |
| `include/` | 目录 | 信令公开头文件，详见其内部 AGENTS.md |
| `src/` | 目录 | 编解码实现，详见其内部 AGENTS.md |

## 模块约束

- 生成文件只进构建目录。禁止依赖 RTP、Go 工程或媒体服务。
