# Redis

Redis 是内存键值存储，可在 Agent 云平台中承载缓存、任务队列、租约、心跳和执行协调状态。

## 1. 执行事件

- [事件](Event.md)：记录当前实现的事件上报、消费和保存。

## 2. 调度

- [调度记录](Record.md)：记录当前实现使用的 Redis key 和调度操作。

## 3. 作业投递

- [Job](Job.md)：记录当前实现使用的投递、领取和确认操作。

## 4. 控制命令

- [Command](Command.md)：记录命令通道方案和 Server、Runner 的处理流程。

## 5. Runner

- [Runner](Runner.md)：记录心跳、在线索引和节点查询操作。
