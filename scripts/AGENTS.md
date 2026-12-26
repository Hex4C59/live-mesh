# AGENTS.md (`scripts/`)

本机开发、构建与隔离集成测试的一键 PowerShell 7 辅助脚本，封装本机工具链路径与环境变量传递。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `paths.ps1` | 文件 | 两个脚本共用的进程级缓存、工具链与输出目录，`CACHE_ROOT` 默认 `E:\Cache` |
| `dev.ps1` | 文件 | `doctor` 工具体检、`build` 构建后台、压测工具与客户端、`test` Go/CTest 回归（`-Race` 自动切 MinGW gcc）、`interop` 8 项离线互通、`gen-proto` 重生成 Go 类型 |
| `itest.ps1` | 文件 | 通过 WSL `pg_virtualenv` 起一次性 PostgreSQL（可选 `-WithRedis` 临时 Redis），配置 `WSLENV` 和 MinGW DLL 路径，以独立参数调用 Windows `go.exe` 跑标签测试，成功或失败均清理临时服务 |

## 模块约束

- 仅封装调用方式与进程级环境变量，不修改 Go/C++ 业务源码、不启用生产兼容开关、不连接或清理日常演示数据库。
- 脚本只结束自己启动的子进程（临时 PG 集群、临时 Redis），不得按端口杀进程或重启用户服务。
- 新增脚本文件必须同步更新本表。
