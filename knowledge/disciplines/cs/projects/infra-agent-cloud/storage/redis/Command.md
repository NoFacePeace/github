# Command

## 1. key

以下是 Redis 命令通道的参考方案。命令通道使用固定前缀 `infra-agent-cloud:runner:commands`，每个 Runner 有自己的命令 Stream。

| Key 名称 | Key | 类型 | Value | 用途 |
| --- | --- | --- | --- | --- |
| 命令 Stream | `infra-agent-cloud:runner:commands:<runnerID>` | Stream | `payload`：命令 JSON，包含命令 ID、类型和目标 Runner，可携带执行租约 ID、有效期和命令参数。 | 将控制命令发送给目标 Runner。 |
| 命令死信 Stream | `infra-agent-cloud:runner:commands:<runnerID>:dlq` | Stream | `payload`：原 Stream key、原消息 ID、原消息字段、错误和失败时间的 JSON。 | 保存无法解析或达到重试上限的命令。 |

消费者组名称示例为 `runner-commands-group:<runnerID>`。

## 2. 操作

| 操作 | 模块 | 执行方式 | 操作逻辑 |
| --- | --- | --- | --- |
| 投递 | Server | 直接命令 | 用 `XADD MAXLEN ~` 将命令 JSON 写入目标 Runner 的 Stream，默认按 10,000 条近似裁剪。 |
| 创建消费者组 | Runner | 直接命令 | 消费启动前执行 `XGROUP CREATE ... 0 MKSTREAM`，遇到 `BUSYGROUP` 时继续消费。 |
| 领取 | Runner | 直接命令 | 1. 优先用 `XAUTOCLAIM` 接管空闲至少 30 秒的未确认消息。Redis 不支持该命令时，用 `XPENDING` 和 `XCLAIM` 接管。<br>2. 接管不到时用 `XREADGROUP` 等待新消息，默认每批最多 10 条，最多阻塞 5 秒。 |
| 确认 | Runner | 直接命令 | 处理成功后执行 `XACK`，消息仍保留在 Stream 中。 |
| 处理失败 | Runner | 直接命令 | 1. 解析失败时，尝试用 `XADD` 写入死信 Stream，再用 `XACK` 确认原消息。<br>2. 处理失败时，用 `XPENDING` 查询投递次数。低于上限时保留未确认状态，达到上限时尝试写入死信 Stream，再确认原消息。默认上限为 5 次。 |
