# Redis 学习项目

以 Go 实现 Mini Redis 为主线，用相同的输入对照真实 Redis 和 Mini Redis 的响应与数据变化。

本项目使用 [Redis 8.12.2](https://github.com/redis/redis/tree/8.12.2) 作为源码阅读和实验对照版本。

## 1. 当前任务

用 Go 实现 Redis 有序集合（ZSet）的跳表。任务状态和验收标准统一记录在 [Redis 学习计划](redis.md) 中。

[ZSet 模块设计](zset.md) 说明有序集合与跳表的职责、接口和验证用例。

## 2. 学习资料

- [Redis 底层实现学习](../../learning/cs/infrastructure/redis/README.md) 记录源码版本、阅读顺序和实现笔记。
- [Redis 知识库](../../knowledge/disciplines/cs/infra/storage/redis/Redis.md) 汇总数据类型、底层结构和应用场景。
