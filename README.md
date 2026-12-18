# LiveMesh

**分布式实时互动直播应用**　目标是用 Go 处理直播间、场次、权限、长连接和高并发互动，用 C/C++ 开发 Windows 主播端与观众端。客户端直接连接外部媒体服务，音视频数据不经过业务后台。

> **当前状态**　M1.1 [本机登录与心跳](#本机会话演示)已于 2026-12-19 验收，详见[正式规格](openspec/specs/websocket-session/spec.md)和[验证记录](openspec/changes/archive/2026-12-19-add-websocket-session/tasks.md#验证记录)。已有 RTP 包头读写库和[离线业务信令互通测试](#单独运行离线互通测试)。房间业务和推拉流尚未实现。

[工程基线](docs/baseline.md) · [开发制度](docs/development.md) · [系统架构与交互时序](ARCHITECTURE.md) · [目标目录](ARCHITECTURE.md#目标目录) · [业务信令](ARCHITECTURE.md#协议清单) · [分阶段路线图](ROADMAP.md)

**近期目标**　[M1.2 房间与成员管理](ROADMAP.md#m1-业务闭环)将让已登录的主播和观众进入同一房间，在两个窗口看到一致的成员变化。[Windows 客户端](ROADMAP.md#windows-客户端)的本机预览可独立推进。[产品交付节点](ROADMAP.md#产品交付节点)分别列出模拟业务与真实音视频的验收条件。

**学习资料**　[我的学习问答](docs/qa/README.md) · [Protobuf 与跨语言通信](docs/protobuf-notes.md) · [C++ 语法](docs/cpp-notes.md)

## Go 后台

本机预置两个独立测试用户。使用同一身份再次连接会收到 `SESSION_IN_USE`，原连接保留。已认证的连接再次发出建连请求会收到 `ALREADY_CONNECTED`，身份不变。用户退出或心跳超时后才可重新登录。

从仓库根目录使用 Go 1.26 或更高版本，无需安装 CMake、MinGW 或 StreamRelay。

```sh
go build ./...
go test ./...
```

[后台入口](cmd/livemesh/main.go)启动时需要两份临时凭据，见下方演示。[业务信令测试](internal/signaling/)使用已生成的 Go 类型，普通构建与单测无需运行 protoc 或启动 C++ 程序。

## 系统边界

| 组成 | 职责 |
| --- | --- |
| Go 业务后台 | WebSocket 会话、房间与麦位、开关播、业务权限、互动、榜单、跨实例路由 |
| Windows 客户端 | 采集、编解码、推拉流、播放和渲染 |
| 外部媒体服务 | 媒体接入与鉴权执行、节点调度、转发和分发。按需选用 RTC 服务 |

**独立开发**　模拟适配器提供确定的授权、拒绝、超时和断流结果。房间与互动验证无需安装媒体服务器。模拟模式不传输真实音视频。

**可选联调**　StreamRelay 是可替换的媒体服务。先按其实际能力验证单路直播。实时连麦要求外部 RTC 支持，媒体服务器内部协议与节点拓扑不进入业务逻辑。

以下构建说明适用于独立的 C++ 工程。服务端转发练习已移出构建。

## Windows 客户端（C++20）

- **编辑器**：Visual Studio Code，安装 C/C++（`ms-vscode.cpptools`）与 CMake Tools（`ms-vscode.cmake-tools`）扩展。
- **编译器** 使用 MSYS2 MINGW64 的 GCC，`g++` 需支持 C++20。
- **构建工具**：CMake >= 3.20、Ninja 或 MinGW Makefiles（CMake Tools 中选择 GCC 工具链）。
- [vcpkg](https://github.com/microsoft/vcpkg) 使用 `x64-mingw-dynamic`。准备好清单所需的 Git 基线及 vcpkg 可执行文件。

### 安装构建工具（MSYS2）

`cmake` 与 `ninja` 装到 MSYS2 的 `mingw64` 仓库，与 `g++` 同源：

```bash
pacman -S --needed mingw-w64-x86_64-gcc mingw-w64-x86_64-cmake mingw-w64-x86_64-ninja
```

验证：`cmake --version`（>= 3.20）、`ninja --version`。两者应位于 `D:\Dev\Toolchains\MSYS2\mingw64\bin\`。

### 构建与测试

在仓库根目录的 PowerShell 中运行。按实际安装位置调整前两行，只影响当前终端。首次配置使用空的 `client/build/`，迁移工程或切换工具链后先移开旧构建目录。

```powershell
$env:VCPKG_ROOT = 'D:\Dev\Toolchains\vcpkg'
$mingw = 'D:/Dev/Toolchains/MSYS2/mingw64/bin'
$env:Path = "$mingw;$env:Path"
cmake -S client -B client/build -G Ninja "-DCMAKE_CXX_COMPILER=$mingw/g++.exe" -DCMAKE_BUILD_TYPE=Debug
cmake --build client/build
ctest --test-dir client/build --no-tests=error --output-on-failure
```

[`client/CMakeLists.txt`](client/CMakeLists.txt) 首次配置从 `VCPKG_ROOT` 选择工具链。宿主工具和目标库默认都用 `x64-mingw-dynamic`。CTest 覆盖 1 项构建冒烟、11 项 RTP 测试、9 项信令测试和 6 项会话测试。客户端的 WebSocket 传输使用系统 WinHTTP。目录索引见 [AGENTS.md](AGENTS.md)。

## 本机会话演示

在仓库根目录打开两个 PowerShell 7.1 或更高版本的终端。只用临时测试值，别复用实际账号或密钥。传输为本机明文 WebSocket，服务端只绑定 `127.0.0.1`，拒绝浏览器 Origin。两端都不需要房间或媒体服务。

**终端一 · Go 后台**　输入两个不同的临时测试值，分别绑定身份 A 和 B。下面的 `Read-Host` 在当前终端读取输入，不把凭据放进命令行。

```powershell
$env:LIVEMESH_TOKEN_A = Read-Host '临时测试值 A' -MaskInput
$env:LIVEMESH_TOKEN_B = Read-Host '临时测试值 B' -MaskInput
go build -o ./out/livemesh.exe ./cmd/livemesh
if ($LASTEXITCODE) { throw '后台构建失败' }
.\out\livemesh.exe -listen 127.0.0.1:8787
```

看到 `READY ws://127.0.0.1:8787/ws` 后再启动客户端。端口被占用时可改用 `-listen 127.0.0.1:0`，把实际输出的端点传给客户端。缺少凭据、凭据相同、地址非法或监听失败会以 `START_FAILED` 非零退出。

**终端二 · Windows 客户端**　完成上面的 CMake 构建后，输入和 A 相同的测试值。

```powershell
$env:Path = "D:/Dev/Toolchains/MSYS2/mingw64/bin;$env:Path"
$env:LIVEMESH_TOKEN = Read-Host '临时测试值 A' -MaskInput
.\client\build\live_mesh_client.exe --endpoint ws://127.0.0.1:8787/ws --heartbeats 4
```

正常输出依次是 `CONNECTED connect-1`、`PONG ping-1` 至 `PONG ping-4` 和 `CLOSED`，约 20 秒。省略 `--heartbeats` 会持续运行，设为 0 则登录后退出。

在各自的前台终端按 Ctrl+C 退出。如果启动器屏蔽了 Ctrl+C，Windows 下可用 Ctrl+Break。自动化测试用后台参数 `-stdin-stop`，向标准输入写入一个字节或关闭输入即可请求停机。

- 复现重复登录时，让 A 持续运行。在第三个终端重复客户端步骤，填入同一测试值。第二个进程非零退出并显示 `DISCONNECTED SESSION_IN_USE connect-1`。原客户端继续收到心跳。改填 B 的值可以同时在线。等后台记录 A 已释放后，A 可重新登录并获得新会话。
- 后台每行输出一条 JSON 事件。用 `connection` 区分连接，在同一连接内用 `request_id` 对应请求。下面是拒绝第二条连接后的字段节选，仍有一条连接和一个会话。停机时 `STOPPED` 的两项计数均为零。日志省略凭据、完整会话 ID、原始数据及过长或包含敏感字段的请求 ID。

```json
{"connection":2,"request_id":"connect-1","result":"SESSION_IN_USE","connections":1,"sessions":1}
```

| 结果 | 触发条件与处理 |
| --- | --- |
| `AUTH_FAILED`、`UNAUTHENTICATED` | 凭据无效或认证前请求其他操作，拒绝后断开 |
| `SESSION_IN_USE`、`ALREADY_CONNECTED` | 新连接争用身份则拒绝新连接。原连接再次认证只返回错误，不切换身份或续期 |
| `AUTH_TIMEOUT`、`HEARTBEAT_TIMEOUT` | 认证等待满 5 秒或已登录后 15 秒没有有效业务保活，关闭连接。客户端每 5 秒发一次 Ping，传输层控制帧不续期 |
| `INVALID_SESSION`、`CORRELATION_MISMATCH` | 心跳缺少或串用会话，或回复与待答请求不匹配，断开后需重新登录 |
| `UNSUPPORTED_DATA`、`MESSAGE_TOO_LARGE`、`MALFORMED_MESSAGE` | 只接收完整的二进制消息，含全部分片最多 65,536 字节，拒绝文本、超限或损坏的消息 |
| `UNSUPPORTED_VERSION`、`INVALID_ENVELOPE`、`UNEXPECTED_PAYLOAD` | 拒绝非 v1、空请求 ID、会话消息携带房间号、首次请求自带会话、载荷缺失或方向错误，只关闭出错连接 |

### 自动验证本机会话

在已配置 MinGW 路径的终端执行。测试自备临时凭据和随机回环端口，启动真实进程及受控对端，普通 Go 测试和 CTest 不启动对端。两个可执行文件都必须存在。

```powershell
go build -o ./out/livemesh.exe ./cmd/livemesh
if ($LASTEXITCODE) { throw '后台构建失败' }
cmake --build client/build
if ($LASTEXITCODE) { throw '客户端构建失败' }
$env:LIVEMESH_SERVER = (Resolve-Path './out/livemesh.exe' -ErrorAction Stop).Path
$env:LIVEMESH_CLIENT = (Resolve-Path './client/build/live_mesh_client.exe' -ErrorAction Stop).Path
go test -tags sessiontest -count=1 -timeout 120s -v ./cmd/livemesh
if ($LASTEXITCODE) { throw '本机会话验证失败' }
```

## Protobuf 业务信令

M0 已于 2026-12-19 验收。[现行规格](openspec/specs/signaling/spec.md)与[归档证据](openspec/changes/archive/2026-12-19-add-signaling-protobuf/tasks.md#验证记录)覆盖离线互读、请求关联和拒绝条件。

两端使用同一份 [signaling.proto](proto/client/v1/signaling.proto)。CMake 通过 vcpkg 基线中的 Protobuf `6.33.4#2` 自动生成 C++ 文件到 `client/build/`，无需 Go。Go 生成文件 [signaling.pb.go](gen/go/client/v1/signaling.pb.go) 随源码维护。

以下规则适用于离线进房样例。每条消息是一个原始二进制 `Envelope`。Go 接收 `JoinRoom`，C++ 接收 `Joined`。两端只交付通过全部检查的消息，按下表顺序返回首个错误。已知载荷可与合法的未知普通字段共存。

| 顺序 | 拒绝条件 | 结果 |
| --- | --- | --- |
| 1 | 无法完整解析 | `MALFORMED_MESSAGE` |
| 2 | 版本缺失或不为 1 | `UNSUPPORTED_VERSION` |
| 3 | 请求 ID 为空或房间 ID 为零，包括缺失 | `INVALID_ENVELOPE` |
| 4 | 没有本方向预期的载荷 | `UNEXPECTED_PAYLOAD` |

两条合法消息之间的 ID 比对仅用于互通测试。任一 ID 不匹配时报告 `CORRELATION_MISMATCH`。

### 重生成 Go 类型

仅在修改协议或核对生成结果时需要。完成上面的客户端配置后，在仓库根目录的 PowerShell 终端运行。以下命令只为当前终端设置插件路径。核对 protoc 为 `libprotoc 33.4`，插件和 Go 运行库均为 `v1.36.12`。

```powershell
$env:GOBIN = Join-Path $PWD '.agents/bin'
$env:Path = "$env:GOBIN;$env:Path"
go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.12
$protoc = './client/build/vcpkg_installed/x64-mingw-dynamic/tools/protobuf/protoc.exe'
& $protoc --version
protoc-gen-go --version
go list -m google.golang.org/protobuf
& $protoc -I proto --go_out=. '--go_opt=module=github.com/Hex4C59/live-mesh' proto/client/v1/signaling.proto
go test -count=1 ./internal/signaling
```

核对生成差异，连同协议源文件一起维护。单独修改生成文件会在下次生成时被覆盖。

### 单独运行离线互通测试

在同一终端完成客户端配置后，从仓库根目录执行。每次使用新的临时目录，C++ 写出 `JoinRoom`，Go 读取并回写合成的 `Joined`，C++ 读回并检查标题、请求 ID 和房间 ID。测试辅助程序只在显式构建时生成。

```powershell
cmake --build client/build --target signaling_interop
if ($LASTEXITCODE) { throw '互通辅助程序构建失败' }
$env:LIVEMESH_INTEROP_HELPER = (Resolve-Path './client/build/signaling_interop.exe').Path
$results = go test -tags interop -count=1 -v -run '^TestInterop' ./internal/signaling
$results
if ($LASTEXITCODE -or ($results -match '^--- PASS: TestInteropAC0[1-8] ').Count -ne 8) { throw '互通用例失败或未执行完整' }
```

普通 Go 单测和 CTest 分别在各自语言内运行。上述互通测试通过临时文件交换两端的进房样例。它不连接网络、不创建房间，也不代表媒体联调。
