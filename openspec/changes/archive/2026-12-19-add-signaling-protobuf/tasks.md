# Tasks

按[验收场景](specs/signaling/spec.md)和[设计](design.md)实施。2026-12-18 开发者确认本次范围、验收场景、关键设计和验证计划。[验证记录](#验证记录)保留每项的首次结果与回归证据。

## 1. 共享契约与构建准备

- [x] 1.1 核对 Go 模块、MinGW 三元组和 vcpkg 基线，配置宿主 protoc、Go 插件与两端运行库。记录版本，确认能生成并编译最小类型，工具故障单列。
- [x] 1.2 先按设计表建立独立的字段描述符断言，再引入共享定义和生成步骤。核对名称、编号、类型、载荷分支和 Go 包路径，复生成 Go 文件应无差异。
- [x] 1.3 接入独立 C++ 信令目标、GoogleTest 与仅供互通测试使用的辅助程序。检查不依赖 Go 即可构建客户端，普通 Go 构建不调用 CMake 或 protoc。补充生成说明和相关目录索引，复跑文档命令。

## 2. 双向互读与关联

- [x] 2.1 AC-01 先写 C++ 请求编码、Go 请求解码及串联测试，确认缺失行为导致字段断言失败。逐项实现后验证 Go 读回本次 C++ 输出的分支、中文昵称及全部 ID，重构后复跑。
- [x] 2.2 AC-02 先让测试要求 Go 从已解码的请求构造响应并由 C++ 检查，记录红灯。实现最小响应路径，核对标题和两个 ID，重构后复跑完整往返。
- [x] 2.3 AC-03 先用第二组 ID 和两个单字段错配反例发现固定返回值或漏检。补齐测试驱动中的关联断言，确认两组合法响应成功、两种错配均报告预期类别，再回归 AC-01 至 AC-03。
- [x] 2.4 在 README 记录 C++ 辅助程序路径、构建命令和显式互通命令。按文档在空临时目录运行，核对两个方向均有实际结果，再移除路径参数验证缺少辅助程序时命令失败。

## 3. 兼容与拒绝条件

- [x] 3.1 AC-04 分别向原始请求和响应追加字段 100，验证已知字段不变。若现有解析拒绝合法扩展，记录红灯并修正，重构后回归两个方向。
- [x] 3.2 AC-05 先覆盖版本 2、显式 0、缺失版本。确认未校验时会漏拒绝，补充版本检查并验证两端均返回 `UNSUPPORTED_VERSION`，回归 AC-04。
- [x] 3.3 AC-06 在两个方向分别测试截断后紧接合法输入。先观察解析或错误映射，再补齐缺失行为，确认返回 `MALFORMED_MESSAGE` 且下一条消息完整可读。
- [x] 3.4 AC-07 先写空、零和缺失关联字段的失败用例，再实现并回归 `INVALID_ENVELOPE`。叠加无效版本确认优先报告版本错误。
- [x] 3.5 AC-08 先写无载荷、仅未知载荷及分支反向用例，再补充分支检查。确认两端均报 `UNEXPECTED_PAYLOAD`，叠加无效 ID 时优先报告关联字段错误。重构后核对两端错误清单并更新协议说明。

## 4. 回归与交付

- [x] 4.1 运行 `go build ./...`、`go vet ./...`、`go test -count=1 ./...` 和 Linux amd64 交叉构建。检查实际执行的信令用例、原入口输出及生成物一致性。
- [x] 4.2 从空目录按 README 配置并构建 MinGW Debug 客户端，运行 `ctest --test-dir client/build --no-tests=error --output-on-failure`。对照基线确认原 12 项和新增用例均执行通过，启动输出不变。
- [x] 4.3 独立执行带 `interop` 标签的互通测试，按 AC-01 至 AC-08 核对双向证据。检查无网络或媒体依赖、自审变更与索引、严格校验 OpenSpec，报告实际命令、失败原因、回归结果和未验证项。

## Workflow follow-up

- 2026-12-19 · **Accepted 已验收** · 开发者明确验收 M0 离线互通，同意同步 `signaling` 规格并归档。验收覆盖下列 6 项要求的 AC-01 至 AC-08。真实进房、会话、网络和媒体不在本次范围。
- Git 提交与推送另行授权。

## 验证记录

2026-12-18 · **Verified 技术验证通过** · AC-01 至 AC-08 离线互通通过。次日验收结论见上方记录。

**代码阅读顺序**　从 [v1 消息定义](../../../../shared/protobuf/client/v1/signaling.proto) 开始，按 [C++ 请求编码](../../../../client/libs/signaling/src/codec.cpp) → [Go 请求解码](../../../../server/internal/signaling/codec.go) → [Go 测试驱动](../../../../server/internal/signaling/interop_test.go) → [C++ 辅助程序](../../../../client/tests/signaling_interop.cpp) 阅读。两个解码器都只返回完整的合法消息。生成响应和两条消息间的 ID 比对只在测试中进行。

### 按场景核对

跨语言测试名为 `TestInteropAC01` 至 `TestInteropAC08`。每次运行使用新临时目录，Go 从 C++ 输出中读请求，并向 C++ 交付本轮生成的响应。正例核对字段语义，反例要求返回指定类别，拒绝时不交付消息。

| 场景 | 首次运行观察 | 实现与回归结果 |
| --- | --- | --- |
| 契约 | `TestSignalingContract` 找不到 v1 描述符 | 共享定义生成后核对路径、包名、类型、编号和 oneof 通过。独立目录复生成的 Go 文件与仓库副本 SHA-256 一致。 |
| AC-01 | 请求编码和解码尚未填入字段，版本与房间号为 0，分支缺失 | Go 读回 C++ 的 v1 JoinRoom、`join-0007`、`9007199254740993` 和「小林」。 |
| AC-02 | 响应分支和字段为空，C++ 校验失败 | Go 复制解码后的两个 ID，C++ 核对 v1 Joined、原 ID 和「晚间直播」通过。 |
| AC-03 | 两个单字段错配只触发通用断言失败，缺少关联错误分类 | 加入 `join-0008` 与 `8888`。两组原始响应均匹配，分别只换请求 ID 或房间 ID 均得到 `CORRELATION_MISMATCH`。 |
| AC-04 | 首次通过，两端运行库已支持 | 两个方向分别追加字段 100 的 varint 值 7，已知字段保持正确。未增加兼容路径。 |
| AC-05 | 两端解码器放过了版本 2、显式 0 和缺失版本 | 三类输入均返回 `UNSUPPORTED_VERSION`，优先于无效 ID。 |
| AC-06 | Go 直接返回了运行库错误。C++ 已拒绝，但测试混读了标准错误与标准输出 | Go 映射为 `MALFORMED_MESSAGE`，驱动分开读取诊断与结果。按字段定位载荷，放到末尾再截一字节，两端均拒绝，同一进程随即读回完整样例。 |
| AC-07 | 两端交付了不完整信封，辅助程序把无效 ID 当成串包 | 空或缺失请求 ID、零或缺失房间 ID 均返回 `INVALID_ENVELOPE`，优先于错误载荷。 |
| AC-08 | 解码器交付了没有预期分支的信封 | 无载荷、只有未知字段 12、请求与响应方向颠倒均返回 `UNEXPECTED_PAYLOAD`。合法分支的昵称或标题可为空。 |

### 复核方法

使用 [README 构建与测试](../../../../README.md#构建与测试)和[单独运行离线互通测试](../../../../README.md#单独运行离线互通测试)中的 PowerShell 命令。阶段测试使用 `cmake --build client/build --target unit_tests signaling_interop`、`client/build/unit_tests.exe '--gtest_filter=Signaling.*'` 和 `go test -tags interop -count=1 -v ./internal/signaling`。移除 `LIVEMESH_INTEROP_HELPER` 后互通测试按预期失败。

本机日志在 Git 忽略的 `test-results/_signaling-20261218-014414/`。按编号查看 `acNN-red*.log`、`acNN-green*.log`，AC-04 只有 `ac04*.log`。工具问题单列在下方。

- **工具链**　vcpkg 基线 `f87344ca`，宿主与目标均为 `x64-mingw-dynamic`。Protobuf `6.33.4#2`、libprotoc 33.4，Go 插件及运行库 `v1.36.12`。Go 插件直连下载超时，复用本机代理成功。临时探针放在普通目录时被 Go 扫描，将其隔离到下划线开头的证据目录后，Go 只枚举预期的三个包。上述问题均未计入行为测试红灯。
- **Go**　`go mod verify`、`go mod tidy -diff`、`go build ./...`、`go vet ./...`、`go vet -tags interop ./...` 及 `go test -count=1 ./...` 通过，信令包单测 7 项。Windows 入口输出仍为 `LiveMesh server skeleton`。设置 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 后构建全模块并核对入口产物的平台，未在 Linux 上运行。见 `final-go.log`。
- **C++**　移开旧构建目录并从 PATH 排除 Go，按 README 从空目录配置 MinGW Debug，执行 `cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。20/20 通过，原 12 个测试名全部保留，新增 8 个信令单测。客户端仍输出 `LiveMesh client started.`。见 `final-cpp.log` 和 `ctest-names.txt`。vcpkg 继续报告旧 CRT 依赖，保留基线与原始警告。
- **互通**　使用新构建的辅助程序、空临时目录及 `GOPROXY=off` 执行 README 的显式互通命令，8/8 通过。另用 `go test -tags interop -count=1 -shuffle=on -v ./internal/signaling` 验证顺序独立。见 `final-interop.log`、`shuffled.log` 和 `no-helper-final.log`。截断中文样例时 C++ 运行库可能记录 UTF-8 诊断，错误类别及后续消息均已核对。
- **自审与边界**　检查了目录索引、文档链接、两端依赖方向、生成物、错误顺序和旧入口，`openspec validate --all --strict` 与 `git diff --check` 通过。未引入旧协议别名、兼容分支或网络与媒体依赖。未实现或验证真实进房、鉴权、WebSocket 与媒体联调。
