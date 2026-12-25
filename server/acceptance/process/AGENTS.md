# AGENTS.md (`server/acceptance/process/`)

进程启动、连接与会话生命周期的黑盒验收（`sessiontest`）。

## 目录与文件说明

| 名称 | 类型 | 作用说明 |
| :--- | :--- | :--- |
| `AGENTS.md` | 文件 | 目录索引与维护约定 |
| `process_test.go` | 文件 | 验证可选身份配置、升级限速提示、两个产品入口的生命周期、日志脱敏、连接限流、空闲超时与停机计数 |
