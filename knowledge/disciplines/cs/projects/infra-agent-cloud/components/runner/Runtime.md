# Runtime

Runtime 是 Runner 内部负责管理 Executor 进程和隔离环境的组件。当前的 Bubblewrap 实现负责准备任务目录、执行清单、cgroup 限额及网络，并在沙箱内启动 Executor。

## 1. 接口

| 方法 | 用途 |
| --- | --- |
| `Start` | 准备执行环境，启动 Executor，返回本次执行的句柄。 |
| `Wait` | 等待 Executor 退出并处理输出管道。上下文取消时请求停止进程。 |
| `Recover` | 用于 Runner 重启后处理遗留进程和环境资源。Bubblewrap 实现当前预留了此接口。 |
| `Destroy` | Executor 退出后清理本次执行的临时资源，保留任务目录。 |

## 2. 模式

Runtime 的模式决定 Executor 的启动方式。当前项目实现的是基于 Bubblewrap 的隔离运行。

| 模式 | 启动方式 |
| --- | --- |
| `direct` | 直接在宿主机启动 Executor，沿用宿主机的进程权限和运行环境。 |
| `srt` | 通过 Sandbox Runtime 启动 Executor，按策略限制文件系统和网络访问。 |
| `isolated` | 通过 Bubblewrap 启动 Executor。详见[隔离](Isolation.md)。 |
