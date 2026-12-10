# AGENTS.md (`libs/`)

被多个可执行程序共享的静态库目录。这里的代码不含 `main()`，只能被 `src/` 下的程序链接。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `CMakeLists.txt` | 文件 | 声明本目录下参与构建的库子目录 |
| `protocol/` | 目录 | `cm_protocol`：RTP 等协议层契约，详见其内部 AGENTS.md |

## 模块约束

- **无 `main()`**：本目录下的目标一律是 `add_library(... STATIC)`，不得添加可执行文件。
- **依赖方向**：库之间只能单向依赖。`cm_protocol` 是最底层，不得反向依赖任何上层库或 `src/`。
- **私有头文件放 `src/`**：`include/` 是对外契约，`src/` 下的头文件外部物理上 include 不到。
- **新增库时**：必须在 `libs/CMakeLists.txt` 加 `add_subdirectory`，创建该库的 `AGENTS.md`，并更新本文件与根目录 `AGENTS.md`。
