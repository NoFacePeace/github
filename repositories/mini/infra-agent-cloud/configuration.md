# Configuration

## 1. Server

以下按职责整理配置项及代码默认值；建议值单独标注，不记录实际部署的连接地址、凭据或资源标识。

| 分类 | 配置项 | 值 | 说明 |
| --- | --- | --- | --- |
| Scheduler | 排队调度超时 | 10 分钟 | 未指定 Deadline 时，从入队时间计算截止时间 |
| Scheduler | 调度与恢复扫描间隔 | 30 秒 | 定期恢复 Session 并扫描待调度 Job；唤醒通知可提前触发调度 |
| Scheduler | 调度器异常重启等待 | 1 秒 | 调度循环发生异常后等待重启 |
| Scheduler | 调度锁有效期 | 30 秒 | 限制单条 Job 的调度处理权，初次领取和续约保持一致 |
| Scheduler | 调度锁续期间隔 | 10 秒 | 调度过程中保持锁有效，应小于锁有效期 |
| Execution | 执行租约有效期 | 5 分钟 | 预占执行资格和 Runner 容量 |
| Execution | 执行租约续约间隔（Runner 侧） | 尚未实现；建议为剩余有效期的 1/3 | 首次执行前立即确认，5 分钟有效期下正常约为 100 秒，预留失败重试时间 |
| Execution | Session 启动宽限期 | 5 分钟 | 恢复扫描判断无有效租约的会话是否已超过启动宽限期 |
| Execution | 恢复扫描分页大小 | 100 条 | 每页查询的恢复候选数量 |
| Execution | 补偿超时 | 5 秒 | 限制入队失败后的状态收尾、调度锁释放等操作耗时 |
| Redis | 连接参数 | 由外部注入 | 地址、认证、数据库编号、超时和连接池等由部署配置提供，本文不保存实际值 |
| Redis | key 命名空间 | 代码中固定，具体值省略 | 隔离业务数据，不记录具体项目前缀或实际 key |
| Redis | 调度记录收尾保留时间 | 24 小时 | 确认调度结束后设置 TTL，排队中的记录不使用该期限 |
| Redis | 发布去重标记保留时间 | 24 小时与租约剩余有效期的较大值 | 覆盖投递重试窗口及有效租约期限 |
| Redis | Runner Job Stream 长度目标 | 10,000 条 | 使用 XADD MAXLEN 近似裁剪，实际长度可能超过目标值 |

执行租约续约由 Runner 发起，续约间隔属于 Runner 配置，此处列出其与租约有效期的关系；与 Scheduler 中的调度锁续约间隔相互独立。

引擎、模型和系统提示词属于 Agent 版本配置；Runner 并发上限属于节点配置，不纳入 Server 全局执行配置。

## 2. Bubblewrap Runtime

以下配置通过 `BwrapRuntime.Config` 传入，字段定义见 [config.go](runtime/bwrap/config.go)。

| 分类 | 配置项 | 值 | 说明 |
| --- | --- | --- | --- |
| 路径 | `DataRoot` | 必填 | 宿主机上的数据根目录，用于存放任务文件、进程启动文件和网络状态 |
| 程序 | `BwrapExecutable` | 必填 | Bubblewrap 的可执行文件路径，或能通过 `PATH` 找到的命令名 |
| 程序 | `ExecutorExecutable` | 必填 | Executor 的可执行文件路径，或能通过 `PATH` 找到的命令名。Runtime 将该文件只读挂载到沙箱内 |
| 网络 | `NetworkIsolation` | 默认 `false` | 为 `true` 时从 `PATH` 查找 `rootlesskit` 并启用网络隔离，`false` 时沿用宿主机网络 |
| cgroup | `Cgroup.Root` | 必填，绝对路径 | cgroup v2 的父目录，Runtime 在其中为每次执行创建独立的 cgroup |
| cgroup | `Cgroup.Limits.MemoryBytes` | 必填，大于 0 | 每次执行的内存上限，单位为字节，写入 `memory.max` |
| cgroup | `Cgroup.Limits.CPUQuotaMicros` | 必填，至少 1,000 | 每 100,000 微秒允许使用的 CPU 时间，单位为微秒。100,000 相当于 1 核，写入 `cpu.max` |
| cgroup | `Cgroup.Limits.PIDs` | 必填，大于 0 | 每次执行的进程和线程总数上限，写入 `pids.max` |
| 生命周期 | `StopGracePeriod` | 零或负数时使用 5 秒 | 成功发送停止信号后等待进程自行退出的时间，超时后通过 cgroup 终止剩余进程 |
