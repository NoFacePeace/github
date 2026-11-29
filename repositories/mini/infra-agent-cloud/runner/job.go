package runner

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync/atomic"
	"time"

	"infra-agent-cloud/protocol"
)

func (r *Runner) consumeJobs(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		job, entryID, err := r.store.ClaimJob(ctx)
		if err != nil {
			slog.Error("Failed to claim runner job", "error", err)
			continue
		}
		if job == nil {
			continue
		}
		if err := r.handleJob(ctx, job); err != nil {
			slog.Error("Failed to handle runner job", "error", err)
		}
		if err := r.store.AckJob(ctx, entryID); err != nil {
			slog.Error("Failed to acknowledge runner job", "error", err)
		}
	}
}

func (r *Runner) handleJob(ctx context.Context, job *protocol.Job) error {
	if !time.Now().Before(job.LeaseExpiresAt) {
		slog.Warn("Skipping runner job with expired lease", "messageID", job.MessageID)
		return nil
	}
	var seq atomic.Int64
	publish := func(ctx context.Context, kind protocol.EventType, payload protocol.EventPayload, cause error) error {
		return r.publishEvent(ctx, job, seq.Add(1), kind, payload, cause)
	}
	executionCtx, cancel := context.WithCancel(ctx)
	unregister, err := r.registerExecution(job, cancel)
	if err != nil {
		cancel()
		return publish(ctx, protocol.EventTypeFailed, protocol.EventPayload{}, err)
	}
	var renewalDone chan struct{}
	var complete func() error
	finish := func() {
		cancel()
		if renewalDone != nil {
			<-renewalDone
		}
		unregister()
	}
	defer func() {
		// 没有拿到收尾函数时，由当前调用清理登记。
		if complete == nil {
			finish()
		}
	}()

	if err := publish(executionCtx, protocol.EventTypeAccepted, protocol.EventPayload{}, nil); err != nil {
		return err
	}
	secrets, err := r.client.ClaimSecrets(executionCtx, job)
	if executionCtx.Err() != nil {
		return publish(executionCtx, protocol.EventTypeStopped, protocol.EventPayload{}, nil)
	}
	if err != nil {
		return publish(executionCtx, protocol.EventTypeFailed, protocol.EventPayload{}, fmt.Errorf("claim execution secrets: %w", err))
	}
	expiresAt, err := r.renew(executionCtx, job)
	if err != nil {
		return publish(executionCtx, protocol.EventTypeFailed, protocol.EventPayload{}, err)
	}
	renewalDone = make(chan struct{})
	go func() {
		defer close(renewalDone)
		if err := r.startExecutionRenewal(executionCtx, job, expiresAt); err != nil {
			cancel()
			slog.Error("Execution lease renewal stopped", "executionID", job.MessageID, "error", err)
		}
	}()

	complete, err = r.startExecution(executionCtx, job, secrets, publish)
	if err != nil || complete == nil {
		return err
	}

	// 启动成功后把收尾交给后台，消费循环可以确认消息并领取下一条。
	go func() {
		defer finish()
		defer func() {
			if recovered := recover(); recovered != nil {
				slog.Error("Execution panicked", "executionID", job.MessageID, "panic", recovered, "stack", string(debug.Stack()))
			}
		}()
		if err := complete(); err != nil {
			slog.Error("Failed to finish execution", "executionID", job.MessageID, "error", err)
		}
	}()
	return nil
}
