# Proposal: C1 × C3 控制面与单路媒体面联动

## 背景与目标

`live-mesh` 的 C1 会话层（`livemesh_session`）已经具备认证、进房、开播/关播、观看授权/撤权与断线恢复能力；C3 流媒体层（`livemesh_streaming`）也已在 `0071131` 验收了自研 RTMP 推流、HTTP-FLV 拉流、Media Foundation H.264/AAC 低延迟编解码与音频主时钟 A/V 同步（实测 `ttff=6ms`、`av_offset=16ms`）。

但当前两部分在客户端彼此独立：用户必须手动先跑控制面，再另开窗口手动传 `--publish` / `--play`。本提案在不破坏既有 `session` 单向依赖边界的前提下，在客户端增加轻量的「控制面 → 媒体面」桥接层，实现：

- 进房开播/收到观看授权后自动启动对应的 RTMP 推流或 HTTP-FLV 拉流。
- 关播、离房、观看被撤权或会话退出时立即停流并回收编码器/解码器/帧池/连接。
- 将真实 C1 授权时间戳串联进 C3 `AvSyncEngine`，补齐三段完整 TTFF（授权成功 → 流就绪 → 客户端首帧渲染）。

## 范围

- 新增纯状态机桥接模块 `MediaControlBridge`（可脱离网络和设备单测）与 `MediaController` 接口。
- 在 `client/src/` 提供 `SessionMediaRunner`（包装 `Console` 实现 `session::Interface`）与 CLI 参数：
  - `--auto-publish-base <rtmp_base>`（可选，默认空不启用）
  - `--auto-play-base <http_flv_base>`（可选，默认空不启用）
  - `--video` / `--audio` / `--bitrate-kbps` / `--gop-sec` / `--monitor` / `--headless` 复用既有参数
- 覆盖 `AC-113`–`AC-118` 单元测试与本地 `live-mesh server` + `StreamRelay` 端到端联调。

## 非目标

- 不在 `livemesh_session` 中引入 `media` 或 `streaming` 依赖（保持单向依赖）。
- 不修改服务端协议或 `StreamRelay` 鉴权模型；本提案不宣称上游媒体服务具备原生撤权能力（真实撤权仍属媒体联调第 2 步）。
- 不引入 C4 多人连麦 / RTC。
- 不向日志或控制台输出任何令牌、凭据或 `access` 私有值。

## 验收编号

- `AC-113`：主播端 `Live` 进入 `preparing`/`live` 幂等触发一次推流，关播/离房立即停流释放
- `AC-114`：观众端 `WatchUpdate` 获准/就绪按 `(live_id, generation)` 幂等拉流，撤权/过期/关播立即停流并拒绝旧代次
- `AC-115`：断线恢复与快照对账（`Snapshot` / `Reconnecting`）不重复开流，过期场次与旧代次事件不误重启旧流
- `AC-116`：三段 TTFF 串联（`auth_granted_at_ms` ← C1 授权，`stream_ready_at_ms` ← 首个 IDR，`first_frame_at_ms` ← 首帧渲染）与脱敏约束
- `AC-117`：零警告构建与客户端全量 `ctest` 回归（既有 108 项 + 新增 C1×C3 单测全绿）
- `AC-118`：本机 Go `live-mesh server` + WSL `StreamRelay` Origin 端到端双端联动实测（开播自动推流、观众自动拉流、关播自动双端停流）
