# client-rtc-media Specification

## Purpose

定义 Windows 客户端单嘉宾 RTC 发布与主播订阅的授权、UDP 生命周期、H.264/AAC 媒体契约和验证要求（AC-154–AC-160）。主播 RTMP 发布与观众 HTTP-FLV 播放保持独立。

## Requirements

### Requirement: 一次性私发接入与方向隔离

`--auto-rtc` SHALL 默认关闭，可独立于 `--auto-access` 启用。客户端 MUST 仅消费当前房间、LIVE 场次、对应角色与申请的一次性 ACTIVE 私发接入；嘉宾使用 `publish_url`，主播在公开席位匹配后使用 `listen_url`。公开席位、查询、快照、模拟凭据及历史消息 MUST NOT 启动 RTC。凭据与接入地址不得输出。

#### Scenario: AC-154 当前麦位、角色与授权顺序

- **GIVEN** 主播 A 与获普通观看授权的嘉宾 B 在同一个 LIVE 场次，C 为普通观众
- **WHEN** B 获批，B 的私发先于席位通知，A 的私发在匹配席位后；再输入重复、过期、模拟和无效接入
- **THEN** B 仅启动一次发布，A 仅启动一次订阅，C 不启动；非法输入无网络访问，输出无私有接入值

### Requirement: 有界 UDP 会话

每次授权 SHALL 新建一个连到指定 IPv4 对端的非阻塞 UDP socket，音视频复用它。初次 HELLO 每 500 ms 可重试，3 s 后停止；仅精确 `HELLO_OK` 进入就绪，之后每秒 PING。明确拒绝、TIMEOUT、距最后有效 PONG 达 5 s 或终止性 socket 错误 MUST 停止本次任务，不以无响应断言撤权，不以旧票重连；KEEPALIVE 不替代 PONG。RTP 发送最大 1200 B，接收最大 1500 B。

#### Scenario: AC-155 登记、保活、数据报过滤与取消

- **GIVEN** 假时钟、可控 UDP 对端、合法的同一授权以及音视频 RTP 包
- **WHEN** 依次测试握手重试、拒绝、静默、TIMEOUT、外源和超长报文；在握手中触发取消
- **THEN** 就绪前无媒体，音视频走同一个 socket，错误报文不交付媒体；终止后不再发 HELLO 或媒体，且错误不包含票据

### Requirement: 固定音频格式和完整视频访问单元

客户端 SHALL 使用 PT 96 H.264（90 kHz）与 PT 97 AAC-hbr（48 kHz），分轨 SSRC 和序号。周期 IDR MUST 携带同一访问单元的 SPS/PPS；不完整帧不得解码。AAC MUST 为 AAC-LC、48 kHz 双声道、1024 样本/帧、ASC `11 90`；校验实际编码配置，不协商或静默降级。音频时钟每个连续访问单元推进 1024，视频由微秒 PTS 换算。

#### Scenario: AC-156 端侧解包、晚加入和双轨解码

- **GIVEN** MF 合成视频与 440 Hz 测试音，独立 RTP 断言及延后加入的订阅者
- **WHEN** 发布并解码有效 RTP，同时在独立测试中注入不全的 H.264 访问单元
- **THEN** 从配置齐全的 IDR 解码，残帧不交付；连续 AAC 包 RTP 时间戳相差 1024，解出 48 kHz 双声道非静音测试音

### Requirement: RTC 工作生命周期不影响普通直播

匹配的下麦、席位失效、撤权、离房、控制断线、换场、关播或退出时 MUST 停本地任务、回收资源；不能凭恢复快照重放旧票。旧任务不能影响新授权。控制面保持既有撤权语义；不发送未约定的 UDP detach。RTC 错误和结束不得停止仍有效的 RTMP/HTTP-FLV。

#### Scenario: AC-157 终止、换代与普通观看隔离

- **GIVEN** 一次已启动或尚在握手的 RTC 任务、普通播放，以及另一次新授权
- **WHEN** 分别触发上述终止，注入迟到状态并回房
- **THEN** 当前任务停机并回收，迟到状态不启动或取消新任务，回房不恢复旧订阅，同场下麦后普通观看继续

### Requirement: 双客户端联合验收及独立回归

合成源与实机 MUST 分开验证。真实媒体联调使用两个自研 Windows 进程，通过 Go 后台和 StreamRelay；包转发或无头 PCM 指标不能替代实机显示与听音。证据须脱敏。

#### Scenario: AC-158 双 Windows 进程合成源联合验证

- **GIVEN** 回环测试库、真实 StreamRelay、主播 RTMP 开播和两个 Windows 客户端
- **WHEN** 申请、审批、下麦、再审批、关播
- **THEN** 审批后 8 s 内主播渲染帧并解出非静音 PCM，计数随后增加；下麦后两端 RTC 停止、帧池归零，嘉宾普通播放器计数继续增长；再次审批和关播正确启停。不以脚本代发或代收媒体

#### Scenario: AC-159 摄像头、麦克风和播放设备

- **GIVEN** 嘉宾使用摄像头和麦克风、主播使用耳机或扬声器并保持原有 RTMP 开播
- **WHEN** 获批后观察窗口和听音，再下麦、重新获批
- **THEN** 主播可见嘉宾动作、可闻人声；下麦释放设备，再审批可重新打开，分别留首帧、首个 PCM、帧率、丢包和可核对的延迟口径。不具备实机条件时本项未验收

#### Scenario: AC-160 独立回归与既有联调

- **GIVEN** 两仓库各自可构建，使用本次构建产物
- **WHEN** 执行 LiveMesh Go 与 Windows CTest、StreamRelay RTC 独立回归、既有 `rtc_it`
- **THEN** 客户端无编译警告，既有 C3、真实转发、撤权重试和旧票拒绝测试无回归；独立与联合证据分开记录
