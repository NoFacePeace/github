# 隔离

当前项目使用 Bubblewrap 在隔离环境中启动 Executor。

## 1. cgroup v2 资源限制

Runtime 创建本次执行的 cgroup，写入内存、CPU 和进程数限额。外层 shell 启动后先加入该 cgroup，后续进程继承其归属。

## 2. RootlessKit 网络隔离

外层 shell 加入 cgroup 后，若 `NetworkIsolation` 为 `true`，则启动 RootlessKit 创建独立的网络命名空间。为 `false` 时沿用宿主机网络。

### 2.1 出网

RootlessKit 通过 `--net=slirp4netns` 提供出网。Executor 的流量先经过沙箱的网络命名空间，再由 slirp4netns 经宿主机网络发出。

`--disable-host-loopback` 阻止通过这个网络后端访问宿主机的 loopback。当前实现没有对其他出网目的地址加额外的防火墙规则，宿主机能够访问的其他地址仍可能可达。

### 2.2 出网过滤参考方案

1. 启动 RootlessKit 前，用 `ip -j -4 address show` 收集宿主机接口上的 IPv4 地址。
2. RootlessKit 创建网络命名空间后，在其中启动内层 shell。脚本用 `ip6tables` 拒绝经非回环接口发出的 IPv6 流量，用 `iptables` 拒绝经非回环接口发往宿主机 IPv4 地址和 `0.0.0.0/8` 的流量。
3. 规则设置成功后，内层 shell 用 `exec` 启动 Bubblewrap，Executor 继承已配置的网络命名空间。设置规则失败时终止启动。

这些规则按目的地址过滤出网，其他 IPv4 流量仍可经 slirp4netns 发出。

## 3. Bubblewrap 沙箱

### 3.1 用户、进程和主机名

Bubblewrap 创建独立的用户、PID 和 UTS 命名空间。

### 3.2 文件系统

Bubblewrap 在独立的挂载命名空间中，将系统文件和 Executor 只读挂载，将任务目录可写挂载。

### 3.3 权限和系统调用

在启动 Executor 前，Bubblewrap 通过 `--cap-drop ALL` 移除沙箱进程的 Linux capabilities，并加载 seccomp 过滤规则，限制 Executor 可调用的 Linux 系统调用。
