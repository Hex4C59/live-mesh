# AGENTS.md (`server/internal/roomadmin/`)

本机离线房间维护命令（`room init/show/rename`）及提交后缓存失效。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `roomadmin.go` | 文件 | `ManageRoom(args []string) error`：解析 `init` / `show` / `rename` 参数，读写持久房间资料，改名成功后按版本清除房间缓存，输出脱敏结果 |

## 模块约束

- 仅依赖 `roomstore`、`roomquery`、`room` 与标准库，不依赖用户凭据或网络监听。
- 不打印数据库口令、连接串或底层驱动诊断；缓存失效未确认时输出 `CACHE_INVALIDATION_UNCONFIRMED`，不重复提交改名。
