# AGENTS.md (`client/tests/`)

单元测试源码目录，产出 `unit_tests` 可执行文件，由 CTest 通过 GoogleTest 发现用例。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `mic_test.cpp` | 文件 | 麦位命令关联、快照、嘉宾发布与主播订阅方向、席位关联、单次交付、权限和超时测试 |
| `watch_test.cpp` | 文件 | 验证观看私发、换发、查询、错配与过期消息处理 |
| `test_main.cpp` | 文件 | 构建骨架冒烟测试，验证 GTest 链接与用例发现链路可用 |
| `rtp_test.cpp` | 文件 | `livemesh_protocol` 的 RTP 头解析与序列化测试，含往返一致性与截断路径 |
| `rtp_media_test.cpp` | 文件 | `livemesh_protocol` 的时钟换算、H.264 单 NALU/FU-A 打包与组帧、AAC RFC 3640 负载及乱序/重复/缺包/序号回绕测试（AC-142～AC-147） |
| `signaling_test.cpp` | 文件 | 业务信令的字段契约、查询、弹幕、点赞、双榜与麦位载荷和单元测试 |
| `session_test.cpp` | 文件 | 认证、重连次数和时限、心跳与往返计时、资料查询、响应关联和超时测试 |
| `room_test.cpp` | 文件 | 断线恢复、补发校验、快照修复、房间请求、成员快照、心跳交错、迟到消息和操作超时 |
| `signaling_interop.cpp` | 文件 | Go 互通测试单独调用的二进制样例辅助程序，独立目标 `signaling_interop` |
| [`live_test.cpp`](live_test.cpp) | 文件 | 场次回执、成员与心跳交错、重复推送、私有接入、非法消息及超时验证 |
| [`interaction_test.cpp`](interaction_test.cpp) | 文件 | 弹幕与点赞的事件号、独立回执、并发等待、批次过滤与总数校正，保护状态、重试提示、双榜命令和热度窗口、并发超时与关联失效 |
| `media_test.cpp` | 文件 | C2 本地预览、帧池并发、Win32 帧所有权与呈现计数、摄像头尺寸和 WASAPI 参数校验；不使用真实采集设备 |
| `streaming_test.cpp` | 文件 | C3 FLV/RTMP/HTTP-FLV 回环、401/403 停止重连（AC-127）、TTFF 计时；共享 MF 编解码（AC-106）与 RTC 后续 IDR、实际 AAC 配置、浮点 PCM 和帧池交接（AC-156）测试 |
| `media_bridge_test.cpp` | 文件 | C1 × C3 `MediaControlBridge` 单测：开播/关播、授权/撤权、代次隔离、断线快照对账、下发 access URL 模式与 URL 脱敏（AC-113～AC-116、AC-126） |
| `rtc_media_bridge_test.cpp` | 文件 | RTC 私发方向、授权顺序、拒绝旧事件与匹配结束（AC-154、AC-157） |
| `rtc_task_controller_test.cpp` | 文件 | 受控工作器的取消、清理顺序与旧任务代次隔离（AC-157） |
| `rtcp_test.cpp` | 文件 | 四类 RTCP 独立样本、序列化、严格边界及 NACK 展开（AC-161） |
| `rtc_transport_test.cpp` | 文件 | 假时钟 UDP 握手/保活、接入格式、单 socket 角色门控与取消（AC-155、161） |
| `rtc_media_test.cpp` | 文件 | IDR 参数集、双轨相位、SR 校正和回绕（AC-156、164） |
| `rtc_jitter_buffer_test.cpp` | 文件 | 跨帧重排、回绕、缺口、超期、NACK、RR 和水位（AC-161、162） |
| `rtc_publish_feedback_test.cpp` | 文件 | 缓存、补发、PLI、SR/RR、反馈时效与视频调码（AC-161、163、165） |
| `rtc_playout_test.cpp` | 文件 | 设备部分写、虚拟播放、补静音、偏移与连续播放窗口（AC-164、166） |
| `rtc_pipeline_sim_test.cpp` | 文件 | 假时钟与有界链路驱动 RTC 生产调度，验证限带实发与释放、缓冲回落、实际呈现和资源释放（AC-164、165） |

## 模块约束

- 业务测试使用可注入的媒体适配器，禁止启动本地 SFU。真实媒体联调单独记录，不扩展历史转发测试。
- **测试先行**：涉及状态机、协议解析、媒体并发等可自动验证的行为，必须先写失败测试并确认红灯，再写实现。
- **按模块拆分**：新增模块测试时使用独立文件名（如 `room_lifecycle_test.cpp`），不得把所有用例堆进 `test_main.cpp`。
- **不得依赖具体机器**：测试中涉及时间、ID、网络的输入必须可注入（假时钟、确定性生成器），禁止依赖真实时钟或系统状态造成不稳定用例。
- **新增单元测试时** 在 `client/CMakeLists.txt` 中加入 `unit_tests` 目标，并同步更新本文件。
