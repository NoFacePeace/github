package runner

import (
	"context"
	"errors"
	"log/slog"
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
	execution := newExecution(ctx, job)
	if err := r.registerExecution(execution); err != nil {
		execution.cancel()
		return r.publishEvent(ctx, execution, protocol.EventTypeFailed, nil, err)
	}
	if err := r.publishEvent(execution.ctx, execution, protocol.EventTypeAccepted, nil, nil); err != nil {
		r.unregisterExecution(execution)
		return err
	}
	if err := r.startExecution(execution); err != nil {
		r.unregisterExecution(execution)
		if ctxErr := execution.ctx.Err(); errors.Is(err, ctxErr) {
			return r.publishEvent(execution.ctx, execution, protocol.EventTypeStopped, nil, nil)
		}
		return r.publishEvent(execution.ctx, execution, protocol.EventTypeFailed, nil, err)
	}
	return nil
}
