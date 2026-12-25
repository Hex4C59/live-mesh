# C1 × C3 控制面与单路媒体面联动任务清单

## 1. 纯状态机桥接层（TDD）
- [x] 新增 `client/src/media_bridge.hpp` / `client/src/media_bridge.cpp` 定义 `MediaController` 接口、`MediaControlBridge` 状态机与 URL 派生工具
- [x] 编写 `client/tests/media_bridge_test.cpp` 覆盖 `AC-113`（主播开播/关播/离房）、`AC-114`（观众授权/撤权/旧代次拒绝）、`AC-115`（断线重连与快照对账）、`AC-116`（三段 TTFF 标记与脱敏约束）

## 2. 真实媒体控制器与 CLI 接入
- [x] 复用 `RunPublishStream` / `RunPlayStream` 独立停止标志实现后台异步启停与 `OnAuthGranted()` 授权打点
- [x] 实现 `LiveMediaController` 与 `MediaControlUi`（装饰 `Console`），接入 `client/src/main.cpp` 参数 `--auto-publish-base` / `--auto-play-base`

## 3. 全量回归与端到端实测
- [x] 验证 `AC-117`：所有新增/修改翻译单元零警告通过（`-Werror`），`ctest` **114/114 PASS**（含 `AC-113`–`AC-116` 与真实事件形态/`-1ms` 哨兵边界补充用例）
- [x] 实测 `AC-118`：关闭旧运行实例重链 `live_mesh_client.exe` 后，执行本机 Go `live-mesh server`（`--media-provider=streamrelay`）+ WSL `StreamRelay` Origin + 双客户端联动留证，技术验证通过，待开发者验收

## 4. 验证记录

### 技术验证（2026-12-25，状态：Verified，待开发者正式验收）

- **环境**：Go 1.26.3；MSYS2 MinGW-w64 g++ 16.2.0 + CMake 4.5.1 + Ninja + vcpkg `x64-mingw-dynamic`（`-Wall -Wextra -Wpedantic -Werror`）；WSL2 Ubuntu 24.04（mirrored 网络）运行 `StreamRelay` Origin（`--rtmp --port 1935 --http-port 8080`，M0–M3.2 已验收版），PostgreSQL 16 独立演示库 `livemesh_demo`（未触碰 `livemesh_test`）。
- **代码版本**：LiveMesh 基线 `0071131` + 本变更本地未提交改动；StreamRelay 本地已验收构建（未改动对端仓库）。
- **过程中发现并修复的存量问题（均先写红灯测试再转绿）**：
  - Go 后台入口原先硬编码 `adapters.Mock`，未装配已实现的 `adapters.StreamRelay`：新增 `server/media_factory.go` 与 `--media-provider` / `--publish-base` / `--play-base` 参数，支持隔离联调显式选择。
  - `media_bridge.cpp` 对真实会话字段误判：空闲时 `watch.revoke` 为字符串 `"NONE"`（被非空判断当成撤权）、`phase` 为 `"PREPARING"/"LIVE"/"ENDED"`、`Kind::Live` 事件只携带 `view.live` 不带 `self/members`；补充 `ToUpper` 归一化、`NONE/FAILED/CANCELLED` 撤权过滤与成员身份缓存。
  - 后台自动推拉流原实现会在 `duration_ms=0` 时抢占控制台 stdin：新增 `ignore_stdin` 选项，后台模式不读 stdin 并每 2 秒输出 `PLAY_STATS` / `PUBLISH_STATS`。
  - 三段 TTFF 中 C1 授权早于拉流线程 `AvSyncEngine` 构造，且偏移恰好为 `-1ms` 时会撞上「未打点」的 `-1` 哨兵值：新增 `MarkAuthGrantedOffsetMs` 与独立的 `has_auth_clock_` 标志位，`TimingMetrics` 增加 `auth_granted_recorded`、`auth_to_ready_ms`、`auth_to_first_frame_ms`。
- **AC-117 回归命令与结果**：
  - `cmake --build client/build -j 4`：零警告通过。
  - `ctest --test-dir client/build --output-on-failure`：**100% tests passed, 0 tests failed out of 114**（约 10s）。
  - `go build ./...` 与 `go test ./...`：全部通过。
  - `go test ./server/internal/adapters ./server -run 'TestStreamRelayAdapter|TestSelectMediaAdapterAC118' -count=1`：通过。
- **AC-118 端到端实测命令与证据**：
  - 复现脚本：`python out/ac118_verify.py`（`out/`、`test-results/` 均已 Git 忽略），证据位于 `test-results/ac118/`（`result.json`、`host_A.log`、`viewer_B.log`、`streamrelay_origin.log`）。
  - 流程：启动 Go `--media-provider=streamrelay` 与双客户端（主播 A 传 `--auto-publish-base=rtmp://127.0.0.1:1935/live` 及合成音视频源 `--headless`；观众 B 传 `--auto-play-base=http://127.0.0.1:8080/live --headless`）→ `join 1001` → 主播 `start` → 观众进房自动获准并拉流 → 主播 `stop L1` → 双端自动停流。
  - 实测指标：
    - 主播本地发 `start` 到触发自动推流启动约 **50 ms**；观众进房到触发自动拉流约 **100 ms**。
    - 观众 `PLAY_STATS`：`connected=1 ... vren=43 ... auth_ms=-1 ready_ms=583 first_frame_ms=586 ttff_ms=3 auth_to_ready_ms=584 auth_to_first_frame_ms=587 av_offset_ms=21`（其中 `auth_ms=-1` 为授权发生在引擎启动前 1ms 的相对偏移值，`auth_granted_recorded=true`，三段相对时长由 `auth_to_ready_ms=584` / `auth_to_first_frame_ms=587` 正确给出；另一次实测为 `auth_to_ready_ms=549`、`auth_to_first_frame_ms=552`）。
    - 主播 `PUBLISH_STATS`：`connected=1 vcap=121 venc=104 vsent=105 vdrop=0 acap=201 aenc=185 asent=186`（持续编码并推送 H.264/AAC）。
    - 关播联动：发送 `stop L1` 后主播触发 `MEDIA_PUBLISH_STOP`（约 **150 ms**），观众触发 `MEDIA_PLAY_STOP`（约 **150 ms**）；本机回环到 `127.0.0.1:1935` 与 `127.0.0.1:8080` 的 `ESTABLISHED` 连接从 `1 / 1` 降为 **`0 / 0`**，退出客户端后仍为 `0 / 0`。
    - StreamRelay 独立日志（`streamrelay_origin.log`）：记录完整 `RTMP_PUBLISH_START key=__defaultVhost__/live/L1 gen=1` 与 `RTMP_PUBLISH_STOP ... audio=243 video=141 ... bytes=87099`。
    - 凭据脱敏：双端日志均未出现测试 token，`secret_redaction_verified=true`。

### 已知边界与未验证项（不阻塞本提案单路联动范围）

- StreamRelay v1 无原生媒体鉴权与主动撤权 API，`adapters.StreamRelay` 对 `RevokeWatch` / `RevokeLive` 返回 `RevokeDenied`，不支持 RTC 麦位（返回 `MicDenied`）。业务关播仍会立即结束场次并触发双端本地停流（本次 AC-118 已验证）；真实媒体侧强制撤权归「媒体联调第 2 步」。
- 本变更只覆盖单路 RTMP/HTTP-FLV 联动，不覆盖 C4 多人连麦；验证结论仅适用于隔离本地联调环境。
### 开发者正式验收（Accepted，2026-12-25）

- **验收结论**：开发者于 2026-12-25 明确回复「确认验收」，确认 `AC-113`–`AC-118` 技术验证结果。
- **实际验收范围**：客户端 `MediaControlBridge` / `LiveMediaController` / `MediaControlUi`（`--auto-publish-base` / `--auto-play-base`）与 Go 端 `--media-provider=streamrelay` 隔离单路联动；不含 StreamRelay 上游主动撤流（`RevokeDenied`）与 RTC 麦位（`MicDenied`）。
- **后续状态**：同步增量至 `openspec/specs/client-media-control-binding/` 并归档至 `openspec/changes/archive/2026-12-25-add-client-media-control-binding/`。按开发制度，Git 提交与推送仍需单独授权，本次验收不自动提交。
