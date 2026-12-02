# RootlessKit

RootlessKit 是一个 Linux 命令行工具，让普通用户可以在基于命名空间的隔离环境中运行程序。Docker、containerd 和 BuildKit 的 rootless 模式都可以用它准备运行环境。

## 1. 使用格式

```text
rootlesskit [RootlessKit 选项] 命令 [命令参数...]
```

把 RootlessKit 自己的选项放在命令之前。RootlessKit 会在隔离环境中启动指定命令，并把命令后面的参数传给它。例如，下面的 `--config` 和 `./config.toml` 都会传给 `./myprogram`。

```sh
rootlesskit ./myprogram --config ./config.toml
```

要在同一个环境中执行多条 Shell 命令，可以启动 `/bin/sh`，由它解析 `-c` 后面的命令字符串。

```sh
rootlesskit /bin/sh -c 'id -u; pwd'
```

## 2. 用户身份与文件系统

RootlessKit 创建用户命名空间和挂载命名空间，并在其中启动指定的命令。用户命名空间可以将宿主机普通用户的 UID 和 GID 映射为环境内的 `0`，使程序获得该命名空间内的 root 身份。在宿主机上，进程的身份仍受 UID 和 GID 映射约束。

运行 RootlessKit 需要 Linux 允许相应的非特权用户命名空间。使用从属 UID 和 GID 范围时，还需要相应的映射配置和工具，例如 `/etc/subuid`、`/etc/subgid`、`newuidmap` 和 `newgidmap`。

### 2.1 比较环境内外的用户 ID

在 Linux 上以普通用户运行以下命令。

```sh
id -u
rootlesskit id -u
```

第一条命令输出宿主机上的用户 ID，例如 `1000`。第二条命令在 RootlessKit 创建的用户命名空间内运行 `id -u`，成功时输出 `0`。

## 3. 网络与端口转发

默认情况下，RootlessKit 复用宿主机的网络命名空间。需要独立网络时，可以选择网络驱动，例如用 `--net=slirp4netns` 新建网络命名空间，并通过 `slirp4netns` 提供用户态网络连接。入站端口转发由端口驱动单独配置。

### 3.1 启用并检查独立网络

在 Linux 上安装 `slirp4netns` 后，运行以下命令比较环境内外的网络命名空间。

```sh
readlink /proc/self/ns/net
rootlesskit --net=slirp4netns readlink /proc/self/ns/net
```

两条命令都输出形如 `net:[4026531840]` 的标识。成功创建独立网络命名空间后，第二条命令输出的编号与第一条不同。

## 4. 运行状态目录

`--state-dir` 指定当前实例存放运行状态的位置。参见[状态目录](StateDir.md)，了解如何查找子进程 PID 和连接管理套接字。

## 5. 参考

- [RootlessKit 官方仓库](https://github.com/rootless-containers/rootlesskit)
- [RootlessKit 网络驱动文档](https://github.com/rootless-containers/rootlesskit/blob/master/docs/network.md)
