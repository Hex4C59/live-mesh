# LiveMesh 工程基线

2026-12-18 在 Windows amd64 上复核了从 `3ff2c3b` 迁移后的工程。验证使用临时 Git 索引导出的文件、新的 Go 构建缓存和空的 CMake 构建目录。vcpkg 使用本机的工具链和包缓存。原有可执行文件、旧构建目录和本地工具均不进入版本库。

## 验证范围

| 检查项 | 实测结果 |
| --- | --- |
| Go 1.26.3 | Windows 构建、`go vet ./...`、模块校验和入口启动通过。入口打印 `LiveMesh server skeleton` 后正常退出。 |
| Go 测试 | `go test -count=1 ./...` 返回 `[no test files]`，尚无 Go 自动化用例。 |
| Linux amd64 | 关闭 CGO 后交叉编译成功，核对了可执行文件的目标平台，未在 Linux 上运行。 |
| C++20 Debug | MinGW GCC 16.2.0、CMake 4.5.1、Ninja 1.13.2，启用编译警告视为错误。客户端打印 `LiveMesh client started.` 后正常退出。 |
| GoogleTest 1.17.0 | CTest 发现并通过 12 项，跳过 0 项。1 项构建冒烟、6 项 RTP 解析、5 项 RTP 序列化，名称与客户端迁移前的清单一致。 |
| OpenSpec 2.4.1 | 能识别项目根目录并读取配置。活动变更和现行规格均为 0，严格校验无业务条目可检查。 |

**已知警告**　vcpkg 基线 `f87344ca` 的 `x64-mingw-dynamic` 在构建 GoogleTest 时报告旧版 CRT 依赖。检查 DLL 导入表确认使用了 `msvcrt.dll`。本轮保留既有工具链和诊断，未验证其他运行库组合。

**验收边界**　两个程序仍是启动骨架。Go 与 C++ 的 Protobuf 互读仍为 [M0 待验收项](../ROADMAP.md)。本轮未验证网络服务、房间业务、真实媒体或 StreamRelay 联调。

## 如何复核

从干净检出的仓库根目录按 [README](../README.md) 配置构建环境。运行 Go 命令时检查 `gofmt -l cmd` 没有输出。仓库通过 `.gitattributes` 固定 Go 文件使用 LF，避免 Windows 自动转换行尾造成格式差异。

```powershell
go mod verify
gofmt -l cmd
go build ./...
go vet ./...
go test -count=1 ./...
go run ./cmd/livemesh
```

在单独的 PowerShell 终端中复核 Linux 目标，避免这些环境变量影响后续 Windows 构建。

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go build -o out/livemesh-linux-amd64 ./cmd/livemesh
go version -m out/livemesh-linux-amd64
```

按 [C++ 构建与测试](../README.md#构建与测试)完成全新配置和构建。用 `ctest --test-dir client/build -N` 对照用例数量，随后执行 `ctest --test-dir client/build --no-tests=error --output-on-failure`。OpenSpec 的安装与检查见[本地工具与恢复](development.md#本地工具与恢复)。

## 旧练习的测试记录

2026-12-15 的旧记录包含 16 项测试。四席位转发练习的占位函数总是返回空集合，导致 `SfuForwarding.SendsToEveryOtherSeat` 和 `SfuForwarding.SkipsDepartedReceivers` 失败。其余 14 项通过。

旧练习的 4 项测试已全部移出构建，现有 12 项不含这些用例。历史结果仅用于解释测试数量变化。相关示例见 [C++ 学习笔记](cpp-notes.md#怎样从测试读出需求)。
