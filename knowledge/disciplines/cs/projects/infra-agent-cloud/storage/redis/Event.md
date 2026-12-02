# 事件

## 1. key

Runner 将事件写入共享 Stream，Server 消费后按任务和会话保存。下表中的 `<taskID>` 和 `<sessionID>` 分别经过 `url.QueryEscape` 编码。

| Key 名称 | Key | 类型 | Value | 用途 |
| --- | --- | --- | --- | --- |
| 事件 Stream | `infra-agent-cloud:runner:events` | Stream | `payload`：`protocol.Event` 的 JSON | 接收所有 Runner 上报的执行事件。 |
| 会话事件 | `infra-agent-cloud:runner:events:{<taskID>:<sessionID>}` | Sorted Set | `member`：完整事件 JSON<br>`score`：事件序号 `seq` | 按序号保留会话事件。 |
| 会话日志 | `infra-agent-cloud:runner:events:{<taskID>:<sessionID>}:log` | String | `stdout` 和 `stderr` 事件中的文本，优先取 `payload.logData`。 | 保存连续的会话日志，最多 8 MiB。 |
| 会话事件状态 | `infra-agent-cloud:runner:events:{<taskID>:<sessionID>}:state` | Hash | `seq`：最新序号<br>`bytes`：已写入 ZSet 的事件字节数<br>`terminal`：终态事件 JSON<br>`truncated`：日志截断标记 | 校验事件顺序，并记录终态和日志状态。 |
| Executor 就绪 | `infra-agent-cloud:runner:events:{<taskID>:<sessionID>}:control:ready` | String | 首条 `executor_ready` 事件的 JSON。 | 记录 Executor 已就绪。 |
| 控制命令结果 | `infra-agent-cloud:runner:events:{<taskID>:<sessionID>}:control:<commandId>` | String | 对应 `commandId` 的首条 `steer_result` 事件的 JSON。 | 按命令 ID 保存控制结果。 |

Server 消费者组为 `server-events-group`，消费者名称为 `server-<随机字符串>`。

## 2. 操作

| 操作 | 模块 | 执行方式 | 操作逻辑 |
| --- | --- | --- | --- |
| 上报 | Runner | 直接命令 | 1. 将事件序列化成 JSON。<br>2. 用 `XADD` 写入共享 Stream 的 `payload` 字段，由 Redis 生成消息 ID。 |
| 创建消费者组 | Server | 直接命令 | 1. 消费时遇到 `NOGROUP`，用 `XGROUP CREATE ... 0 MKSTREAM` 创建消费者组和缺失的 Stream。<br>2. 遇到 `BUSYGROUP` 时按成功处理，再重试领取。 |
| 消费 | Server | 直接命令 | 1. 用 `XAUTOCLAIM` 按游标接管空闲达到阈值的未确认事件。<br>2. 没有可接管事件时，用 `XREADGROUP ... BLOCK 5000 ... >` 等待新事件，最多阻塞 5 秒。<br>3. 解析 `payload` 并保留 Stream 消息 ID。默认每批最多 100 条，未确认事件空闲至少 30 秒才可接管。 |
| 追加会话事件 | Server | Lua（`EVAL`） | 1. 用 `HGET` 取最新序号，缺失时用 `ZRANGE` 查 ZSet 尾部。<br>2. 跳过已处理的序号，发现序号缺口时整批报错。<br>3. 用 `ZADD`、`APPEND`、`HSET` 更新事件、日志和状态，按事件类型保存控制结果。<br>4. 刷新会话 key 的有效期，通常为 24 小时。状态中的 `finished` 为 `1` 时，日志 TTL 为 5 分钟。 |
| 同步终态 | Server | 数据库操作 | 1. 会话事件写入 Redis 后，处理 `completed`、`failed`、`stopped`。<br>2. 校验 Session 归属，若仍在运行则更新状态。<br>3. 同步出错时，该事件继续保留在未确认列表。 |
| 确认并删除 | Server | Lua（`EVAL`） | 1. 收集已处理成功的 Stream 消息 ID。<br>2. 在一次 Lua 调用里对这些 ID 逐条执行 `XACK` 和 `XDEL`。 |
