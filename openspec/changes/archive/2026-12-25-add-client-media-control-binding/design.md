# Design: C1 × C3 控制面与单路媒体面联动

## 1. 模块边界与依赖方向

```text
Console (session::Interface)
        ▲
        │ 委托 ReadCommand / Present
MediaControlUi (client/src/media_bridge.{hpp,cpp})
        │ 消费 session::Event
        ▼
MediaControlBridge (纯状态机，无 Win32/socket 依赖，可单测)
        │ 调用
        ▼
MediaController 接口 ──► LiveMediaController (复用 C2 源/渲染 + C3 RtmpPublisher/HttpFlvPlayer)
```

- `client/libs/session/` **零改动、零新依赖**。
- 仅当传入 `--auto-publish-base` 或 `--auto-play-base` 时启用 `MediaControlUi` 装饰器；不传时行为与既有 C1 完全一致。

## 2. 状态机与幂等规则

### 推流侧（Publish）
- **触发条件**：`publish_base` 非空且当前用户为主播（`view.self` 等于房间主播或本地曾发起 `Action::Start` 并收到 `Live`），且 `view.live.id` 非空、`phase` 为 `preparing` 或 `live`。
- **幂等键**：`live_id`。同一 `live_id` 已在推流时收到重复 `Live` / `Snapshot` 不重连、不重启编码器。
- **停止条件**：`phase` 变为 `closing` / `ended` / 空、`Kind::Left`、切换新 `live_id`（先停旧再开新）、或会话退出。

### 拉流侧（Play）
- **触发条件**：`play_base` 非空，收到 `Kind::WatchUpdate` 且 `watch.live` 非空、`watch.revoke` 为空、`watch.state` 为 `granted` 或 `ready`。
- **幂等键与代次隔离**：`(live_id, generation)`。
  - 同一 `(live_id, generation)` 重复到达 → 忽略（不打断播放）。
  - `generation < active_generation`（同一 `live_id`）→ 拒绝（旧代次迟到消息不得重启旧流）。
  - `watch.revoke` 非空，或 `watch.state` ∈ `{revoked, denied, expired}` → 仅当匹配或高于当前代次时立即 `StopPlay`。
- **关播/离房联动**：收到 `Kind::Live`（`closing`/`ended`/空）或 `Kind::Left` → 立即 `StopPlay`。

### 断线重连（`Reconnecting` / `Resumed` / `Snapshot`）
- `Kind::Reconnecting` 期间**不主动重建新流**；若短时内恢复并收到相同 `live_id`/`generation` 的 `Snapshot`，维持当前状态。
- 若 `Snapshot` 显示场次已结束或已换新 `live_id`，立即停旧流。

## 3. URL 派生与脱敏

- 推流目标：`<publish_base>/<live_id>`（去掉多余 `/`）。
- 拉流目标：`<play_base>/<live_id>.flv`（去掉多余 `/`；若已含 `.flv` 则保留）。
- 日志与 `stats` 输出仅包含 `live_id`、`generation`、原因码、连接状态与 TTFF/A/V 指标，**严禁输出任何 token 或 `access` 私有字段**。

## 4. 资源生命周期

- `StopPublish` / `StopPlay` 遵循 C2/C3 既有铁律：**先停采集/拉流生产 → join 工作线程 → 排空有界队列并归还 `FramePool` → 关闭编解码器/渲染器/socket**。
- `MediaControlUi` 析构时无条件执行一次幂等 `StopAll("shutdown")`，保证任何异常退出路径均无线程或句柄残留。
