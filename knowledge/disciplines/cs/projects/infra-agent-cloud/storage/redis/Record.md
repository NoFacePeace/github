# 调度记录

## 1. key

调度记录使用固定前缀 `infra-agent-cloud:dispatch`。以下 `<sessionID>` 对应 `record.Job.SessionID`。

| Key 名称 | Key | 类型 | Value | 用途 |
| --- | --- | --- | --- | --- |
| 调度记录 | `infra-agent-cloud:dispatch:session:<sessionID>` | String | `server.Record` 序列化后的 JSON，包含调度状态和 Job。 | 保存该 Session 的调度信息。 |
| 待调度集合 | `infra-agent-cloud:dispatch:pending` | Sorted Set | `member`：Session ID<br>`score`：入队时间的 Unix 毫秒时间戳 | 按入队时间读取待调度的 Session。 |
| 调度锁 | `infra-agent-cloud:dispatch:session:<sessionID>:claim` | String | 调度租约 ID（`leaseID`）。 | 通过 key 的过期时间限制处理权，并用租约 ID 校验当前处理者。 |

## 2. 操作

| 操作 | 模块 | 执行方式 | 操作逻辑 |
| --- | --- | --- | --- |
| 入队 | Server（发起执行） | Lua（`EVAL`） | 1. 用 `GET` 检查记录，已存在则直接返回。<br>2. 用 `SET` 保存状态为 `queued` 的记录。<br>3. 用 `ZADD` 将 Session ID 按入队时间加入待调度集合。 |
| 读取 | Server（调度和会话处理） | 直接命令 | 1. 用 `ZRANGE` 按入队时间读取待调度的 Session ID。<br>2. 用 `GET` 按 Session ID 读取单条记录。 |
| 获取处理权 | Server（调度） | Lua（`EVAL`） | 1. 用 `SET NX PX` 写入调度租约 ID，有效期为 30 秒，锁已存在则直接返回。<br>2. 用 `TIME` 读取 Redis 时间，计算并返回租约到期时间。 |
| 续约 | Server（调度） | Lua（`EVAL`） | 1. Server 每 10 秒发起续约。<br>2. 用 `GET` 校验调度锁的租约 ID，锁不存在或 ID 不匹配时返回续约失败。<br>3. 用 `PEXPIRE` 将调度锁的 TTL 重置为 30 秒。 |
| 更新 | Server（调度） | Lua（`EVAL`） | 1. 用 `GET` 校验调度锁里的租约 ID，不匹配则直接返回。<br>2. 用 `SET` 保存更新后的调度记录。 |
| 取消 | Server（停止会话） | Lua（`EVAL`） | 1. 用 `GET` 读取调度记录，已取消则直接返回成功，记录不存在或处于其他非 `queued` 状态则返回失败。<br>2. 用 `SET` 将记录状态更新为 `cancelled`。<br>3. 用 `DEL` 删除调度锁，保留待调度成员供后续收尾。 |
| 确认结果 | Server（调度收尾） | Lua（`EVAL`） | 1. 用 `GET` 校验调度锁里的租约 ID。<br>2. 用 `GET` 读取记录，确认状态为 `dispatched`、`failed` 或 `cancelled`。<br>3. 用 `ZREM` 移除待调度成员。<br>4. 用 `EXPIRE` 给记录设置 24 小时 TTL。 |
| 释放处理权 | Server（调度收尾） | Lua（`EVAL`） | 1. 用 `GET` 校验调度锁里的租约 ID。<br>2. 匹配时用 `DEL` 删除调度锁。 |
