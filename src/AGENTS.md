# AGENTS.md (`src/`)

C++20 源码根目录，按可执行产物划分模块；每个子目录对应一个独立进程入口。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `client/` | 目录 | Windows 客户端媒体引擎，产出 `meeting_client`，详见其内部 AGENTS.md |
| `sfu/` | 目录 | SFU 媒体转发服务端，产出 `sfu_server`，详见其内部 AGENTS.md |

## 模块约束

- **依赖方向**：`client/` 与 `sfu/` 之间不得互相 `#include`。共享契约后续下沉到独立库目标（如 `src/common/`、`src/protocol/`），由两者共同依赖，禁止反向依赖。
- **进程边界**：每个子目录只允许存在一个 `main.cpp`，对应顶层 `CMakeLists.txt` 中的一个 `add_executable`。
- **新增子目录时**：必须同步创建该目录的 `AGENTS.md`，并更新本文件与根目录 `AGENTS.md` 的目录表。
