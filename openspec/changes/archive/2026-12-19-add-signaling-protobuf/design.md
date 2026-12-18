# Design

## Context

[工程基线](../../../../docs/baseline.md)中的两个入口都只打印启动消息。Go 模块为 `github.com/Hex4C59/live-mesh`，客户端使用 CMake、vcpkg、MinGW 和 GoogleTest。客户端的 RTP 库现名为 `livemesh_protocol`。提案时没有业务 `.proto`、生成物或可复用的会话层。采用[架构评审稿](../../../../ARCHITECTURE.md#协议清单)中的信封和消息名，[教学示例](../../../../docs/protobuf-notes.md)的字段号不构成已发布契约。

## Goals / Non-Goals

**Goals**　只依赖一份 proto3 定义，通过两种语言独立的生成类型和实际交换的字节完成[八项验收](specs/signaling/spec.md)。保留独立编译、独立单测和单独执行跨语言测试三条路径。

**Non-Goals**　不启动服务器，不改两个产品入口，不定义会话鉴权、房间状态、推送顺序或网络错误帧。响应由测试程序合成。昵称只用于验证 UTF-8，不作为身份或授权依据。

## Decisions

### 1. 建议的 v1 线格式

以 `proto/client/v1/signaling.proto` 为唯一来源，包名为 `livemesh.client.v1`。每份样例只含一条二进制 `Envelope`，无额外长度前缀、换行、JSON 或 Base64 包装。离线文件边界对应未来的一条完整二进制消息。

| 消息 | 编号 | 字段 | 类型 | 约束 |
| --- | ---: | --- | --- | --- |
| Envelope | 1 | `version` | uint32 | 只接受 1，未写入按 0 处理 |
| Envelope | 2 | `request_id` | string | 非空，逐字节原样回传，保留前导零等内容 |
| Envelope | 4 | `room_id` | uint64 | 非零，保持 64 位整数，不经过浮点数 |
| Envelope | 10 | `join_room` | JoinRoom | `oneof payload`，C++ → Go |
| Envelope | 11 | `joined` | Joined | 同一 `oneof payload`，Go → C++ |
| JoinRoom | 1 | `nickname` | string | UTF-8，允许空串 |
| Joined | 1 | `room_title` | string | UTF-8，允许空串 |

将两个 ID 放在信封中，避免载荷再存一份产生冲突。单一 `oneof` 让双方能检查实际分支，省去独立类型码与任意字节载荷之间的映射。按 Protobuf 解析后的分支判断，不扫描原始字节统计标签出现次数。编号 3、5、6 暂不分配，后续另议会话、场次和序号的语义。此处没有将它们声明为 `reserved`。

### 2. 让两个工程独立构建

- **Go**　设置 `go_package` 为 `github.com/Hex4C59/live-mesh/gen/go/client/v1;clientv1`。通过[模块前缀选项](https://protobuf.dev/reference/go/go-generated/#invocation)生成到 `gen/go/client/v1/`，将生成物纳入版本管理，手写校验放在 `internal/signaling/`。建议将 [protoc-gen-go](https://pkg.go.dev/google.golang.org/protobuf/cmd/protoc-gen-go) 和 `google.golang.org/protobuf` 同时固定到 `v1.36.12`。维护成本是改协议时需再生成并比对差异，普通 Go 构建无需 CMake 或 protoc。
- **C++**　在现有 vcpkg 清单加入 `protobuf`，保留基线 `f87344ca` 与 `x64-mingw-dynamic`。本机该基线的端口为 `6.33.4#2`。使用同一端口的宿主 protoc 和目标库，遵循 [C++ 生成代码与运行库匹配要求](https://protobuf.dev/support/cross-version-runtime-guarantee/)。CMake 跟踪共享定义的依赖，生成文件只进 `client/build/`。独立的 `client/libs/signaling/` 封装解码和校验，避免将 Protobuf 引入 RTP 库。单测接入现有 `unit_tests`。
- **生成一致性**　记录宿主工具、插件及运行库版本。重生成 Go 文件与受控副本比对，C++ 从空构建目录生成。两端各自手写消息定义会增加字段漂移风险，共享一份源定义仍需要运行双向样例来验证。

### 3. 让一端真正消费另一端的输出

使用独立的 Go 互通测试驱动，显式选择 `interop` 构建标签并提供 C++ 测试辅助程序路径。辅助程序只链接客户端信令库，不依赖 Go。两端通过每次测试独有的临时目录交换二进制文件，Windows 使用二进制模式。该方案多一个测试目标，但能隔离命令行文本编码、网络状态和两套日常构建。

1. C++ 写出请求文件，Go 解析并检查分支与全部已知值。Go 从实际解码结果复制两个 ID，填入固定标题，写出新响应文件。
2. C++ 读取响应并独立断言字段与原请求相符。用第二组 ID 重放，再分别篡改单个关联字段。检查程序报告匹配结果，不依赖进程间共享状态。
3. 对双向样例分别构造未知字段、版本、截断和不完整信封。显式零版本通过合法线编码构造，避免默认值被省略。截断用例指定末尾的长度限定字段，不能假设生成器的字段排序。按字段语义比较，依据是 [Protobuf 序列化没有唯一字节表示](https://protobuf.dev/programming-guides/serialization-not-canonical/)。
4. 显式互通命令缺少辅助程序、读到旧文件、未执行任何样例或子进程失败都应报错。保留各方向和各编号的结果。普通单测不启动对端，不能单独作为互通证据。

### 4. 两端共用错误判定顺序

| 顺序 | 最先失败的检查 | 可观察结果 |
| ---: | --- | --- |
| 1 | 无法解析完整 Protobuf | `MALFORMED_MESSAGE` |
| 2 | 版本缺失或不为 1 | `UNSUPPORTED_VERSION` |
| 3 | 请求 ID 为空或房间 ID 为 0 | `INVALID_ENVELOPE` |
| 4 | 没有本方向预期的已知分支 | `UNEXPECTED_PAYLOAD` |
| 5 | 两条合法消息的任一 ID 不匹配 | 仅测试驱动报告 `CORRELATION_MISMATCH` |

错误名用于跨语言比对，不要求两种运行库返回相同的错误文本。解析成功的空信封先命中版本检查。拒绝输入时丢弃解析中的对象，后续样例从空状态开始。[未知普通字段](https://protobuf.dev/programming-guides/proto3/#unknowns)与已知载荷共存时允许读取，本次不验转发或重新编码后是否保留未知字段。

## Risks / Trade-offs

- **MinGW 依赖与生成工具混用** → PATH 中尚未发现 `protoc` 和 `protoc-gen-go`。实施时先核对宿主工具路径、版本和目标库，编译最小生成目标。工具或链接失败单独记录，不能充当行为测试红灯。
- **两端犯相同错误也可能互读** → 在单测中依据上表独立核对字段号、类型和分支，互通测试同时对照固定预期值。
- **误把样例当业务能力** → 合成响应与关联检查只放在测试路径。真实会话、鉴权和房间行为由 M1 另行定义。

## Migration Plan

首次建立契约，无存量消息迁移或线上部署。字段发布后不得改变现有编号的含义，删除时保留编号与名称。未来新增可选字段复跑 AC-04，不兼容变更另行评审版本与迁移。若本次接入失败，可撤回该变更引入的信令目标、生成物与依赖，复查原有 12 项 CTest 和两个启动入口。
