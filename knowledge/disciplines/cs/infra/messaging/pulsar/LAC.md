---
color: "#5B6CDA"
---

# LAC

LAC（Last Add Confirmed）是 Apache BookKeeper 中一个 ledger 的**已确认写入的连续区间的最后一个 entry ID**。Pulsar 使用 BookKeeper 存储持久化消息，LAC 标记当前 ledger 中普通读取可读到的最后一条 entry。

## 1. 写入确认与读取

BookKeeper 写入端收到一条 entry 所需数量的 bookie 确认后，还要等它之前的 entry 都确认，才能把 LAC 推进到该 entry。比如 `LAC = 42` 表示 entry `0` 到 `42` 都已确认写入，entry `43` 可能仍在写入。没有任何 entry 确认时，LAC 为 `-1`。

对于仍在写入的 ledger，读端看到的 LAC 可能短暂落后于写端。LAC 跟踪存储写入进度，Pulsar 订阅的消费确认进度由订阅的 cursor 跟踪。

## 2. 与 Kafka 高水位的对应关系

Kafka 的 High Watermark（HW）也标记普通读取的可见边界。BookKeeper 的 LAC 包含边界上的 entry，Kafka 则允许读取 offset 严格小于 HW 的记录。以各自的编号为例，`LAC = 42` 可以读到 entry `42`，`HW = 43` 可以读到 offset `42`。
