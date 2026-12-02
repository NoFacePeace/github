# systemd 单元文件路径

## 1. 系统级单元的搜索路径

systemd 在预定目录中按名称查找系统级单元文件。常见位置如下。

- `/usr/lib/systemd/system/` 通常存放软件包提供的单元文件，部分发行版使用 `/lib/systemd/system/`。
- `/etc/systemd/system/` 通常存放管理员创建的单元文件和覆盖配置。

## 2. 查看单元文件位置

安装 Nginx 后，软件包通常已提供 `nginx.service`。`systemctl cat` 会显示磁盘上的主单元文件和覆盖配置的路径与内容。`FragmentPath` 显示 systemd 当前加载的主文件路径。

```sh
systemctl cat nginx.service
systemctl show nginx.service -p FragmentPath --value
```

## 3. 链接搜索路径之外的单元文件

如果 `myapp.service` 放在 `/opt/myapp/`，可以执行 `sudo systemctl link /opt/myapp/myapp.service`。该命令在搜索路径中创建指向原文件的符号链接，之后可以用 `myapp.service` 这个名称操作单元。

也可以执行 `sudo systemctl enable /opt/myapp/myapp.service`。传入绝对路径时，`enable` 会创建指向原文件的链接，并根据 `[Install]` 配置建立启用关系。原文件所在的文件系统必须在 systemd 开机读取单元时可访问。
