# Runner

## 1. key

Runner 上报心跳，Server 通过在线索引查找心跳仍然有效的节点。

| Key 名称 | Key | 类型 | Value | 用途 |
| --- | --- | --- | --- | --- |
| Runner 心跳 | `infra-agent-cloud:heartbeat:<runnerID>` | String | `protocol.Heartbeat` 的 JSON，包含 `ID`、`InstanceID`、状态、支持的引擎、并发上限和到期时间。 | 保存单个 Runner 的最新心跳和节点能力。 |
| Runner 在线索引 | `infra-agent-cloud:heartbeats` | Sorted Set | `member`：Runner ID<br>`score`：心跳到期时间的 Unix 毫秒时间戳 | 查找心跳有效的 Runner，并清理过期索引成员。 |

## 2. 操作

| 操作 | 模块 | 执行方式 | 操作逻辑 |
| --- | --- | --- | --- |
| 上报心跳 | Runner | Lua（`EVAL`） | 1. 启动时先上报一次，之后定期上报，默认间隔 10 秒、TTL 为 30 秒。<br>2. 用 `GET` 读取现有心跳。如果属于另一个实例，则拒绝覆盖。<br>3. 用 `SET PX` 写入心跳并重置 TTL，用 `ZADD` 更新在线索引的到期分数。 |
| 查询 Runner | Server（调度） | 直接命令 | 1. 用 `ZREMRANGEBYSCORE` 移除到期的索引成员。<br>2. 用 `ZRANGE ... BYSCORE` 读取剩余 Runner ID。<br>3. 用 `MGET` 批量读取心跳，跳过已缺失或已过期的记录。 |
