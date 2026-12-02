# 组件

整理 Agent 云平台各组件的职责与协作关系。

## 1. 服务端组件

- [Server](server/Server.md)：处理业务请求、授权、任务管理与调度。
- [Runner](runner/Runner.md)：接收作业，通过 Runtime 准备执行环境和管理执行进程。
- [Executor](Executor.md)：适配 Agent 引擎，负责启动、配置与输出解析。

Server 发起并调度，Runner 通过 Runtime 启动 Executor，Executor 调用具体的 Agent 引擎。执行事件与结果沿相应通道回传。
