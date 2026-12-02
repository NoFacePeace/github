# 调度记录

## 1. 涉及的 Key

以下 Key 使用通用前缀 `<namespace>:<scope>:runner:{<runnerScope>}:dispatch`。

| Key 后缀 | 类型 | 用途 |
| --- | --- | --- |
| `:session:<sessionUuid>` | String | 保存该 Session 的调度状态和加密执行输入，值为 JSON。 |
| `:pending` | Sorted Set | [待调度集合](../DispatchPending.md)。成员为 Session UUID，分数为排队时间。 |
| `:session:<sessionUuid>:claim` | String | [调度处理权](../DispatchClaim.md)。保存临时令牌，用于校验当前处理者。 |

## 2. 操作

| 操作 | Redis 命令与行为 |
| --- | --- |
| 入队 | 用 Lua 原子执行 `GET`、`SET` 和 `ZADD`。记录不存在时写入初始状态 `queued`，并把 Session 加入待调度集合。 |
| 读取 | 用 `ZRANGE` 按排队时间读取待调度的 Session UUID，再用 `GET` 读取单条记录。 |
| 获取处理权 | 用带过期时间的 `SET NX` 获取处理权。续期和释放前都校验令牌。 |
| 更新 | 用 Lua 校验处理权令牌，再用 `SET` 保存状态和派发信息。 |
| 取消 | 用 Lua 校验任务归属和 `queued` 状态，再用 `DEL` 撤销处理权，用 `SET` 保存 `cancelled` 状态并清除加密执行输入。 |
| 确认结果 | 派发、失败或取消的业务状态同步后，用 Lua 校验令牌，再用 `ZREM` 移除待调度成员，用 `EXPIRE` 给记录设置 24 小时 TTL。 |
