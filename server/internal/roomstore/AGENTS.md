# AGENTS.md (`server/internal/roomstore/`)

本目录只在启动和离线维护期间访问 PostgreSQL。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| [`store.go`](store.go) | 文件 | 资料的 PostgreSQL 短连接、初始化与维护事务 |
| `rename_test.go` | 文件 | 用真实事务验证明确回滚和提交后确认丢失 |

## 模块约束

- 使用调用方的总超时预算，禁止记录连接串和驱动原始错误。
