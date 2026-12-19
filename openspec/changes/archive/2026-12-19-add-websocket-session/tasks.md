# Tasks

**状态**　2026-12-19 Accepted，开发者已验收 M1.1 本机 WebSocket 会话。可按[本轮场景](specs/websocket-session/spec.md)查阅[每项验证记录](#验证记录)，或直接[启动两个进程](../../../../README.md#本机会话演示)复查。

## 1. 建立首条连接

- [x] 1.1 AC-01、AC-14 先扩展 Go 和 C++ 描述符断言，观察缺字段或分支的失败，再按[字段表](design.md)扩展协议和生成物。核对完整字段数量、编号、类型、方向和原 10、11 分支，重生成 Go 文件无额外差异。
- [x] 1.2 AC-01 先写不带房间号的建连编解码用例，再分离共享解析与按消息校验。两端读回版本、请求 ID 和会话信息，原进房零房间号仍被拒绝，M0 八个互通场景全部复跑。
- [x] 1.3 AC-01、AC-15 接入 Go WebSocket 模块和 WinHTTP 链接，核对依赖与编译。先测本机监听、实际端口、非回环配置和端口占用，再实现就绪信号与启动错误。分别确认正确启动与非零退出，工具链失败不当行为红灯。
- [x] 1.4 AC-01 用回环测试驱动有效凭据认证、会话登记与匹配的 `Connected`。替换两个只打印后退出的入口，先让真实双进程测试缺少成功结果，再跑通一次独立的本机登录。确认客户端能停止等待并释放句柄。
- [x] 1.5 更新两端启动说明与目录索引，明确临时凭据设置和端口参数。照 README 重放 AC-01，确认缺少任一可执行文件不会被报告为成功，检查旧骨架行为已从产品路径清除。

## 2. 身份与并发

- [x] 2.1 AC-02、AC-03 先测空凭据、错误凭据、首条心跳和进房请求，分别实现拒绝与关闭。核对错误码、请求 ID 和零新增会话，补测缺失或重复的测试身份配置。
- [x] 2.2 AC-04 用可控时钟验证双方认证期限，覆盖未发消息、只发分片、控制帧以及客户端等不到回复。到期前保持等待，到期释放并记录原因。
- [x] 2.3 AC-05 先用在线甲、乙和重复登录的第三个连接复现身份冲突，再实施原子独占。确认仅第二条甲连接被关闭，查验原会话 ID 与在线数，心跳实现后复验双方保活。
- [x] 2.4 AC-06 同步两条连接争用空闲身份，重复执行，断言恰好一次成功。运行 Go 竞争检测并记录结果，若环境受限则单列未验证项。
- [x] 2.5 AC-07 测试原连接重复认证和切换身份，验证身份不变、原期限不更新、另一身份仍可登录。把单身份规则和拒绝结果写入运行说明并复测。

## 3. 心跳与释放

- [x] 3.1 AC-08 先测时钟驱动的业务心跳与回复关联，再实现 5 秒间隔。验证四轮 ID 各异、会话不变、未进房也能维持连接。补跑 AC-05 至 AC-07。
- [x] 3.2 AC-09、AC-10 分别构造空会话、串用会话与错配回复，先确认失败再补齐校验。受控对端验证 Windows 客户端不会把错配回复记成成功，另一用户保活正常。
- [x] 3.3 AC-11 两个方向分别阻断业务心跳，保留传输层控制帧。验证 15 秒边界、清理后重登和新会话 ID，补测到期前一次有效回复能刷新期限。
- [x] 3.4 AC-12 覆盖正常关闭、异常中断、写回失败和旧连接延迟清理。断言计数只减一次、新会话继续可用，更新心跳、断开及重连说明并核对示例输出。

## 4. 消息边界、停止与诊断

- [x] 4.1 AC-13 双向发送合法未知字段、刚好 65,536 字节及超限 1 字节的分片消息，再测文本与截断输入。逐项实现限长和拒绝，核对完整消息只交付一次且其他连接正常。
- [x] 4.2 AC-14 逐一覆盖版本、请求 ID、房间号、提前指定会话、方向和缺载荷，验证最先命中的错误及断开结果。同轮复查 M0 未知字段 12、100 的原始测试语义。
- [x] 4.3 AC-15 先测待认证连接和正常会话共存时停止后台，验证停止接入、取消阻塞读写和 5 秒内计数归零退出，复跑端口异常。验证两端按说明可正常退出。
- [x] 4.4 AC-16 各路径使用可识别的测试输入捕获输出。断言请求结果、连接与会话数、关闭原因可核对且敏感字段无泄漏。补全错误说明及脱敏日志示例，用实际输出交叉检查。

## 5. 独立回归与联合验收证据

- [x] 5.1 根目录执行 `go mod verify`、`go build ./...`、`go vet ./...`、`go test -count=1 ./...`、`go test -race -count=1 ./...` 和 Linux amd64 交叉构建。核对实际执行用例、平台及未验证范围。
- [x] 5.2 按 README 从空目录配置并构建 MinGW 客户端，运行 `ctest --test-dir client/build --no-tests=error --output-on-failure`。对照现有 20 项清单与新增测试，核对 RTP 回归和独立构建边界。
- [x] 5.3 独立执行 M0 显式互通测试，再按本轮 README 用真实 Go 后台和 Windows 客户端串联登录、心跳、重复拒绝、断开与重登。按 AC-01 至 AC-16 汇总双端、回环、可控时钟和进程证据，区分各层覆盖。
- [x] 5.4 自审本地差异、旧调用路径、依赖和目录索引，核对 README、架构与路线图的实际状态。执行项目级 OpenSpec 严格校验与 `git diff --check`，记录风险和未运行项。

## 验证记录

2026-12-19，Windows amd64，Go 1.26.3，MinGW g++ 16.2.0，C++20 Debug。原始记录在本机 `test-results/_ws-20261219/`，仅作复查，不纳入版本控制。下表的 AC 编号均指[本次会话场景](specs/websocket-session/spec.md)，与 M0 的同名编号分开。测试名省略包名。

### 场景与证据

| 场景 | 对应用例 | 首次观察 | 回归结果 |
| --- | --- | --- | --- |
| AC-01 | `TestSignalingContract`、`Signaling.PayloadContract`、`TestSessionRequestAC01`、`Signaling.SessionResponseAC01`、`TestConnectAC01`、`TestProcessAC01` | 旧信封只有两个分支，零房间号被进房规则拒绝。旧入口没有 READY 或登录结果。后续补测中文凭据时 Windows 窄字符读取导致登录失败 | 通过。核对 7 个分支、11 个信封字段及类型。真实进程使用英文和中文临时凭据分别登录，客户端从宽字符环境读取并转换为 UTF-8 |
| AC-02 | `TestRejectedAC02AC03`、`TestProcessLifecycleAC05AC08AC12AC16` | 升级后读到 EOF，没有关联错误 | 通过。空值、错误值均收到 AUTH_FAILED，拒绝后无新增会话 |
| AC-03 | `TestRejectedAC02AC03` | 认证前请求没有回复 | 通过。首条 Ping、合法 JoinRoom 均收到 UNAUTHENTICATED 并断开 |
| AC-04 | `TestDeadlinesAC04AC11`、`Session.AuthDeadlineAC04`、`TestBlockedClientAC04AC11`、`TestProcessIdleAC04AC11AC15AC16` | 虚拟时间推进到 1 分钟还没有 5 秒认证超时，客户端未等待 | 通过。空等、未结束的分片、仅有控制帧均不续期。时钟用例验证 5 秒边界，真实客户端约 5.04 秒退出 |
| AC-05 | `TestExclusiveAC05`、`TestProcessLifecycleAC05AC08AC12AC16` | 无法取得首个会话 | 通过。回环中甲乙在线，第三条连接收到 SESSION_IN_USE，两个原会话继续心跳。真实客户端也复现拒绝与原会话保活 |
| AC-06 | `TestConcurrentLoginAC06` | 两条竞争连接均无登录结果 | 通过。同步起跑，一次成功、一次拒绝，成功者仍能心跳，在线数为一。另以竞争检测重复 100 次 |
| AC-07 | `TestRepeatedConnectAC07`、`TestDeadlinesAC04AC11` | 连接未保留，无法复用 | 通过。同身份与切换身份均返回 ALREADY_CONNECTED，乙仍可登录。重复认证不延后到期时刻 |
| AC-08 | `Session.HeartbeatAC08`、`TestHeartbeatAC08AC09`、`TestProcessLifecycleAC05AC08AC12AC16` | 客户端未按时间发出 Ping，服务端无 Pong | 通过。时钟测试核对会话、零房间、四个请求 ID，真实客户端约 20 秒收到 ping-1 至 ping-4 四次回复 |
| AC-09 | `TestHeartbeatAC08AC09` | 无法建立可核对的双用户会话 | 通过。缺少 ID 和串用乙的 ID 均只断开甲，乙的心跳仍成功 |
| AC-10 | `Session.MismatchAC10`、`TestClientAC10` | 占位客户端未处理错配回复，仍正常退出 | 通过。受控对端分别错配建连请求、心跳请求和会话，Windows 客户端报 CORRELATION_MISMATCH，不计入成功 |
| AC-11 | `Session.SilenceAC11`、`Session.NoReplayAC11`、`TestDeadlinesAC04AC11`、`TestBlockedClientAC04AC11`、`TestProcessIdleAC04AC11AC15AC16` | 初始时钟实现没有业务超时，两端均缺少预期退出原因 | 通过。14 秒时的有效保活把到期推至 29 秒，重复回复被拒。双向单独阻断业务心跳、保留控制帧，服务端超时后乙仍在线，甲重新认证得到新 ID。真实客户端约 15.03 秒退出 |
| AC-12 | `TestReconnectAC12`、`TestWriteFailureAC12AC16`、`TestProcessLifecycleAC05AC08AC12AC16` | 登录后写回失败未走释放流程 | 通过。正常退出和中断均可重登，重放旧清理不会删除新会话。写失败用注入的传输错误验证，真实进程覆盖正常关闭与立即重登 |
| AC-13 | `TestLimitsAC13AC14`、`TestClientLimitsAC13AC14` | 初始客户端不处理消息。Go 侧补测时限长及拒绝已生效 | 通过。双方分片传输含普通未知字段的 65,536 字节消息，交付一次。65,537 字节、文本、截断均按预期关闭，其他连接继续工作 |
| AC-14 | `TestLimitsAC13AC14`、`TestClientLimitsAC13AC14`、`TestInteropAC08` | 旧客户端没有校验回复，Go 的连接级反例在解码器拆分后首次运行已通过 | 通过。逐项核对版本、请求 ID、房间、会话、方向与缺载荷。离线未知字段 12、100 仍未占用 |
| AC-15 | `TestListenAC15`、`TestStopAC15`、`TestProcessAC15`、`TestProcessIdleAC04AC11AC15AC16` | 可监听通配地址，旧入口无启动错误。最初停机提前返回，未等待已升级连接 | 通过。无效地址、占用端口、缺少或重复配置非零退出且无 READY。待认证与活跃连接同时存在时停止接入，5 秒内退出，最终两项计数均为零 |
| AC-16 | `TestRedactionAC16`、`TestWriteFailureAC12AC16`、上述两组生命周期进程测试 | 请求 ID 内嵌凭据或会话 ID 时被原样打印，客户端拒绝信息缺失关联 ID | 通过。捕获登录、拒绝、心跳、写失败、超时及停机输出，核对请求、连接、计数和已知敏感值。客户端只回显已关联的本地请求 ID 和已知错误码 |

### 复查顺序与命令

1. 从[协议定义](../../../../shared/protobuf/client/v1/signaling.proto)读到 [Go 请求校验](../../../../server/internal/signaling/codec.go)和 [C++ 回复校验](../../../../client/libs/signaling/src/codec.cpp)，再看[后台会话](../../../../server/internal/gateway/session.go)、[网关停机](../../../../server/internal/gateway/server.go)、[客户端时钟](../../../../client/libs/session/src/session.cpp)和 [WinHTTP 收发](../../../../client/libs/session/src/client.cpp)。[进程测试](../../../../server/process_test.go)把两个入口串起来。共享解析保留独立的进房和会话校验，避免给建连请求填假房间号。已移除旧启动输出，无兼容开关。
2. 首次失败见 `ac01-contract-red.log`、`cpp-contract-red.log`、`req-red.log`、`response-red.log`、`listen-red.log`、`process-red.log`、`upgrade-red.log`、`login-red.log`、`lifetime-red.log`、`client-test-red.log`、`peer-red.log`、`client-edge-red.log`、`stop-red.log`、`diag-red.log` 与 `unicode.log`。多项初测因同一条基础路径尚未实现而失败，后续分别复测。未将工具链错误或已通过的补充检查计作行为失败。
3. 根目录执行下列命令。先按 [README](../../../../README.md#构建与测试) 设置 MinGW 路径。本机默认 C 编译器路径不可用，竞争检测仅在当前 PowerShell 进程指定 GCC。Go 普通测试共 22 个顶层用例，网关 14 个、信令 8 个。竞争检测、静态检查、模块校验均通过。见 `final-go-verbose.log`、`final-race.log`、`final-stress.log` 和 `final-vet-tags.log`。

```powershell
$env:CC = 'gcc'
$env:CXX = 'g++'
go mod verify
go mod tidy -diff
go build ./...
go vet ./...
go vet -tags 'sessiontest,interop' ./...
go test -count=1 ./...
go test -race -count=1 ./...
go test -race -count=100 -run 'TestConcurrentLoginAC06|TestStopAC15|TestReconnectAC12' ./internal/gateway
```

4. 在单独终端设置 `$env:GOOS='linux'`、`$env:GOARCH='amd64'`、`$env:CGO_ENABLED='0'` 后执行 `go build ./...` 和 `go build -o ./test-results/_ws-20261219/livemesh-linux ./cmd/livemesh`。交叉构建通过，核对 ELF64 x86-64 文件头，未在 Linux 上运行。
5. 按 [README 的生成命令](../../../../README.md#重生成-go-类型)重生成 Go 文件，SHA-256 与 `proto-hash.log` 一致。在空的 `test-results/_ws-20261219/fresh` 复用 README 的 MinGW Debug 配置步骤。再在标准路径执行 `cmake --build client/build` 和 `ctest --test-dir client/build --no-tests=error --output-on-failure`。两处 27/27，逐名对照保留原 20 项，新增 1 项会话回复和 6 项客户端会话测试。见 `fresh-retest.log`、`final-ctest.log`。
6. 先按[离线互通说明](../../../../README.md#单独运行离线互通测试)构建辅助程序，执行 `go test -tags interop -count=1 -v -run '^TestInterop' ./internal/signaling`，8/8 通过。M0 AC-06 故意构造非法 UTF-8，Protobuf 将诊断写到标准错误，实际拒绝结果符合预期。见 `final-cross.log`。
7. 按[进程验证说明](../../../../README.md#自动验证本机会话)构建后台及客户端，执行 `go test -tags sessiontest -count=1 -timeout 120s -v ./cmd/livemesh`。7 组顶层测试通过，约 46.5 秒。包含两个产品入口、Go 测试连接与受控服务端。分别清空两个程序的路径后 `TestProcessAC01` 均按预期失败。见 `final-session.log`、`server-missing.log` 和 `client-missing.log`。

8. 补跑 `go test -race -tags sessiontest -count=1 -timeout 150s -v ./cmd/livemesh` 检查 Go 测试驱动和受控对端，7 组通过。另在独立 Windows 控制台中为两个产品进程分别发送控制事件。启用 Ctrl+C 后两端均在 1 秒内正常退出，后台归零。启动器屏蔽 Ctrl+C 时两端会继承该设置，初测超时。保持屏蔽并改发 Ctrl+Break，同样正常退出。见 `tagged-race.log`、`console-second.log` 和 `console-break.log`。

9. 从当前进程的 PATH 移除 Go，确认找不到 `go`，将 README 的构建目录替换为新的 `test-results/_ws-20261219/independent`，重新配置、构建并执行 CTest，27/27 通过。见 `independent-config.log`、`independent-build.log` 和 `independent-ctest.log`。
10. 自审核对协议、入口、依赖、索引与旧调用，Go WebSocket 依赖固定为 `github.com/coder/websocket v1.8.17`。项目本地 OpenSpec 执行 `validate --all --strict`，活动变更和现行规格均通过。`git diff --check` 通过，Git 提示部分文件下次检出时转换为 CRLF。另查未跟踪文件、目录索引及文档内链。M0 现行规格与归档内容一致。

### 限制与验收

- 本机单进程、两个临时身份、回环明文通信。进程重启即丢失会话。WinHTTP 依赖 Windows，回调持有缓冲区直至句柄关闭通知，详见 [WinHttpCloseHandle](https://learn.microsoft.com/en-us/windows/win32/api/winhttp/nf-winhttp-winhttpclosehandle)。
- 自动化覆盖客户端按登录或心跳次数退出、后台标准输入停机、控制事件和上下文取消。未做长时间资源泄漏测量或压力容量测试。未验证生产账号、跨实例、真实进房、推拉流或 StreamRelay 联调。
- vcpkg 对 gtest、abseil、protobuf 的 MinGW DLL 继续报告旧版 CRT 依赖。保留当前基线与原始警告，未更换工具链或屏蔽检查。
- 2026-12-19 开发者在技术验证通过后明确回复「已验收」。验收范围为本机 WebSocket 会话的 6 项要求、AC-01 至 AC-16，覆盖登录、身份独占、心跳、断开回收、消息边界与进程诊断。

## Workflow follow-up

- 2026-12-19 已将 6 项要求、16 个场景同步为 [websocket-session 正式规格](../../../specs/websocket-session/spec.md)并归档。M0 离线互通规格保持不变。
- Git 提交和推送另行授权。
