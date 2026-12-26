# AGENTS.md (`server/acceptance/`)

按被测能力分组的 LiveMesh Go 后台黑盒验收测试。测试只通过公开 WebSocket/Protobuf 协议和真实 `livemesh.exe` / `live_mesh_client.exe` 进程验证行为，不导入业务内部包的真值。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与测试分组约定 |
| [`process/`](process/AGENTS.md) | 目录 | 进程启动、连接与会话生命周期、限流、身份与脱敏（`sessiontest`） |
| [`room/`](room/AGENTS.md) | 目录 | 房间成员、资料查询、缓存与启动快照（`sessiontest` / `cachetest && sessiontest`） |
| [`live/`](live/AGENTS.md) | 目录 | 开关播与观看授权、断线换发与撤权（`sessiontest`） |
| [`mic/`](mic/AGENTS.md) | 目录 | 嘉宾麦位、弹幕与点赞（`sessiontest`） |
| [`rank/`](rank/AGENTS.md) | 目录 | 本场互动榜、场次热度榜与热点房间保护（`cachetest && sessiontest`） |
| [`recovery/`](recovery/AGENTS.md) | 目录 | 断线恢复、多实例路由、M4 可观测性与压测联调（`sessiontest`） |
| [`admin/`](admin/AGENTS.md) | 目录 | 离线维护命令（`room init/show/rename`）、持久资料与缓存失效（`dbtest` / `cachetest && dbtest`） |
| [`media/`](media/AGENTS.md) | 目录 | StreamRelay 真实 RTC 麦位与 RTP 转发双项目联调（`rtc_it`） |

## 模块约束

- 每个子目录是一个独立 Go 测试包（`package <目录名>`），共享的进程/WS/数据库夹具通过 dot-import 引入 `server/internal/processtest`。
- 保留既有 build tag 划分：`sessiontest`、`cachetest && sessiontest`、`dbtest`、`cachetest && dbtest`、`rtc_it`。默认 `go test ./...` 不执行这些测试。
- 需要外部环境的测试通过 `LIVEMESH_SERVER`、`LIVEMESH_CLIENT`、`LIVEMESH_TEST_DATABASE_URL`、`LIVEMESH_TEST_REDIS_URL` 读取配置，缺失时显式失败而非跳过。
- 新增测试放入对应能力的包；跨包共享的夹具只加到 `server/internal/processtest`，不在各包复制一份。
- 运行示例：`go test -tags sessiontest -count=1 -timeout 240s ./server/acceptance/...`、`go test -tags dbtest -count=1 ./server/acceptance/...`。
- **WSL2 空闲回收陷阱**：本机 PostgreSQL 和 Redis 跑在 WSL2 Ubuntu 中。WSL 默认在没有 Windows 客户端连接持续挂着时约 60 秒自动关闭 VM，造成测试中 `127.0.0.1:5432`/`6379` 间歇性超时。跑套件前先从 PowerShell 另开一个前台窗口执行 `wsl`（或在另一个终端运行 `wsl -e sleep 1800` 并最后停止）保持 VM 常驻；在 WSL 内用 `nohup ... &` 无效（外层 `wsl` 退出后 systemd 会回收后台进程）。
- 优先在仓库根运行 `pwsh -NoProfile -File scripts/itest.ps1 -Tags sessiontest -WithRedis`。手动验收先用 `scripts/dev.ps1 build` 构建并将 MinGW bin 加入 PATH。M4 另需设置 `LIVEMESH_LOADGEN`、`LIVEMESH_TEST_RESULTS`（已有的绝对目录）；多实例场景需隔离 Redis。
  - `sessiontest`：`LIVEMESH_SERVER`、`LIVEMESH_CLIENT` 指向两个可执行文件，`LIVEMESH_TEST_DATABASE_URL` 指向独立测试库。
  - `sessiontest,cachetest`：另设 `LIVEMESH_TEST_REDIS_URL=redis://127.0.0.1:6379/0`。
  - `dbtest`：仅 `server/acceptance/admin` 需要 `dbtest` 标签（其 `TestMain` 提供离线命令子进程）。
  - `rtc_it`：需 `LIVEMESH_TEST_DATABASE_URL`（或原 `LIVEMESH_DATABASE_URL`，仅隔离回环测试库）、`LIVEMESH_SR_WSL_DIR`、`LIVEMESH_SR_WSL_BIN`（Linux 绝对路径），以及 Windows 后台与客户端的环境变量。在 Git Bash 中直接传递 Linux 路径时使用 `MSYS_NO_PATHCONV=1`。
