package runner

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"infra-agent-cloud/executor"
	"infra-agent-cloud/protocol"
	"infra-agent-cloud/runtime"
)

// startExecution 启动 Executor，成功后由后台协程收尾并注销执行。
func (r *Runner) startExecution(execution *activeExecution) error {
	ctx, job := execution.ctx, execution.job
	credentials, err := r.client.ClaimSecrets(ctx, job)
	if err != nil {
		return fmt.Errorf("claim execution secrets: %w", err)
	}
	expiresAt, err := r.renew(ctx, job)
	if err != nil {
		return err
	}

	execution.workers.Go(func() {
		if err := r.startExecutionRenewal(ctx, job, expiresAt); err != nil {
			execution.cancel()
			slog.Error("Execution lease renewal stopped", "executionID", job.MessageID, "error", err)
		}
	})

	spec := &executor.Spec{
		SchemaVersion:   "1",
		ExecutionID:     job.MessageID,
		TaskID:          job.TaskID,
		SessionID:       job.SessionID,
		Engine:          job.Engine,
		Prompt:          job.Prompt,
		ResumeSessionID: job.ExecutorSessionID,
		Config:          executor.Config{Model: job.Model, SystemPrompt: job.SystemPrompt},
	}
	var secrets *executor.Secrets
	if credentials != nil {
		secrets = &executor.Secrets{
			SchemaVersion:  spec.SchemaVersion,
			ExecutionID:    spec.ExecutionID,
			ProviderAPIKey: credentials.ProviderAPIKey,
			CodexAuthJSON:  credentials.CodexAuthJSON,
		}
	}
	handle, err := r.runtime.Start(ctx, spec, secrets)
	if err != nil {
		return err
	}
	execution.handle = handle

	go func() {
		defer r.unregisterExecution(execution)
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.Error("Execution panicked", "executionID", job.MessageID, "panic", recovered, "stack", string(debug.Stack()))
			}
		}()

		if err := r.consumeExecution(execution); err != nil {
			slog.Error("Failed to finish execution", "executionID", job.MessageID, "error", err)
		}
	}()
	return nil
}

func (r *Runner) consumeExecution(execution *activeExecution) (err error) {
	ctx, job := execution.ctx, execution.job
	handle := execution.handle
	var kind protocol.EventType
	defer func() {
		if err != nil {
			kind = protocol.EventTypeFailed
		}
		if kind != "" {
			err = errors.Join(err, r.publishEvent(ctx, execution, kind, nil, err))
		}
	}()

	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// 停止 Executor 时继续转发 stdout，直到输出读完或收尾超时。
	outputCtx, stopOutput := context.WithCancel(context.WithoutCancel(ctx))
	defer stopOutput()
	stdout := make(chan error, 1)
	go func() {
		err := r.readExecutionOutput(outputCtx, execution, handle.Stdout)
		stdout <- err
		if err != nil {
			cancel()
		}
	}()
	stderr := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, handle.Stderr)
		stderr <- err
		if err != nil {
			cancel()
		}
	}()

	exitCode, waitErr := r.runtime.Wait(waitCtx, handle)
	if waitErr != nil {
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		stopErr := r.runtime.Stop(stopCtx, handle)
		exitCode, waitErr = handle.WaitForExit(stopCtx)
		stop()
		if waitErr != nil {
			closeExecutionOutput(handle)
			return fmt.Errorf("stop executor: %w", errors.Join(stopErr, waitErr))
		}
		if stopErr != nil {
			slog.Warn("Executor exited after a stop error", "executionID", job.MessageID, "error", stopErr)
		}
	}

	cleanupCtx, cleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cleanup()
	defer closeExecutionOutput(handle)
	var stdoutErr error
	var stderrErr error
	select {
	case stdoutErr = <-stdout:
	case <-cleanupCtx.Done():
		stopOutput()
		stdoutErr = errors.New("executor stdout did not close")
	}
	select {
	case stderrErr = <-stderr:
	case <-cleanupCtx.Done():
		stderrErr = errors.New("executor stderr did not close")
	}
	if err := r.runtime.Destroy(cleanupCtx, handle); err != nil {
		return fmt.Errorf("destroy execution: %w", errors.Join(err, stdoutErr))
	}
	if stderrErr != nil {
		slog.Warn("Failed to drain executor stderr", "executionID", job.MessageID, "error", stderrErr)
	}
	if stdoutErr != nil {
		return stdoutErr
	}
	if ctx.Err() != nil {
		kind = protocol.EventTypeStopped
	} else if exitCode != 0 {
		return fmt.Errorf("executor exited with code %d", exitCode)
	} else {
		kind = protocol.EventTypeCompleted
	}
	return nil
}

func (r *Runner) readExecutionOutput(ctx context.Context, execution *activeExecution, stream io.Reader) error {
	scanner := bufio.NewScanner(stream)
	// 保持 Reader 对长事件行的支持，避免 Scanner 默认的 64 KiB 限制。
	scanner.Buffer(nil, math.MaxInt)
	for scanner.Scan() {
		payload := map[string]any{"data": scanner.Text()}
		if err := r.publishEvent(ctx, execution, protocol.EventTypeStdout, payload, nil); err != nil {
			return fmt.Errorf("publish executor stdout: %w", err)
		}
	}
	return scanner.Err()
}

func closeExecutionOutput(handle *runtime.Execution) {
	for _, stream := range []io.Reader{handle.Stdout, handle.Stderr} {
		if closer, ok := stream.(io.Closer); ok {
			_ = closer.Close()
		}
	}
}

// activeExecution 记录本轮执行的归属和取消入口，关闭 done 表示已完成收尾。
type activeExecution struct {
	job     *protocol.Job
	handle  *runtime.Execution
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	workers sync.WaitGroup
	seq     atomic.Int64
}

func newExecution(ctx context.Context, job *protocol.Job) *activeExecution {
	executionCtx, cancel := context.WithCancel(ctx)
	return &activeExecution{job: job, ctx: executionCtx, cancel: cancel, done: make(chan struct{})}
}

func (r *Runner) registerExecution(execution *activeExecution) error {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	sessionID := execution.job.SessionID
	if _, exists := r.active[sessionID]; exists {
		return errors.New("session is already executing")
	}
	r.active[sessionID] = execution
	return nil
}

func (r *Runner) unregisterExecution(execution *activeExecution) {
	execution.cancel()
	execution.workers.Wait()

	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	delete(r.active, execution.job.SessionID)
	close(execution.done)
}

func (r *Runner) stopExecution(ctx context.Context, command *Command) error {
	r.activeMu.Lock()
	active := r.active[command.SessionID]
	r.activeMu.Unlock()
	if active == nil || active.job.TaskID != command.TaskID || active.job.LeaseID != command.ExecutionToken {
		return nil
	}
	active.cancel()
	select {
	case <-active.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runner) stopExecutions(ctx context.Context) error {
	r.activeMu.Lock()
	active := make([]*activeExecution, 0, len(r.active))
	for _, execution := range r.active {
		execution.cancel()
		active = append(active, execution)
	}
	r.activeMu.Unlock()
	for _, execution := range active {
		select {
		case <-execution.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}
