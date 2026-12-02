# systemctl

`systemctl` 是查看和管理 systemd 单元的命令行工具。下面以系统级服务 `nginx.service` 为例。

## 1. 查看服务状态

| 命令 | 作用 |
| --- | --- |
| `systemctl status nginx.service` | 查看服务状态和近期日志。 |
| `systemctl is-active nginx.service` | 检查服务当前是否处于活动状态。 |
| `systemctl is-enabled nginx.service` | 检查服务的启用状态。 |

## 2. 启动、停止与重启

| 命令 | 作用 |
| --- | --- |
| `sudo systemctl start nginx.service` | 立即启动服务。 |
| `sudo systemctl stop nginx.service` | 停止服务。 |
| `sudo systemctl restart nginx.service` | 重启服务。如果服务尚未运行，则启动它。 |

## 3. 设置开机启动

| 命令 | 作用 |
| --- | --- |
| `sudo systemctl enable nginx.service` | 根据 `[Install]` 配置创建启用所需的符号链接。 |
| `sudo systemctl disable nginx.service` | 移除启用用的符号链接。 |
| `sudo systemctl enable --now nginx.service` | 启用服务并立即启动。 |
| `sudo systemctl disable --now nginx.service` | 禁用服务并立即停止。 |

## 4. 编辑和重新加载配置

执行 `sudo systemctl edit nginx.service`，保存后会创建或更新 `/etc/systemd/system/nginx.service.d/override.conf`，并让 systemd 重新加载单元配置。

直接用编辑器或 `tee` 写入单元文件或覆盖配置后，执行 `sudo systemctl daemon-reload` 让 systemd 重新读取配置。如果修改的是 `ExecStart=`，再执行 `sudo systemctl restart nginx.service`，让服务按新的启动命令运行。

## 5. 参考

- [systemctl 手册](https://www.freedesktop.org/software/systemd/man/latest/systemctl.html)
