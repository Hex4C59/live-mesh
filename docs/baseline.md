# LiveMesh 工程基线

## 2026-12-19 目录迁移复核

[新旧目录对照](qa/project-layout.md#新旧目录对照)列出四处路径变化。后台入口和进程测试迁入 `server/`，业务包放在 `server/internal/`，根目录保留单一 Go 模块。Go 工具链会限制后台目录以外的代码导入这些业务包。两端读取 [shared/protobuf/](../shared/protobuf/) 中的协议定义，Go 的生成源码在 [generated/go/](../generated/go/)。

- 迁移前记录工作区文件清单，逐项检查已提交和未提交的源码及测试。23 个后台手写 Go 文件还原路径文本后均与迁移前一致。
- `TestSignalingContract` 在重生成前指出旧的 `go_package`。按[生成步骤](../README.md#重生成-go-类型)更新后通过。连续生成两次结果一致，迁移前后的协议描述符仅 Go 导入路径不同，消息字段和编号保持一致。
- `go mod verify`、`go mod tidy -diff`、`go build ./...`、`go vet ./...`、`go vet -tags 'interop,sessiontest' ./...`、`go test -count=1 ./...` 和 `go test -race -count=1 ./...` 均通过。房间包另跑 `go test -race -count=100 ./server/internal/room` 通过。Linux amd64 交叉构建通过，未在 Linux 上运行。
- 逐名对照迁移前后的 49 组 Go 测试、44 项 CTest、8 组互通测试和 15 组进程测试，均无增减。普通构建和空目录构建分别通过 CTest 与互通。普通与带竞态检测的进程测试分别使用这两套客户端，通过[同一套场景](../README.md#自动验证本机会话)。

本机证据位于 `test-results/_layout-20261219/`。本次复核只验证工程迁移和原有行为。开发者随后[验收了 M1.3 本机模拟开关播](../openspec/changes/archive/2026-12-19-add-live-lifecycle/tasks.md#开发者验收)，未进行真实媒体联调。

## 2026-12-18 首次迁移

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

以上结果保留首次迁移时的实测值。以下复核命令按[当前目录](../README.md#从哪里看代码)更新，后台已有本机会话和房间功能，运行方式见 [README](../README.md#本机会话演示)。从仓库根目录执行。运行 Go 命令时检查 `gofmt -l server generated` 没有输出。仓库通过 `.gitattributes` 固定 Go 文件使用 LF，避免 Windows 自动转换行尾造成格式差异。

```powershell
go mod verify
gofmt -l server generated
go build ./...
go vet ./...
go test -count=1 ./...
go build -o E:/Cache/Build/live-mesh/out/livemesh.exe ./server
```

在单独的 PowerShell 终端中复核 Linux 目标，避免这些环境变量影响后续 Windows 构建。

```powershell
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
$env:CGO_ENABLED = '0'
go build -o E:/Cache/Build/live-mesh/out/livemesh-linux-amd64 ./server
go version -m E:/Cache/Build/live-mesh/out/livemesh-linux-amd64
```

按 [C++ 构建与测试](../README.md#构建与测试)完成全新配置和构建。用 `ctest --test-dir E:/Cache/Build/live-mesh/client -N` 对照用例数量，随后执行 `ctest --test-dir E:/Cache/Build/live-mesh/client --no-tests=error --output-on-failure`。OpenSpec 的安装与检查见[本地工具与恢复](development.md#本地工具与恢复)。

## 旧练习的测试记录

2026-12-15 的旧记录包含 16 项测试。四席位转发练习的占位函数总是返回空集合，导致 `SfuForwarding.SendsToEveryOtherSeat` 和 `SfuForwarding.SkipsDepartedReceivers` 失败。其余 14 项通过。

旧练习的 4 项测试已全部移出构建，现有 12 项不含这些用例。历史结果仅用于解释测试数量变化。相关示例见 [C++ 学习笔记](cpp-notes.md#怎样从测试读出需求)。
