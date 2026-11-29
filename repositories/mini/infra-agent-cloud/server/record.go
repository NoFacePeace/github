package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"infra-agent-cloud/protocol"
)

const jobClaimTTL = 30 * time.Second

type RecordStatus string

const (
	RecordStatusQueued      RecordStatus = "queued"
	RecordStatusDispatching RecordStatus = "dispatching"
	RecordStatusDispatched  RecordStatus = "dispatched"
	RecordStatusFailed      RecordStatus = "failed"
	RecordStatusCancelled   RecordStatus = "cancelled"
)

// Record 保存 Server 的调度状态和投递所需的执行参数。
type Record struct {
	Status   RecordStatus `json:"status"`
	Error    string       `json:"error"`
	QueuedAt time.Time    `json:"queued_at"`
	// LeaseID 和 LeaseExpiresAt 记录取得调度租约时的 ID 和到期时间。
	LeaseID        string    `json:"lease_id"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	// Deadline 是排队调度的截止时间。
	Deadline time.Time `json:"deadline"`
	// Job 保存执行参数。选定 Runner 后补齐租约，投递重试复用已保存的消息。
	Job protocol.Job `json:"job"`
}

func (s *service) submitRecord(ctx context.Context, record *Record) error {
	if record.Job.MessageID == "" {
		record.Job.MessageID = rand.Text()
	}
	if record.Status == "" {
		record.Status = RecordStatusQueued
	}
	if record.QueuedAt.IsZero() {
		record.QueuedAt = time.Now()
	}
	if record.Deadline.IsZero() {
		record.Deadline = record.QueuedAt.Add(s.config.Scheduler.QueueTimeout)
	}
	return s.store.EnqueueRecord(ctx, record)
}

func (s *service) dispatchPending(ctx context.Context) error {
	sessionIDs, err := s.store.ListPendingSessionIDs(ctx)
	if err != nil {
		return err
	}
	for _, sessionID := range sessionIDs {
		if err := s.dispatchPendingJob(ctx, sessionID); err != nil {
			// 单条失败保留待调度记录，继续处理其他记录。
			slog.Warn("Job dispatch requires recovery", "sessionID", sessionID, "error", err)
		}
	}
	return nil
}

// dispatchPendingJob 处理单条调度记录，返回时尝试释放已获取的调度锁。
func (s *service) dispatchPendingJob(ctx context.Context, sessionID string) (err error) {
	leaseID, leaseExpiresAt, err := s.store.ClaimRecord(ctx, sessionID, jobClaimTTL)
	if err != nil {
		return err
	}
	if leaseID == "" {
		return nil
	}
	defer func() {
		err = errors.Join(err, s.store.ReleaseRecordClaim(ctx, sessionID, leaseID))
	}()
	renewCtx, cancelRenewal := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := s.startRecordClaimRenewal(renewCtx, sessionID, leaseID); err != nil {
			cancelRenewal(err)
		}
	})
	// 先取消并等待续期退出，再释放调度锁。
	renewalStopped := errors.New("job claim renewal stopped")
	defer func() {
		cancelRenewal(renewalStopped)
		wg.Wait()
		if cause := context.Cause(renewCtx); cause != renewalStopped {
			err = errors.Join(err, cause)
		}
	}()

	record, err := s.store.GetRecord(renewCtx, sessionID)
	if err != nil {
		return err
	}
	if record == nil {
		return nil
	}
	record.LeaseID = leaseID
	record.LeaseExpiresAt = leaseExpiresAt
	if record.Status == RecordStatusQueued {
		// 准备前同步排队状态，业务层可能根据最新 Session 取消排队。
		if _, err := s.syncSessionDispatch(renewCtx, record); err != nil {
			return err
		}
		latest, err := s.store.GetRecord(renewCtx, sessionID)
		if err != nil {
			return err
		}
		if latest == nil || latest.Status != RecordStatusQueued {
			return nil
		}
		record = latest
		record.LeaseID = leaseID
		record.LeaseExpiresAt = leaseExpiresAt
	}
	if record.Status == RecordStatusQueued && !record.Deadline.IsZero() && !time.Now().Before(record.Deadline) {
		failed := *record
		failed.Status = RecordStatusFailed
		failed.Error = "job dispatch deadline exceeded"
		// 先保存调度失败，再由后面的统一入口同步 Session。
		saved, err := s.store.SaveRecord(renewCtx, &failed, leaseID)
		if err != nil {
			return err
		}
		if !saved {
			return nil
		}
		*record = failed
	}
	if record.Status == RecordStatusQueued {
		lease, err := s.store.GetExecutionLease(renewCtx, record.Job.SessionID)
		if err != nil {
			return err
		}
		if lease != nil {
			// queued 尚无可发布的固定消息，先清理遗留预占。
			released, err := s.store.ReleaseLease(renewCtx, record.Job.SessionID, lease.RunnerID, lease.ExecutionToken)
			if err != nil {
				return err
			}
			if !released {
				return nil
			}
		}
		runners, err := s.store.ListRunners(renewCtx)
		if err != nil {
			return err
		}
		var selected *Runner
		for i := range runners {
			runner := &runners[i]
			if record.Job.RunnerID != "" && runner.ID != record.Job.RunnerID {
				continue
			}
			if runner.Status != RunnerStatusOnline ||
				!slices.Contains(runner.Engines, record.Job.Engine) ||
				(record.Job.RunnerID == "" && runner.ActiveSessions >= runner.Capacity) {
				continue
			}
			selected = runner
			break
		}
		if selected == nil {
			return errors.New("no available compatible runner")
		}
		lease, err = s.store.ReserveLease(renewCtx, record.Job.TaskID, record.Job.SessionID, selected.ID, selected.Capacity, 5*time.Minute)
		if err != nil {
			return err
		}
		record.Job.RunnerID = lease.RunnerID
		record.Job.LeaseID = lease.ExecutionToken
		record.Job.LeaseExpiresAt = lease.ExecutionExpiresAt
		record.Status = RecordStatusDispatching
		// 固定消息持久化成功后才允许投递；保存结果不确定时保留租约供后续恢复。
		saved, err := s.store.SaveRecord(renewCtx, record, leaseID)
		if err != nil {
			return err
		}
		if !saved {
			return nil
		}
	}
	if record.Status == RecordStatusDispatching {
		// 调度记录保存后更新 Session 绑定；重试时同样补写，成功后才投递。
		if err := s.store.UpdateSessionRunner(renewCtx, record.Job.SessionID, record.Job.RunnerID); err != nil {
			return err
		}
		dispatchErr := s.store.PublishJob(renewCtx, &record.Job, s.config.Scheduler.RunnerJobsMaxLen)
		if renewCtx.Err() != nil {
			return renewCtx.Err()
		}
		result := *record
		result.Status = RecordStatusDispatched
		if dispatchErr != nil {
			if !errors.Is(dispatchErr, ErrExecutionLeaseExpired) && !errors.Is(dispatchErr, ErrDispatchConflict) {
				return dispatchErr
			}
			// 确定失败先保存调度结果，再交给后面的业务同步和收尾；其他错误保留原阶段重试。
			result.Status = RecordStatusFailed
			result.Error = dispatchErr.Error()
		}
		saved, err := s.store.SaveRecord(renewCtx, &result, leaseID)
		if err != nil {
			return err
		}
		if !saved {
			return errors.New("job dispatch confirmation rejected")
		}
		*record = result
	}
	settled, err := s.syncSessionDispatch(renewCtx, record)
	if err != nil {
		return err
	}
	if !settled {
		return nil
	}
	if record.Status == RecordStatusDispatched || record.Status == RecordStatusFailed || record.Status == RecordStatusCancelled {
		_, err = s.store.AcknowledgeRecord(renewCtx, record.Job.SessionID, leaseID)
		return err
	}
	return nil
}

// syncSessionDispatch 统一复查最新 Session、同步调度摘要，并处理失败、取消排队及停止补偿。
// 调度层须先分类异常并保存调度结果，本方法仅同步已形成的调度状态。
// 返回 true 表示业务处理完成，允许调度收尾；false 表示仍需补偿，保留待调度记录。
func (s *service) syncSessionDispatch(ctx context.Context, record *Record) (bool, error) {
	session, err := s.store.UpdateSessionDispatch(ctx, record.Job.SessionID, &SessionDispatch{
		MessageID: record.Job.MessageID,
		Status:    record.Status,
		QueuedAt:  record.QueuedAt,
		Deadline:  record.Deadline,
		Error:     record.Error,
	})
	if err != nil {
		return false, err
	}
	if session == nil {
		return false, errors.New("session not found")
	}
	if session.Status == SessionStatusRunning {
		return true, nil
	}
	// queued 尚未形成固定执行消息；没有执行 token 的失败或取消也只可能留下未发布的预占。
	unpublished := record.Status == RecordStatusQueued ||
		((record.Status == RecordStatusFailed || record.Status == RecordStatusCancelled) && record.Job.LeaseID == "")
	if record.Status == RecordStatusQueued {
		cancelled := *record
		cancelled.Status = RecordStatusCancelled
		saved, err := s.store.SaveRecord(ctx, &cancelled, record.LeaseID)
		if err != nil {
			return false, err
		}
		if !saved {
			return false, nil
		}
		*record = cancelled
		s.wakeScheduler()
	}
	if !unpublished && session.Status == SessionStatusCompleted {
		return true, nil
	}
	lease, err := s.store.GetExecutionLease(ctx, record.Job.SessionID)
	if err != nil {
		return false, err
	}
	if lease == nil {
		return true, nil
	}
	if unpublished {
		// 明确尚未发布的预占可以直接释放；token 已变化时保留记录，交给后续扫描复查。
		released, err := s.store.ReleaseLease(ctx, record.Job.SessionID, lease.RunnerID, lease.ExecutionToken)
		if err != nil {
			return false, err
		}
		if released {
			s.wakeScheduler()
		}
		return released, nil
	}
	// 已进入投递阶段时按当前租约发送停止命令，重试复用命令 ID，不提前释放执行容量。
	if err := s.store.PublishCommand(ctx, &RunnerCommand{
		ID:             "stop:" + lease.ExecutionToken,
		Type:           RunnerCommandTypeStop,
		RunnerID:       lease.RunnerID,
		TaskID:         lease.TaskID,
		SessionID:      lease.SessionID,
		ExecutionToken: lease.ExecutionToken,
		ExpiresAt:      lease.ExecutionExpiresAt,
	}); err != nil {
		return false, err
	}
	return false, nil
}

// startRecordClaimRenewal 定期续期，直到上下文取消或续期失败。
func (s *service) startRecordClaimRenewal(ctx context.Context, sessionID, leaseID string) error {
	ticker := time.NewTicker(jobClaimTTL / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := s.renewRecordClaim(ctx, sessionID, leaseID); err != nil {
				return err
			}
		}
	}
}

func (s *service) renewRecordClaim(ctx context.Context, sessionID, leaseID string) error {
	ok, err := s.store.RenewRecordClaim(ctx, sessionID, leaseID, jobClaimTTL)
	if err != nil {
		return fmt.Errorf("renew job claim: %w", err)
	}
	if !ok {
		return errors.New("job claim is no longer valid")
	}
	return nil
}
