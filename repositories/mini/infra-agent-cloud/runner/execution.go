package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"infra-agent-cloud/executor"
	"infra-agent-cloud/protocol"
	"infra-agent-cloud/runtime"
)

type executionEventPublisher func(ctx context.Context, kind protocol.EventType, payload protocol.EventPayload, cause error) error

// startExecution 只在 Executor 启动成功时返回非空的收尾函数。
func (r *Runner) startExecution(ctx context.Context, job *protocol.Job, secrets *executor.Secrets, publish executionEventPublisher) (func() error, error) {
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
	kind := protocol.EventTypeStopped
	var cause error
	if ctx.Err() == nil {
		handle, err := r.runtime.Start(ctx, spec, secrets)
		switch {
		case err == nil:
			return func() error {
				event, err := r.consumeExecution(ctx, job, spec, handle, publish)
				if err != nil {
					return errors.Join(err, publish(ctx, protocol.EventTypeFailed, protocol.EventPayload{}, err))
				}
				var terminalErr error
				if event.Error != "" {
					terminalErr = errors.New(event.Error)
				}
				return publish(ctx, event.Type, event.Payload, terminalErr)
			}, nil
		case ctx.Err() == nil:
			kind = protocol.EventTypeFailed
			cause = err
		}
	}
	return nil, publish(ctx, kind, protocol.EventPayload{}, cause)
}

type executionOutput struct {
	terminal   protocol.Event
	err        error
	publishErr error
}

func (r *Runner) consumeExecution(ctx context.Context, job *protocol.Job, spec *executor.Spec, handle *runtime.Execution, publish executionEventPublisher) (protocol.Event, error) {
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stdout := make(chan executionOutput, 1)
	go func() {
		output := r.readExecutionEvents(waitCtx, spec, handle.Stdout, publish)
		stdout <- output
		if output.err != nil || output.publishErr != nil {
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

	exitCode, waitErr := handle.Wait(waitCtx)
	if waitErr != nil {
		stopCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		stopErr := r.runtime.Stop(stopCtx, handle)
		exitCode, waitErr = handle.WaitForExit(stopCtx)
		stop()
		if waitErr != nil {
			closeExecutionOutput(handle)
			return protocol.Event{}, fmt.Errorf("stop executor: %w", errors.Join(stopErr, waitErr))
		}
		if stopErr != nil {
			slog.Warn("Executor exited after a stop error", "executionID", job.MessageID, "error", stopErr)
		}
	}

	cleanupCtx, cleanup := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cleanup()
	defer closeExecutionOutput(handle)
	var output executionOutput
	var stderrErr error
	select {
	case output = <-stdout:
	case <-cleanupCtx.Done():
		output.err = errors.New("executor stdout did not close")
	}
	select {
	case stderrErr = <-stderr:
	case <-cleanupCtx.Done():
		stderrErr = errors.New("executor stderr did not close")
	}
	if err := r.runtime.Destroy(cleanupCtx, handle); err != nil {
		return protocol.Event{}, fmt.Errorf("destroy execution: %w", errors.Join(err, output.publishErr))
	}
	if stderrErr != nil {
		slog.Warn("Failed to drain executor stderr", "executionID", job.MessageID, "error", stderrErr)
	}
	if output.publishErr != nil {
		return protocol.Event{}, output.publishErr
	}
	if output.err == nil && output.terminal.Type == protocol.EventTypeCompleted && exitCode == 0 {
		return output.terminal, nil
	}
	if ctx.Err() != nil {
		if output.terminal.Type == protocol.EventTypeStopped {
			return output.terminal, nil
		}
		return protocol.Event{Type: protocol.EventTypeStopped}, nil
	}
	if output.err != nil {
		return protocol.Event{Type: protocol.EventTypeFailed, Error: output.err.Error()}, nil
	}
	if output.terminal.Type == protocol.EventTypeCompleted {
		return protocol.Event{
			Type:  protocol.EventTypeFailed,
			Error: fmt.Sprintf("executor exited with code %d after reporting completion", exitCode),
		}, nil
	}
	return output.terminal, nil
}

func (r *Runner) readExecutionEvents(ctx context.Context, spec *executor.Spec, stream io.Reader, publish executionEventPublisher) (output executionOutput) {
	reader := bufio.NewReader(stream)
	for seq := int64(1); ; seq++ {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && errors.Is(err, io.EOF) {
			if output.terminal.Type == "" {
				output.err = errors.New("executor exited without a terminal event")
			}
			return output
		}
		if err != nil && !errors.Is(err, io.EOF) {
			output.err = fmt.Errorf("read executor event: %w", err)
			return output
		}
		var event executor.Event
		decoder := json.NewDecoder(bytes.NewReader(line))
		decoder.UseNumber()
		if decoder.Decode(&event) != nil || decoder.Decode(new(json.RawMessage)) != io.EOF ||
			event.ExecutionID != spec.ExecutionID || event.SchemaVersion != spec.SchemaVersion ||
			event.Seq != seq || event.Type == "" || output.terminal.Type != "" {
			output.err = fmt.Errorf("invalid executor event at sequence %d", seq)
			return output
		}
		switch event.Type {
		case executor.EventTypeCompleted, executor.EventTypeFailed, executor.EventTypeStopped:
			result, err := json.Marshal(event.Payload["result"])
			final := protocol.Event{Type: protocol.EventType(event.Type), Payload: protocol.EventPayload{Output: &event}}
			if err != nil || json.Unmarshal(result, &final.Payload.Result) != nil || final.Payload.Result == nil {
				output.err = errors.New("invalid executor terminal result")
				return output
			}
			final.Error = final.Payload.Result.Error
			output.terminal = final
		default:
			kind := protocol.EventTypeOutput
			if event.Type == executor.EventTypeStarted {
				kind = protocol.EventTypeStarted
			}
			if ctx.Err() == nil {
				if err := publish(ctx, kind, protocol.EventPayload{Output: &event}, nil); err != nil && ctx.Err() == nil {
					output.publishErr = fmt.Errorf("publish executor event: %w", err)
					return output
				}
			}
		}
	}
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
	job    *protocol.Job
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *Runner) registerExecution(job *protocol.Job, cancel context.CancelFunc) (func(), error) {
	r.activeMu.Lock()
	defer r.activeMu.Unlock()
	if _, exists := r.active[job.SessionID]; exists {
		return nil, errors.New("session is already executing")
	}
	active := &activeExecution{job: job, cancel: cancel, done: make(chan struct{})}
	r.active[job.SessionID] = active
	return func() {
		r.activeMu.Lock()
		defer r.activeMu.Unlock()
		delete(r.active, job.SessionID)
		close(active.done)
	}, nil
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
