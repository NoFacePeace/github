---
color: "#5B6CDA"
---

# MAXLEN

`MAXLEN` 按消息条数裁剪 Redis Stream，优先移除最旧的消息。`XADD` 可以在追加消息时裁剪，`XTRIM` 可以单独执行裁剪。

## 1. 精确裁剪

```redis
XADD orders MAXLEN = 10000 * order_id 1001 status created
XTRIM orders MAXLEN = 10000
```

裁剪后最多保留 10,000 条消息。省略 `=` 时同样使用精确裁剪。

## 2. 近似裁剪

```redis
XADD orders MAXLEN ~ 10000 * order_id 1002 status created
XTRIM orders MAXLEN ~ 10000
```

`~` 允许 Redis 按底层存储块批量移除旧消息，通常能减少裁剪开销。执行后，Stream 里的消息条数可能暂时超过 10,000。

## 3. 对待确认消息的影响

默认裁剪不会等待消费者执行 `XACK`。消息正文可能先被移除，对应 ID 仍留在消费者组的待确认列表（PEL）中。

[Redis 官方文档](https://redis.io/docs/latest/commands/xtrim/)
