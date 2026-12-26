# AGENTS.md (`server/acceptance/recovery/`)

断线恢复、多实例路由与 M4 可观测性/压测联调的黑盒验收（`sessiontest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `recovery_test.go` | 文件 | 回环断线代理、真实客户端补发和凭据接管演练 |
| `cluster_session_test.go` | 文件 | 多实例真实双网关与 Windows 客户端联调（跨网关互斥、路由转发、非 Owner 崩溃回收与 Owner 故障接管） |
| `loadtest_m4_test.go` | 文件 | M4 真实双实例可观测性、全场景基准压测与 `pprof` 剖析联调套件（`AC-87`–`AC-95`）；通过 `LIVEMESH_LOADGEN` 指定工具，在 `LIVEMESH_TEST_RESULTS` 下逐次建目录 |
