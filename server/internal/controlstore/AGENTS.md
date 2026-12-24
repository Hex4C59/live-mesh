# AGENTS.md (`server/internal/controlstore/`)

本目录负责单房间直播控制面（场次、操作、观看、麦位、命令幂等账本与媒体派发意图）的 PostgreSQL 事务持久化、初始化升级与启动就绪检查。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `types.go` | 文件 | 控制存储错误分类、动作与状态常量、不可变业务结构与命令号格式校验 |
| `schema.go` | 文件 | 控制表事务建表与升级（`InitTx`）、只读启动检查（`CheckStartup`）与状态一致性校验 |
| `store.go` | 文件 | 独立 `pgxpool` 连接池、2 秒在线控制预算、房间行锁条件提交、命令核对与派发资格获取 |
| `ops_live.go` | 文件 | 开播、关播、发布授权引用、就绪、发布拒绝与撤权结果的原子事务提交 |
| `ops_watch.go` | 文件 | 观看申请、分代换发、授权确认、可恢复窗口与终止撤权的原子事务提交 |
| `ops_mic.go` | 文件 | 麦位申请、审批预占、拒绝、下麦、上麦确认与清理撤权的原子事务提交 |
| `memory.go` | 文件 | 无数据库单元测试用的内存控制存储，保持相同的版本条件、启动恢复与命令去重语义 |
| `recovery.go` | 文件 | 单实例重启恢复（`OpenAndRecover` / `RecoverRoom`）：结构一致性校验、在线观看/麦位收敛与未决操作快照装载 |
| `recovery_memory_test.go` | 文件 | 内存控制存储单实例重启恢复单元测试（PREPARING/LIVE/ENDED 收敛与未决操作装载） |
| `lease.go` | 文件 | 多实例房间租约获取、续租、过期接管（`AcquireRoomLease` / `RenewRoomLease` / `ReleaseRoomLease` / `CurrentRoomLease`）与 `owner_epoch` Fencing |
| `lease_test.go` | 文件 | `dbtest` 标签下的 Schema v2->v3 升级、房间租约获取/续租/接管与过期 `owner_epoch` 拒写测试 |
| `store_test.go` | 文件 | `dbtest` 标签下的真实 PostgreSQL 初始化升级、启动检查、单实例重启恢复、版本冲突、同键并发与回滚测试 |

## 模块约束

- 在线控制读写与核对共享 2 秒预算，连接池与 `roomstore` 资料查询完全独立。
- 严禁存储私有媒体接入值、登录凭据、恢复凭据、完整会话号或原始 Protobuf 信封；仅保存业务标识与不透明媒体引用。
- 所有写操作必须在事务内锁定 `room_controls` 行并校验 `control_version`，不得在事务内等待外部媒体调用或网络 I/O。
- 严禁在错误信息或日志中泄露连接串和底层数据库驱动细节。
