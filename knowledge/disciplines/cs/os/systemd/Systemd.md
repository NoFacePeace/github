# systemd

systemd 是 Linux 的系统和服务管理器。在使用 systemd 作为初始化系统的 Linux 上，系统级 systemd 通常以 PID 1 运行，按单元之间的依赖关系启动系统，并在运行期间管理服务。使用 [systemctl](Systemctl.md) 可以查看和管理单元。

## 1. 服务单元

systemd 用单元（unit）描述它管理的对象。`.service` 单元描述服务如何启动，例如 `ExecStart=` 指定启动命令，`Restart=` 指定重启策略。`.target` 单元可以把多个单元组织成一组，例如 `multi-user.target` 对应多用户系统状态。

systemd 按照[单元文件搜索路径](Path.md)查找系统级服务的配置。

## 2. 配置服务

创建系统服务时，可以将 `.service` 文件写到 `/etc/systemd/system/`。软件包提供的服务可以通过覆盖配置调整。例如，以下配置让 Nginx 在失败后等待 5 秒再尝试重启。

```ini
[Service]
Restart=on-failure
RestartSec=5s
```

## 3. 立即启动与开机启动

`start` 启动当前运行中的系统上的服务。`enable` 根据单元文件的 `[Install]` 配置建立启用关系，常用于设置开机启动。

例如，若 `nginx.service` 的 `[Install]` 段包含 `WantedBy=multi-user.target`，执行 `enable` 会创建 `/etc/systemd/system/multi-user.target.wants/nginx.service` 符号链接。开机时，systemd 启动默认目标并处理其依赖。如果启动过程到达 `multi-user.target`，它就会通过这条依赖尝试启动 Nginx。服务也可以通过其他单元的依赖被启动。

## 4. 参考

- [systemd.unit 手册](https://www.freedesktop.org/software/systemd/man/latest/systemd.unit.html)
- [systemd.service 手册](https://www.freedesktop.org/software/systemd/man/latest/systemd.service.html)
