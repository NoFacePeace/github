# sh

`/bin/sh` 是 Unix-like 系统上 `sh` 命令解释器的常见路径，具体实现因系统而异。

## 1. 执行命令字符串

`-c` 让 `sh` 读取紧跟在它后面的一个参数，并将其作为 Shell 命令执行。

```sh
/bin/sh -c 'echo hello; pwd'
```

外层 Shell 处理单引号，把其中的 `echo hello; pwd` 作为一个完整参数传给 `/bin/sh`。`/bin/sh` 再解析字符串里的分号，依次执行 `echo hello` 和 `pwd`，分别打印 `hello` 和当前工作目录。

## 2. 向命令字符串传参

命令字符串之后的第一个参数赋给 `$0`，其余参数依次赋给 `$1`、`$2` 等。

```sh
/bin/sh -c 'printf "%s\n" "$1"' sh 'hello world'
```

这里 `$0` 是 `sh`，`$1` 是 `hello world`。命令中的 `"$1"` 保留了参数里的空格。
