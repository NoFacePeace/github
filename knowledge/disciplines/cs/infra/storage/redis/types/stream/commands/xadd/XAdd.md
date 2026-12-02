---
color: "#5B6CDA"
---

# XADD

`XADD` 向 Redis Stream 追加一条消息，成功后返回消息 ID。目标 key 不存在时，默认会创建 Stream。

## 1. 追加消息

```redis
XADD key [NOMKSTREAM] <* | id> field value [field value ...]
XADD orders * order_id 1001 status created
```

`*` 让 Redis 自动生成消息 ID。也可以显式指定 ID，指定值必须大于 `0-0` 和 Stream 记录的最后生成 ID。每条消息至少包含一组字段和值。

`NOMKSTREAM` 从 Redis 6.2 起支持。指定该选项后，如果目标 Stream 不存在，命令返回空值且不创建 key。

## 2. 写入时裁剪

```redis
XADD orders MAXLEN ~ 10000 * order_id 1002 status created
```

[MAXLEN](MaxLen.md) 按消息条数裁剪 Stream。裁剪参数放在消息 ID 前，因此示例中的 `*` 仍表示自动生成本次写入的消息 ID。

[Redis 官方文档](https://redis.io/docs/latest/commands/xadd/)
