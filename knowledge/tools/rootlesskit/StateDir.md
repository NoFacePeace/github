# RootlessKit 状态目录

`--state-dir=目录` 指定 RootlessKit 在哪里保存当前实例的运行状态。显式指定目录后，外部程序可以通过已知路径查找该实例的状态。省略这个选项时，RootlessKit 使用临时目录。

## 1. 目录里的文件

- `child_pid` 记录 RootlessKit 子进程在宿主机上的 PID，可用于定位进程。
- `api.sock` 是 RootlessKit 的管理套接字。`rootlessctl` 可以通过它查询这个实例的信息。

## 2. 使用示例

在 Linux 上以普通用户运行以下命令。`mktemp -d` 为本次运行创建独立目录，`printf` 打印路径，便于在另一个终端查找。

```sh
state_dir=$(mktemp -d) || exit 1
printf '%s\n' "$state_dir"
rootlesskit --state-dir="$state_dir" /bin/sh
```

保持这个 Shell 运行，在另一个终端将 `state_dir` 设为刚打印的路径，再执行以下命令。

```sh
cat "$state_dir/child_pid"
rootlessctl --socket="$state_dir/api.sock" info
```

并行启动多个 RootlessKit 实例时，每个实例使用自己的目录。例如，任务运行器可以把路径设为 `$network_dir/rootlesskit`，其中 `$network_dir` 是为本次任务分配的目录。

## 3. 参考

- [RootlessKit 官方仓库](https://github.com/rootless-containers/rootlesskit)
