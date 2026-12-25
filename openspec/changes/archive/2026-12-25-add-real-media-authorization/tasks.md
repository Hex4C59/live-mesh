# Tasks: 真实媒体授权与撤权（LiveMesh）

## 1. StreamRelay 适配器控制面与票据管理（AC-119, AC-122, AC-128）

- [x] 红灯：新增 `server/internal/adapters/streamrelay_control_test.go`，用可控 HTTP 桩覆盖票据登记、URL 附加 token、控制接口错误与撤权边界；运行并核对失败原因（编译失败确认）
- [x] 绿灯：扩展 `adapters.StreamRelay` 配置（`--media-control-url`、`--media-control-token` 及环境变量）、票据生成与本地映射表、最小 HTTP 控制客户端
- [x] 重构回归：票据状态收敛到 `Run` 局部状态、轮询独立 goroutine 响应取消，`go test -race` 与全量 `go test ./...` 通过

## 2. 发布授权与真实就绪（AC-119, AC-120, AC-121, AC-128）

- [x] 红灯：补充 `Publish` 的 `Granted`→轮询→`Ready`/`PublishDenied` 测试，覆盖无推流超时、控制接口失败与 `ctx` 取消
- [x] 绿灯：实现发布票据登记、500 ms（默认）状态轮询与终态事件投递，确保 `Granted` 不带 `Ready` 且轮询不阻塞 `RevokeLive`
- [x] 重构回归：复核 actor 现有相位与相关性保护，`room` 包与全量 Go 测试通过

## 3. 观看授权、换发与撤权（AC-122, AC-123, AC-124, AC-125, AC-128）

- [x] 红灯：补充 `RequestWatch`、`RenewWatch`、`RevokeWatch`、`RevokeLive` 测试，覆盖票据换发、旧票据撤销、整场撤销、重复撤销与上游错误
- [x] 绿灯：实现观看票据登记/换发与按场次/单票据撤销，按上游结果返回 `Revoked`/`RevokeDenied`
- [x] 重构回归：核对 `REVOKE_DENIED` 记录路径与关播单 `RevokeLive` 派发，`watch`/`room` 测试通过

## 4. 客户端会话层与媒体桥（AC-126, AC-127）

- [x] 红灯：在 `client/tests/live_test.cpp`、`watch_test.cpp`、`media_bridge_test.cpp`、`streaming_test.cpp` 中补充 access 透传、下发 URL 优先、脱敏输出与 401/403 停止重连断言并确认编译红灯
- [x] 绿灯：会话层透传 `PublishAccess.access` 与 `WatchChanged.access`；媒体桥增加 `use_access_urls`（命令行 `--auto-access`）优先使用下发 URL；`streaming_cli.cpp`、`media_control_ui.cpp` 与 `console.cpp` 脱敏并输出 `ACCESS_GRANTED`；`http_flv_player.cpp` 对 `401`/`403` 停止退避重连并回调 `AuthFailed`
- [x] 重构回归：保留 `--auto-publish-base`/`--auto-play-base` 显式模拟配置，复跑全部客户端单测（116/116 通过）

## 5. 全量回归与文档（AC-129, AC-130）

- [x] 执行 `go build ./...`、`go test ./...`、`cmake --build client/build`、`ctest --test-dir client/build --output-on-failure`
- [x] 更新 `README.md`、`ARCHITECTURE.md`、`ROADMAP.md`、`server/AGENTS.md`、`client/AGENTS.md` 及相关子目录 `AGENTS.md`、活动变更说明
- [x] 双项目技术联调：StreamRelay 鉴权模式（WSL）+ Go 后台 `--media-provider=streamrelay` + 两个 Windows 客户端 `--auto-access`，完成 `AC-119`/`AC-120`/`AC-124`/`AC-125`/`AC-126`/`AC-127`/`AC-130` 实测留证（见下方验证记录）；与 `mock` 验收分开记录
- [x] 自审：检查凭据不进入日志、历史、公开消息与测试输出；核对无跨项目源码引用

## 验证记录（技术验证，待开发者验收）

- **StreamRelay 侧**：Linux（WSL Ubuntu 24.04，g++ 13.3.0）Debug 构建，CTest 74/74 通过（含 `access_control_tests` 与 `access_process_lifecycle` 进程级真实 socket 测试）。修复了控制接口非阻塞 fd 读取 `EAGAIN`、跨进程时钟改用 Unix epoch 毫秒、控制端口绑定失败非零退出，以及联调中发现的 `GopCache` 音频时间戳超前导致视频 GOP 误失效问题（仅跟踪视频时间线回退）。
- **LiveMesh Go 侧**：`go build ./...`、`go vet ./...`、`go vet -tags=sessiontest ./server`、`go test ./...` 全绿；`go test -race`（CC 指定 MSYS2 gcc）适配器与 server 包通过。
- **客户端侧**：`cmake --build client/build` 零警告（`-Werror`），`ctest --test-dir client/build --output-on-failure` 116/116 通过。
- **双项目真实联调（`AC-130` 技术验证）**：
  - 环境：Go 1.27.0（本机）、Windows `live_mesh_client.exe`（MSYS2 g++ 16.2.0 + MF H.264/AAC 合成源）、WSL2 Ubuntu 24.04 mirrored 网络、PostgreSQL 16 独立联调库 `livemesh_auth_it`（未触碰 `livemesh_test` 与既有演示库）、StreamRelay 以 `--rtmp --port 1936 --http-port 8081 --control-port 1985` 开启鉴权，Go 后台以 `--media-provider=streamrelay` 运行。
  - 复现脚本：`test-results/real_media_auth_demo.py`（证据输出于 `test-results/real_media_auth_demo/`）。
  - 实测结果：
    - 两个 Windows 客户端以 `--auto-access` 进房，主播 `start` 后收到 `ACCESS_GRANTED` 并自动推流；`PREPARING` 阶段未提前进 `LIVE`，真实推流就绪后轮询到 `ready=true` 进入 `LIVE`（`L1`，`gen=1`）。
    - 观众自动收到 `WATCH W1 L1 GRANTED` 并拉流解码（`PLAY_STATS connected=1 ... vdec=72`），StreamRelay 控制接口显示 `publishing=true, ready=true, subscribers=1`。
    - 观众 `leave 1001` 触发 `REVOKE_WATCH`（`SUCCEEDED`），仅该观众退订（`subscribers` 1→0，主播 `publishing` 保持 `true`）；重新 `join 1001` 后换发新票据并重新观看（`subscribers` 0→1）。
    - 主播 `stop L1` 触发单个 `REVOKE_LIVE`（`SUCCEEDED`），StreamRelay 关闭发布与全部观看连接（`publishing=false, generation=0, ready=false, subscribers=0`）；旧票据重连被 StreamRelay 以 `403` 拒绝，客户端播放器触发 `PLAY_AUTH_FAILED status=403` 并停止自动重连，无伪造撤权。
    - 脱敏核查：客户端与 Go 日志不含 `X-Control-Token` 值、不含 `token=` 查询参数，也无 `MOCK_ACCESS_GRANTED` 字样。
  - 未覆盖/限制：
    - `sessiontest` 标签进程测试在本机默认环境下需要显式 `LIVEMESH_DATABASE_URL` 等配置，本次未执行整套 `sessiontest` 套件（仅完成编译与 vet 检查，并将断言更新为 `ACCESS_GRANTED`）。
    - StreamRelay 重启后内存票据不持久化，重登恢复后的媒体票据需重新签发。
    - RTC 连麦不在范围，`RequestMic` 仍回 `MicDenied`。

## 验证与验收边界

- 自动验证：Go 与客户端全量测试、可控 HTTP 桩下的适配器行为、脱敏断言。
- 人工验证：上述双项目联调记录供开发者验收，须人工验收通过后才同步现行规格与归档。
- 开发者验收与归档不列为自动完成任务；验收通过前不同步现行规格或归档。
