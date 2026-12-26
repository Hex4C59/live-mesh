# AGENTS.md

LiveMesh 是分布式实时互动直播应用。`server/` 为 Go 业务后台，`client/` 为独立的 C++20 Windows 客户端。根目录保留 Go 模块定义。M2.1 至 M2.3b 已验收，支持房间资料持久化、[房间查询与多级缓存](README.md#查询房间资料)、[实时弹幕](README.md#实时弹幕)与[直播点赞](README.md#直播点赞)。M2.4a [本场互动榜](README.md#本场互动榜)已验收，见[正式规格](openspec/specs/live-interaction-rank/spec.md)。M2.4b [场次热度榜](README.md#场次热度榜)和 M2.5 [热点房间保护](README.md#热点房间保护)已于 2026-12-20 验收，见[热度榜规格](openspec/specs/live-heat-rank/spec.md)和[热点房间规格](openspec/specs/hot-room-protection/spec.md)。M2.6a [客户端断线恢复](README.md#客户端断线恢复)已于 2026-12-21 验收，仅适用于原后台进程持续运行的情况，见[会话规格](openspec/specs/websocket-session/spec.md)与[房间恢复规格](openspec/specs/room-control-recovery/spec.md)。M2.6b 关键业务状态持久化已于 2026-12-23 验收，见[控制态持久化规格](openspec/specs/live-control-persistence/spec.md)。Go 后台启动须先从 PostgreSQL 读取预置房间资料与控制状态，详见[初始化说明](README.md#初始化房间资料)。M1.5 已验收，支持本机 WebSocket 会话下的进退房、成员名单推送、模拟开关播、观看授权、断线换发、撤权和单个嘉宾麦位的申请与审批。所有服务端媒体能力归外部媒体服务。2026-12-26 已验收 C4.0 会话与撤权可靠性：StreamRelay `harden-rtc-session-reliability`（RTC 端点索引、重复 HELLO、发布接管、保活/空闲与并发撤权）与 LiveMesh `retry-failed-media-revocations`（失败票据撤权记录与重试），见[真实授权规格](openspec/specs/real-media-authorization/spec.md)与[RTC 麦位规格](openspec/specs/streamrelay-rtc-mic/spec.md)。2026-12-26 已验收 C4.1 RTP 分包与组帧：客户端协议库支持 H.264 单 NALU/FU-A 与 AAC RFC 3640 负载的打包、访问单元组帧与完整性处理，见[RTP 组帧规格](openspec/specs/client-rtp-framing/spec.md)。2026-12-26 已验收 C4.2 前置主播订阅凭据：嘉宾 `MicUpdated.access` 与主播 `MicUpdated.subscribe_access` 分开私发，随麦位结束或关播一并撤销，见[主播订阅凭据规格](openspec/specs/rtc-subscription-access/spec.md)。2026-12-26 已验收 C4.2 双 Windows 客户端单嘉宾 RTC 音视频，见[端侧 RTC 规格](openspec/specs/client-rtc-media/spec.md)和[验收记录](openspec/changes/archive/2026-12-26-add-client-rtc-media/tasks.md)。

## C4.3 单嘉宾 RTC 弱网与同步（2026-12-26 已验收）

[单嘉宾 RTC 弱网与同步](openspec/changes/archive/2026-12-26-add-client-rtc-weak-network-sync/tasks.md)：LiveMesh 端负责报告、补发、调码、重排与播放，StreamRelay 仅转发精简 RTCP。见[现行规格](openspec/specs/client-rtc-media/spec.md)。独立回归、真实回环与实机未测项分别记录。

---

## 与 StreamRelay 协作

**独立开发。** LiveMesh 管理用户会话、房间、场次、业务权限、麦位审批、弹幕、点赞和榜单。客户端只采集、发布、接收和播放本端媒体。无媒体服务时用模拟适配器验证业务，真实推拉流单独验收。禁止在本项目实现或部署 SFU、媒体网关、混转码、源站、边缘回源或媒体节点调度。[四席位练习](docs/baseline.md#旧练习的测试记录)已归档，不参与构建。

**可选联调。** StreamRelay 是可替换的上游媒体服务。Go 仅通过适配器获取接入信息、请求支持的操作并接收状态，客户端直连媒体服务。媒体节点选择、容量管理、转发规则、媒体凭据校验与断流处理均由上游负责。禁止业务代码依赖节点拓扑、流键格式或内部 RPC。更换提供方只调整适配器、配置及必要的客户端协议支持。

- 单路联调待 StreamRelay M1 实现后，先用 OBS 推送 H.264/AAC（RTMP），通过 LiveMesh 获取 HTTP-FLV 地址并用兼容播放器验证。仅有地址时只验媒体互通。
- 连麦由 LiveMesh 决定谁可上麦，实际通信依赖外部 RTC 服务。StreamRelay 最小 RTP/SFU 转发与 [LiveMesh 麦位授权](openspec/specs/streamrelay-rtc-mic/spec.md)已有联调记录，Windows 多人音视频仍按 [C4 计划](ROADMAP.md#c4-多人连麦)分段验收。缺少能力时明确返回不支持，禁止回退到本地转发。

### 跨项目变更

1. 仅当涉及对接或影响对端的接口时，查阅同级项目 `../StreamRelay/AGENTS.md` 及其 `README.md`、`ARCHITECTURE.md`、`ROADMAP.md`，核对实际实现。路径仅供定位，缺少对端时继续本地工作并标注未验证项。按目标项目各自的规则和任务范围修改，禁止跨目录引用源码、构建产物或共享内部表。
2. LiveMesh 按 `room_id` 管理房间，按 `live_id` 隔离开播场次。业务只持有不透明的媒体引用。适配器负责对接上游公开标识，旧场次回调不得改变新场次，媒体重连不创建新场次。
3. 变更地址格式、鉴权、流状态通知或错误语义时，先核对提供方文档及实现，记录兼容版本、迁移方式和对端待办。双项目任务同步更新双方相关说明，单项目任务只修改本侧。未实现的鉴权、回调、停流接口列为缺口。发出地址不能证明已推流、已鉴权或已停流。
4. 分开记录两端独立验收和联合验收，注明双方版本、实际验证范围及失败原因。模拟结果不得计入真实联调。LiveMesh 的开发授权仅适用于本项目。

---

## 当前目录结构（随开发进度动态更新）

| 目录 / 文件 | 类型 | 作用说明 | 备注 |
| :--- | :--- | :--- | :--- |
| `README.md` | 文件 | 项目介绍、技术栈、构建与运行指南 | - |
| `ARCHITECTURE.md` | 文件 | 现状、目标架构、身份权限、端侧职责、恢复边界与协议清单 | 功能按规格确认 |
| `ROADMAP.md` | 文件 | Go 后台、Windows 客户端、媒体联调与产品交付节点 | 分阶段验收 |
| `AGENTS.md` | 文件 | 根目录 AI 协作规范、全局工程约束与顶层目录索引 | 本文件 |
| `go.mod` | 文件 | Go 业务后台和压测工具共用的模块定义 | Go 1.27.0 |
| `go.sum` | 文件 | Go 模块依赖校验和 | 随 go.mod 维护 |
| [`client/`](client/AGENTS.md) | 目录 | Windows C++20 客户端、信令与会话、单路直播、[RTC 端点库](client/libs/rtc/AGENTS.md)与测试 | CMake + vcpkg |
| [`server/`](server/AGENTS.md) | 目录 | Go 后台进程入口（`main.go`）、内部实现（`internal/`）、按能力分组的黑盒验收测试（`acceptance/`）与压测工具（`loadgen/`），详见其内部 AGENTS.md | 业务逻辑在 `server/internal/` |
| [`deploy/`](deploy/AGENTS.md) | 目录 | 部署和可观测性辅助配置 | Prometheus 告警规则 |
| [`shared/`](shared/AGENTS.md) | 目录 | Go 与 C++ 共用的定义，详见其内部 AGENTS.md | `shared/protobuf/` 存放协议源文件 |
| [`generated/`](generated/AGENTS.md) | 目录 | 纳入版本管理的生成源码，详见其内部 AGENTS.md | Go 生成类型，禁止手改 |
| `.gitattributes` | 文件 | Go 源码与模块文件统一使用 LF，防止检出后出现格式差异 | - |
| `.gitignore` | 文件 | 构建产物、本地工具目录与证据输出的忽略规则 | - |
| `直播基础服务系统开发.code-workspace` | 文件 | VS Code 同时打开 LiveMesh 与 StreamRelay | 可选工作区 |
| `docs/` | 目录 | [开发制度](docs/development.md)、版本需求、技术方案、验收步骤、学习笔记与[学习问答](docs/qa/README.md)，详见其内部 AGENTS.md | - |
| `scripts/` | 目录 | [本机一键开发、回归与隔离集成测试脚本](scripts/AGENTS.md)（`dev.ps1`、`itest.ps1`、`paths.ps1`） | PowerShell 7，不入生产构建 |
| `openspec/` | 目录 | 项目配置、活动变更、现行规格与历史归档，详见其内部 AGENTS.md | OpenSpec 2.4.1 |
| `.agents/` | 目录 | 项目本地 CLI、Codex 技能与工具依赖 | Git 忽略 |
| [`.claude/`](.claude/AGENTS.md) | 目录 | Claude Code 项目技能，含 `/accept` 验收收尾入口 | 项目技能可纳入版本管理 |

本机产物与源码分离：`E:\Cache\Build\live-mesh\client` 放客户端及编译数据库，`E:\Cache\Build\live-mesh\out` 放后台和压测工具，`E:\Cache\TestResults\live-mesh` 放本次测试结果。历史证据不作为构建输入。

> **说明**：当前目录与[目标目录](ARCHITECTURE.md#目标目录)分开维护。未确认的后续模块不提前创建。旧四人会议方案保留作端侧场景参考。

---

## 文档与目录结构自动维护规范（强制执行）

所有 AI 代理在修改仓库结构或新增代码时，**必须**严格遵守以下递归维护规则，确保每一层 `AGENTS.md` 始终与真实文件树一致：

1. **只记录已存在的内容**：禁止在目录索引表中提前写入尚未创建的文件或文件夹；只有在实际创建后才写入记录。
2. **根目录同步规则**：
   - 每当在根目录新增、重命名或删除**文件夹**或**关键配置文件**（如 `server/`、`client/`、`docs/`、`go.mod`）时，必须同步更新本文件（根目录 `AGENTS.md`）的「当前目录结构」表格。
3. **子目录递归建档规则**：
   - 每当新建一个代码目录或模块目录（如 `server/internal/room/`、`client/src/transport/` 等）时，**必须**在该目录内同步创建一份 `AGENTS.md`。
   - 每当在某个目录内新增、重命名、删除文件/子文件夹，或修改了某个文件的核心职责时，**必须**同步更新该目录的 `AGENTS.md`。
4. **阅读顺序约束**：进入任意子目录修改代码前，必须先读取该目录及其父级目录的 `AGENTS.md`，了解模块职责与依赖边界。

### 子目录 `AGENTS.md` 标准模板

新建子目录的 `AGENTS.md` 时，统一使用以下格式：

```markdown
# AGENTS.md (`<相对路径，如 server/internal/room/>`)

<一句话说明本目录的核心职责>

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `<subfolder/>` | 目录 | <该子目录职责，详见其内部 AGENTS.md> |
| `<file.h>` | 文件 | <该文件的核心类/函数与职责> |

## 模块约束（可选）

- <本模块的依赖方向、线程安全或性能红线>
```

---

## 协作分工与 Spec + TDD

按 [LiveMesh 开发制度](docs/development.md) 执行。使用 OpenSpec 管理功能规格和变更，开发者决定目标、优先级和最终验收，Agent 负责从规格到本地交付的工程工作。当前任务明确限定为讨论、只读或仅改文档时，遵守该限制。

在仓库根目录执行 OpenSpec 技能中的命令时，将 `openspec` 替换为 `.\.agents\node_modules\.bin\openspec.cmd`。本机缺少工具时按[本地接入说明](docs/development.md#本地工具与恢复)恢复。保留 `openspec/AGENTS.md`，避免在仓库根目录重新初始化或强制更新。

1. 新功能编码前，Agent 将需求和范围、编号验收场景、关键设计交给开发者**集中确认一次**。超出范围或改变关键约定时，仅就变化部分重新确认。
2. Agent **在确认范围内自主开发**，可直接修改 Go、C++、协议定义、测试、构建配置和文档，自行构建、运行、测试、调试和自审。改动前检查工作区，按涉及范围审查存量代码，保护开发者已有改动。
3. 可自动验证的新行为和缺陷必须**先写测试并确认失败原因**，再写最小实现使其通过，重构后回归。不得削弱断言或擅改验收条件。跨模块或跨进程任务按[可运行闭环切片](docs/development.md#跨模块变更按可运行闭环切分)：尽早跑真实小闭环，高风险接线补确定性管线快测，文档随片更新；最终另跑完整回归。纯重构、配置和文档按开发制度分别验证。
4. Agent **保留本地修改供开发者验收**，说明关键设计的理由和代价，按验收条件报告验证证据、风险及未验证项。技术验证通过与开发者验收分开记录。未经明确授权，不提交、推送、合并、部署或执行破坏性操作。
5. 仅在开发者明确验收相应变更后，才同步现行规格并归档。普通验收不授予 Git 操作权限；开发者显式调用 [`/accept`](.claude/skills/accept/SKILL.md) 则同时授权按[开发制度](docs/development.md#accept-本地收尾)提交本次任务、仅快进合入本地 `main`、删除对应已合并的本地开发分支，不推送。OpenSpec 的结构校验、任务进度和归档结果不能替代测试证据或人工验收。
6. 技术方案或知识点的讲解按 [学习问答约定](docs/qa/AGENTS.md) 完整整理到对应主题，保留问题、推导、图示和实例。开发者复述后接着记录原答、解释与纠正，默认展开并维护索引。用户说「接着学 LiveMesh」时先读[续学书签](docs/qa/progress.md)，按其中的规则更新进度；其他项目或主题不写入。

---

## 全局工程规范

**目录与模块命名要见名知意。** 优先用能直接说明用途的名称，避免不必要的缩写和过于宽泛的名称。具有语言或工具链特殊含义的名称可以保留，例如 Go 的 `internal/`。重命名时同步迁移全部引用、生成配置、构建命令、测试和文档。

**优先重构，默认不向后兼容旧实现。** 以已确认的需求和验收场景为准。旧结构妨碍清晰设计时，Agent 可在任务范围内直接替换内部接口、重组模块，同步迁移全部受影响的调用方、测试和文档，并删除废弃路径。禁止仅为少改几处代码而保留旧入口、重复实现、兼容开关或静默回退。

只有明确约定的兼容需求才保留相应行为。涉及已确认的业务语义、公共协议或持久化数据变化时，按[重构与兼容性规则](docs/development.md#重构与兼容性)处理。已确认的迁移方案无需再次审批。

1. **语言标准**：C++ 模块使用 C++20，遵循 RAII，优先使用标准库智能指针与固定宽度整数（`uint8_t`, `uint16_t`, `uint32_t`, `int64_t`）。目标控制面和压测工具使用 Go。
2. **热路径性能铁律**：音视频帧采集、编解码、RTP 收发属于高频热路径，**禁止**在热路径中高频 `new/delete`、拷贝整帧大内存或打印同步磁盘日志；必须复用 `FramePool` 与无锁队列。
3. **禁止越界依赖**：修改代码前确认所属模块边界；不得直接引入完整的 `libwebrtc` PeerConnection 替代自研流水线。
4. **构建与验证**：结构性修改后从仓库根目录验证受影响的工程。Go 使用 `go build ./...` 和 `go test ./...`。本机 C++ 使用 `cmake --build E:/Cache/Build/live-mesh/client` 和 `ctest --test-dir E:/Cache/Build/live-mesh/client --no-tests=error --output-on-failure`。首次配置见 `README.md` 的「构建与测试」一节。

## 本机工具链基线

| 组件 | 版本 | 位置 |
| :--- | :--- | :--- |
| Go | 1.27.0（见 `go.mod`） | `D:\Dev\Runtimes\Go\bin\` 的 1.26.3 启动器通过 `GOTOOLCHAIN=auto` 选择模块工具链 |
| g++ | 16.2.0 (MSYS2 MinGW-w64) | `D:\Dev\Toolchains\MSYS2\mingw64\bin\` |
| CMake | 4.5.1 | 同上 |
| Ninja | 1.13.2 | 同上 |
| vcpkg | 2026-05-27，baseline `f87344ca` | `D:\Dev\Toolchains\vcpkg` |
| vcpkg 三元组 | `x64-mingw-dynamic` | CMakeLists.txt 中默认指定 |
| GoogleTest | 1.17.0 | 由 vcpkg 提供 |
| Protobuf 与宿主 protoc | 6.33.4#2，libprotoc 33.4 | 同一 vcpkg 基线和 MinGW 三元组 |
| Go Protobuf 运行库与 protoc-gen-go | v1.36.12 | go.mod 与 [Go 类型生成步骤](README.md#重生成-go-类型) |

> 沙箱内直接执行 `cmake` / `ninja` / `ctest` 会因子进程受限而挂起，需要在无沙箱权限下运行构建与测试命令。

## 本机提速约定（避免重复踩坑）

- 优先使用 `scripts/dev.ps1`（`doctor`/`build`/`test`/`interop`/`gen-proto`）与 `scripts/itest.ps1`（一次性 PG/可选 Redis 跑 `sessiontest`/`rtc_it`），不要每次手写 WSL↔cmd 嵌套命令。详见 [README 一键脚本](README.md#本机一键开发与集成测试脚本)。
- **工具链已知坑**：
  1. `vcpkg_installed/.../tools/protobuf/protoc.exe` 可能因 DLL 路径退出 127；用 `dev.ps1 gen-proto`（自动选可用 protoc 并在 PowerShell 原生执行，避免 MSYS 改写 `--go_opt`）。
  2. `go test -race` 默认 `CC` 指向不存在的 `D:\Dev\Toolchains\LLVM\bin\clang.exe`；用 `CC=gcc CXX=g++` 或 `dev.ps1 test -Race`。
  3. 直接跑 `ctest` / `live_mesh_client.exe` 前把 MinGW `bin` 加进 `PATH`，否则缺 DLL（`0xc0000139` / exit 1）。
  4. 离线互通测试 `t.TempDir()` 嵌套过深会写不出 `request.bin`；用 `dev.ps1 interop`（把 `TMP` 指到外置的短路径 `E:\Cache\Temp`）。
  5. 跑集成测试前确保外置的 `livemesh.exe`、`loadgen.exe` 与客户端是**当次代码新构建的**（`itest.ps1` 默认先构建），避免拿旧 exe 验证新代码。
  6. 端到端测试起外部进程只结束自己持有的 PID/句柄，禁止按端口 `fuser -k` 或 `taskkill /IM` 批量杀进程。
- **验证与流程节奏**：
  1. 测试模拟“未投递凭据被取消”时直接断言房间 `Update.Invalid` 通道关闭，不为测试改 actor 内部字段或加临时钩子。
  2. 房间 `notifyMic` 私发凭据给主播前确保对应 `MicChanged` 已先投递（客户端按当前公开席位校验）；下麦/结束要同时失效主播与申请人的待发接入。
  3. 一个里程碑验收后先同步规格归档，再按显式授权完成本地 Git 收尾（可用 `/accept` 一并授权），避免多个未提交的变更叠在同一工作区。
