package runtime

import (
	"context"
	"io"
)

// Execution 表示一次已启动的 Executor 执行。
type Execution struct {
	ExecutionID          string
	PID                  int
	InterruptPID         int
	InterruptProcessOnly bool
	Stdout               io.Reader
	Stderr               io.Reader

	// SendInput 仅在本轮保留控制输入管道时可用，调用方提供包含换行符的完整命令帧。
	SendInput func(ctx context.Context, input string) error
	// Wait 等待进程退出和两路输出读完或关闭，退出码非零时返回错误。
	Wait func(ctx context.Context) error
	// WaitForExit 等待进程退出，返回退出码。
	WaitForExit func(ctx context.Context) (int, error)
	// FailureReason 可选地读取运行环境记录的失败原因。
	FailureReason func(ctx context.Context) (string, error)
}
