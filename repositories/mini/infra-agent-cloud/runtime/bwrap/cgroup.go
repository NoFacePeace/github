package bwrap

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

func (r *BwrapRuntime) createExecutionCgroup(executionID string) (string, error) {
	dir := filepath.Join(r.Config.Cgroup.Root, fmt.Sprintf("execution-%x", sha256.Sum256([]byte(executionID))))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("create execution cgroup: %w", err)
	}
	if err := r.writeBwrapResourceLimits(dir); err != nil {
		return "", errors.Join(err, os.Remove(dir))
	}
	return dir, nil
}

// writeBwrapResourceLimits 将配置中的内存、CPU 和进程数限额写入本次执行的 cgroup v2 控制文件。
func (r *BwrapRuntime) writeBwrapResourceLimits(dir string) error {
	limits := r.Config.Cgroup.Limits
	for _, control := range []struct{ name, value string }{
		{"memory.max", strconv.FormatInt(limits.MemoryBytes, 10)},
		{"cpu.max", strconv.FormatInt(limits.CPUQuotaMicros, 10) + " 100000"},
		{"pids.max", strconv.FormatInt(limits.PIDs, 10)},
	} {
		// 只打开内核已提供的控制文件，控制器不可用时中止启动。
		file, err := os.OpenFile(filepath.Join(dir, control.name), os.O_WRONLY, 0)
		if err != nil {
			return fmt.Errorf("open cgroup %s: %w", control.name, err)
		}
		_, writeErr := io.WriteString(file, control.value)
		if err := errors.Join(writeErr, file.Close()); err != nil {
			return fmt.Errorf("write cgroup %s: %w", control.name, err)
		}
	}
	return nil
}

// inExecutionCgroup 在执行沙箱命令前将包装进程加入本轮 cgroup。
func inExecutionCgroup(ctx context.Context, dir, command string, args []string) *exec.Cmd {
	const script = `set -eu # 写入失败或读取未设置的变量时退出。
cgroup_dir=$1 # 取出第一个位置参数，也就是本次执行的 cgroup 目录。
shift # 移掉目录参数，让命令名成为新的 $1。

printf '%s\n' "$$" > "$cgroup_dir/cgroup.procs" # 将当前 shell 的 PID 加入 cgroup。
exec "$@" # 用剩余参数指定的命令替换当前 shell，保留 PID 和 cgroup 归属。`

	// -c 后的 bwrap-cgroup 是 $0，目录是 $1，随后是待执行的命令及其参数。
	launchArgs := []string{"-c", script, "bwrap-cgroup", dir, command}
	launchArgs = append(launchArgs, args...)
	return exec.CommandContext(ctx, "/bin/sh", launchArgs...)
}
