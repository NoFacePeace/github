# Redis 学习计划

## 1. 目标

掌握 Redis 常用数据类型、命令和典型使用场景，能解释命令执行、键过期、内存淘汰和持久化的基本机制。能说明复制、Sentinel 和 Cluster 各自解决的问题。

学习产物包括一份可复现的实验记录，以及支持六种数据类型的代表命令和键过期的 Go 版 Mini Redis 与集成测试。相关笔记见 [Redis 知识库](../../knowledge/disciplines/cs/infra/storage/redis/Redis.md)。

## 2. 策略

以用 Go 实现 Mini Redis 为主线，每次围绕一个行为学习。先用 `redis-cli` 在真实 Redis 上观察输入和响应，再查文档或源码理解机制，随后实现对应行为，用相同用例对照验证。实验记录注明 Redis 版本、配置、操作步骤和实际结果。

六种数据类型各选一个典型场景和对应命令，在 Mini Redis 中实现并验证。内存淘汰、持久化和复制在真实 Redis 上通过实验学习。Sentinel 和 Cluster 重点梳理各自解决的问题。

## 3. 任务

| 任务 | 分类 | 负责人 | 截止日期 | 前置依赖 | 状态 |
| --- | --- | --- | --- | --- | --- |
| 用 Go 实现 Redis 有序集合（ZSet）的跳表。 | 数据结构 |  |  |  | 进行中 |

## 4. 验证标准

- 能在真实 Redis 和 Mini Redis 上用 `redis-cli` 跑通六种数据类型的典型场景。用相同输入核对代表命令的响应和数据变化。Stream 测试使用显式消息 ID，以便对照结果。
- 能用源码位置说明 `SET` 从收到请求到写入键值的路径，用实验结果解释键过期与内存淘汰各自的触发条件。
- 能按记录复现 RDB 和 AOF 恢复、主从同步与重连，并说明复制、Sentinel 和 Cluster 的职责。
- Mini Redis 能通过 `redis-cli` 执行 `PING`、`SET`、`GET`、`DEL` 和 `EXPIRE`。同一组集成用例在 Mini Redis 和真实 Redis 上验证连接、读写、删除和过期后读取，预期行为一致。
