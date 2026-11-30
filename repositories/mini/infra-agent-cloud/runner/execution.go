package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"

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

func (r *Runner) consumeExecution(execution *activeExecution) error {
	ctx, job := execution.ctx, execution.job
	handle := execution.handle

	var outputs sync.WaitGroup
	outputs.Go(func() {
		if err := r.readExecutionOutput(ctx, execution, handle.Stdout); err != nil {
			slog.Warn("Failed to forward executor stdout", "executionID", job.MessageID, "error", err)
			if _, err := io.Copy(io.Discard, handle.Stdout); err != nil {
				slog.Warn("Failed to drain executor stdout", "executionID", job.MessageID, "error", err)
			}
		}
	})
	outputs.Go(func() {
		scanner := bufio.NewScanner(handle.Stderr)
		scanner.Buffer(nil, math.MaxInt)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.TrimSpace(line) != "" {
				slog.Warn("Executor stderr", "executionID", job.MessageID, "line", line)
			}
		}
		if err := scanner.Err(); err != nil {
			slog.Warn("Failed to read executor stderr", "executionID", job.MessageID, "error", err)
		}
	})

	if err := r.runtime.Wait(ctx, handle); err != nil {
		return err
	}

	outputs.Wait()
	if err := r.runtime.Destroy(ctx, handle); err != nil {
		return fmt.Errorf("destroy execution: %w", err)
	}
	return nil
}

func (r *Runner) readExecutionOutput(ctx context.Context, execution *activeExecution, stream io.Reader) error {
	scanner := bufio.NewScanner(stream)
	// 保持 Reader 对长事件行的支持，避免 Scanner 默认的 64 KiB 限制。
	scanner.Buffer(nil, math.MaxInt)
	for scanner.Scan() {
		var event protocol.Event
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			decodeErr := fmt.Errorf("decode executor event: %w", err)
			return errors.Join(decodeErr, r.publishEvent(ctx, execution, protocol.EventTypeFailed, nil, decodeErr))
		}
		var cause error
		if event.Error != "" {
			cause = errors.New(event.Error)
		}
		if err := r.publishEvent(ctx, execution, event.Type, event.Payload, cause); err != nil {
			return fmt.Errorf("publish executor event: %w", err)
		}
	}
	return scanner.Err()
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
