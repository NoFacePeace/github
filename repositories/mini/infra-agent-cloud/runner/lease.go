package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"infra-agent-cloud/protocol"
)

func (r *Runner) renew(ctx context.Context, job *protocol.Job) (time.Time, error) {
	return r.client.RenewExecution(ctx, job)
}

// startExecutionRenewal 从首次确认的到期时间开始周期续约。
func (r *Runner) startExecutionRenewal(ctx context.Context, job *protocol.Job, expiresAt time.Time) error {
	retrying := false
	for {
		delay := time.Until(expiresAt) / 3
		if retrying {
			delay = min(r.config.Lease.MaxRetryDelay, delay)
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		next, err := r.renew(ctx, job)
		if err != nil {
			if !time.Now().Before(expiresAt) {
				return fmt.Errorf("execution lease expired after renewal failed: %w", err)
			}
			slog.Warn("Failed to renew execution lease", "executionID", job.MessageID)
			retrying = true
			continue
		}
		if !next.After(time.Now()) {
			return errors.New("renewed execution lease is already expired")
		}
		expiresAt = next
		retrying = false
	}
}
