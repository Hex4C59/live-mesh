# AGENTS.md (`shared/`)

本目录保存 Go 后台与 C++ 客户端共用的定义。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`protobuf/`](protobuf/AGENTS.md) | 目录 | 两端共用的 Protobuf 信令定义，详见其内部 AGENTS.md |

## 模块约束

- 协议只维护一份。Go 生成物放在根目录的 `generated/go/`，C++ 生成物留在客户端构建目录。
