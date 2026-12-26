# AGENTS.md (`client/libs/`)

客户端程序与单元测试共享的静态库目录。以下路径相对于 `client/`。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 声明本目录下参与构建的库子目录 |
| `protocol/` | 目录 | `livemesh_protocol` 负责 RTP 与精简 RTCP 解析和序列化、时钟换算及 H.264/AAC RTP 分包与组帧，详见其内部 AGENTS.md |
| `signaling/` | 目录 | `livemesh_signaling` 负责 Protobuf 业务信令，详见其内部 AGENTS.md |
| `session/` | 目录 | `livemesh_session` 负责 Windows 端会话与网络收发，详见其内部 AGENTS.md |
| `media/` | 目录 | `livemesh_media` 负责 C2 本机音视频采集、帧池/无锁队列、内置模拟源、Media Foundation/WASAPI 与 Win32 预览渲染，详见其内部 AGENTS.md |
| `streaming/` | 目录 | `livemesh_streaming` 负责 C3 FLV/AMF0 封解包、Media Foundation H.264/AAC 编解码、Winsock2 RTMP 推流、HTTP-FLV 拉流与音频主时钟 A/V 同步，详见其内部 AGENTS.md |
| [`rtc/`](rtc/AGENTS.md) | 目录 | `livemesh_rtc` 负责单嘉宾 UDP 接入、H.264/AAC RTP、RTCP 反馈与补发、重排、调码和同步播放 |

## 模块约束

- **前缀一致** 客户端手写库使用 `livemesh::<模块>` 命名空间、`livemesh/<模块>/` 公开头文件路径和 `livemesh_<模块>` 构建目标。生成类型遵循协议包名。
- **按职责命名** 新增库时用具体协议或业务职责命名。`protocol/` 只处理 RTP 和精简 RTCP，`signaling/` 只处理业务信令，两库互不依赖。
- **后续改名** 若将 `protocol/` 改为 `rtp/`，单独安排重构，一次迁移目录、命名空间、CMake 目标、头文件引用、调用方、测试和文档，不保留兼容别名。
- **无 `main()`**：本目录下的目标一律是 `add_library(... STATIC)`，不得添加可执行文件。
- **依赖方向**：库之间只能单向依赖。`livemesh_protocol` 是最底层，不得反向依赖任何上层库或 `src/`。
- **私有头文件放 `src/`**：`include/` 是对外契约，`src/` 下的头文件外部物理上 include 不到。
- **新增库时**：必须在 `libs/CMakeLists.txt` 加 `add_subdirectory`，创建该库的 `AGENTS.md`，并更新本文件与根目录 `AGENTS.md`。
