# Job

## 1. key

每个 Runner 有自己的 Job Stream。生成 Job Stream 和投递去重标记的 key 时，`<runnerID>` 经过 `url.PathEscape` 编码。Runner 容量 key 使用原始 Runner ID。`<sessionID>` 对应 `job.SessionID`。

| Key 名称 | Key | 类型 | Value | 用途 |
| --- | --- | --- | --- | --- |
| Job Stream | `infra-agent-cloud:runner:jobs:<runnerID>` | Stream | 消息 ID 由 Redis 生成，`payload` 字段存放 `protocol.Job` 的 JSON。 | 保存 Server 投递给该 Runner 的 Job。 |
| 投递去重标记 | `{infra-agent-cloud:runner:jobs:<runnerID>}:published:<sessionID>` | String | `job.MessageID`。 | 识别同一 Session 的重复投递。 |
| 执行租约 | `infra-agent-cloud:lease:<sessionID>` | String | `server.ExecutionLease` 的 JSON，包含 Runner ID、执行租约 ID 和到期时间。 | 保存 Session 的执行归属和租约有效期。 |
| Runner 容量 | `infra-agent-cloud:capacity:<runnerID>` | Sorted Set | `member`：执行租约 ID<br>`score`：租约到期时间的 Unix 毫秒时间戳 | 记录该 Runner 已占用的执行名额。 |

去重标记的花括号内是完整的 Stream key，用于让这两个 key 在 Redis Cluster 中落到同一个槽。消费者组名称为 `runner-jobs-group:<runnerID>`，消费者名称为 `<runnerID>-<随机字符串>`。

## 2. 操作

| 操作 | 模块 | 执行方式 | 操作逻辑 |
| --- | --- | --- | --- |
| 投递 | Server（调度） | Lua（`EVAL`） | 1. 用 `GET` 读取去重标记。消息 ID 相同则直接返回成功，已有其他消息 ID 则返回冲突。<br>2. 用 `TIME` 检查执行租约，已过期则拒绝投递。<br>3. 用 `XADD MAXLEN ~` 追加 Job，并按传入的长度目标近似裁剪 Stream。<br>4. 用 `SET PX` 保存去重标记，TTL 取 24 小时与租约剩余时长中的较大值。 |
| 创建消费者组 | Runner（首次领取） | 直接命令 | 1. 领取时遇到 `NOGROUP`，用 `XGROUP CREATE ... 0 MKSTREAM` 创建消费者组，Stream 不存在时也一并创建。<br>2. 如果组已被并发创建（`BUSYGROUP`），按创建成功处理，再重试领取。 |
| 领取 | Runner | 直接命令 | 1. 用 `XAUTOCLAIM` 优先接管一条空闲至少 30 秒的未确认消息。<br>2. 没有可接管的消息时，用 `XREADGROUP ... COUNT 1 BLOCK 5000 ... >` 等待新消息，最多阻塞 5 秒。<br>3. 解析 `payload`，分别返回 Job 和 Redis Stream 消息 ID。 |
| 执行租约续约 | Runner（发起）、Server（更新） | `GET` + Lua（`EVAL`） | 1. Runner 用 Job 调用 `RenewExecution`，启动前先续约一次，执行期间按剩余有效期的 1/3 安排下一次续约。<br>2. Redis 实现用 `GET` 读取 `infra-agent-cloud:lease:<sessionID>`，校验归属和到期时间。<br>3. Lua 校验租约未被并发修改且容量占位仍有效，再用 `SET PX` 重置租约 TTL，用 `ZADD` 更新 `infra-agent-cloud:capacity:<runnerID>` 中的占位到期时间，并按最晚占位到期时间更新容量集合的过期时间。 |
| 确认 | Runner | 直接命令 | 1. Job 处理返回后，用 Redis Stream 消息 ID 执行 `XACK`。<br>2. Redis 将消息移出该消费者组的未确认列表，消息本身仍保留在 Stream 中。 |
