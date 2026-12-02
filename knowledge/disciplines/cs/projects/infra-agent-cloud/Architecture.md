# 架构

下图展示 Infra Agent Cloud 的执行架构设计。Runner 是独立部署的执行节点，Runtime 在 Runner 内部负责准备执行环境并启动 Executor。

```mermaid
flowchart TD
    Client <-->|提交任务 / 查看结果| Server
    Server <-->|读写业务数据| MySQL[("MySQL")]
    Server <-->|消息与调度状态| Redis
    Redis <-->|消息与 Runner 心跳| Runner
    Runner -->|HTTPS · 领取凭证 / 续租| Server
    Runner <-->|备份 / 恢复任务文件| ObjectStorage[("对象存储")]
    Runner -->|调用| Runtime
    Runtime -->|启动| Executor
    Executor -->|按任务启动| CLI["Agent CLI"]
```
