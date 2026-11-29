package server

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"infra-agent-cloud/protocol"
)

type SessionStatus string

const (
	// SessionStatusRunning 覆盖排队、调度和执行阶段，表示本轮会话尚未结束。
	SessionStatusRunning   SessionStatus = "running"
	SessionStatusCompleted SessionStatus = "completed"
	SessionStatusFailed    SessionStatus = "failed"
	SessionStatusStopped   SessionStatus = "stopped"
)

type Session struct {
	ID       string
	TaskID   string
	RunnerID string
	// ExecutorSessionID 是引擎侧的会话标识，继续任务时复用以恢复上下文。
	ExecutorSessionID string
	Prompt            string
	Status            SessionStatus
	Error             string
	// CreatedAt 用于恢复扫描判断会话是否仍处于启动宽限期。
	CreatedAt time.Time
	// Dispatch 保存调度状态摘要，不保存提示词、执行租约或完整调度记录。
	Dispatch *SessionDispatch
}

// SessionDispatch 描述本轮会话的调度进度和结果。
type SessionDispatch struct {
	MessageID string
	Status    RecordStatus
	QueuedAt  time.Time
	Deadline  time.Time
	Error     string
}

func (s *service) StopSession(ctx context.Context, sessionID string) error {
	session, err := s.store.StopSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil {
		return errors.New("session not found")
	}
	if session.Status != SessionStatusStopped {
		return nil
	}
	// 停止状态已持久化，即使后面的操作失败，也唤醒后台调度进行补偿。
	s.wakeScheduler()
	cancelled, err := s.store.CancelQueuedRecord(ctx, sessionID)
	if err != nil {
		return err
	}
	if cancelled {
		return nil
	}
	lease, err := s.store.GetExecutionLease(ctx, sessionID)
	if err != nil {
		return err
	}
	if lease == nil {
		return nil
	}
	// 使用当前租约定位执行，重试复用命令 ID；租约和容量等待确认退出或到期后释放。
	return s.store.PublishCommand(ctx, &RunnerCommand{
		ID:             "stop:" + lease.ExecutionToken,
		Type:           RunnerCommandTypeStop,
		RunnerID:       lease.RunnerID,
		TaskID:         lease.TaskID,
		SessionID:      lease.SessionID,
		ExecutionToken: lease.ExecutionToken,
		ExpiresAt:      lease.ExecutionExpiresAt,
	})
}

func (s *service) runSession(ctx context.Context, task *Task, session *Session, version *AgentVersion) error {
	record := &Record{
		Job: protocol.Job{
			TaskID:            task.ID,
			SessionID:         session.ID,
			RunnerID:          session.RunnerID,
			ExecutorSessionID: session.ExecutorSessionID,
			Prompt:            session.Prompt,
			AgentVersionID:    task.AgentVersionID,
			Engine:            version.Engine,
			Model:             version.Model,
			SystemPrompt:      version.SystemPrompt,
		},
	}
	if err := s.submitRecord(ctx, record); err != nil {
		// 请求取消后仍尝试保存失败状态，但限制收尾耗时。
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		failErr := s.failSession(cleanupCtx, session.ID, err.Error())
		if failErr != nil {
			return errors.Join(err, fmt.Errorf("fail session after job submission error: %w", failErr))
		}
		return err
	}
	s.wakeScheduler()
	return nil
}

func (s *service) failSession(ctx context.Context, sessionID, reason string) error {
	if err := s.store.FailSession(ctx, sessionID, reason); err != nil {
		return err
	}
	record, err := s.store.GetRecord(ctx, sessionID)
	if err != nil {
		return err
	}
	if record == nil || record.Job.RunnerID == "" || record.Job.LeaseID == "" {
		return nil
	}
	if !time.Now().Before(record.Job.LeaseExpiresAt) {
		return nil
	}
	return s.store.PublishCommand(ctx, &RunnerCommand{
		ID:             rand.Text(),
		Type:           RunnerCommandTypeStop,
		RunnerID:       record.Job.RunnerID,
		TaskID:         record.Job.TaskID,
		SessionID:      record.Job.SessionID,
		ExecutionToken: record.Job.LeaseID,
		ExpiresAt:      record.Job.LeaseExpiresAt,
	})
}

func (s *service) recoverSessions(ctx context.Context) error {
	startupBefore := time.Now().Add(-5 * time.Minute)
	cursor := ""
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		sessions, nextCursor, err := s.store.ListRecoverableSessions(ctx, startupBefore, cursor, 100)
		if err != nil {
			return err
		}
		slog.Debug("Session recovery candidates loaded", "count", len(sessions))
		for _, session := range sessions {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := s.recoverSession(ctx, session.ID, startupBefore); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Warn("Session recovery requires retry", "sessionID", session.ID, "error", err)
			}
		}
		if nextCursor == "" {
			return nil
		}
		cursor = nextCursor
	}
}

// recoverSession 复查单条候选，调度未完成时交给调度器，已投递后的异常按执行租约处理。
// 当前跳过事件续期和终态事件回放，已有业务终态保持不变。
func (s *service) recoverSession(ctx context.Context, sessionID string, startupBefore time.Time) error {
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if session == nil || session.Status == SessionStatusCompleted {
		return nil
	}
	record, err := s.store.GetRecord(ctx, sessionID)
	if err != nil {
		return err
	}
	if record != nil && record.Status != RecordStatusDispatched {
		// 排队、投递重试及调度终态同步均由 pending 调度流程处理。
		s.wakeScheduler()
		return nil
	}
	lease, err := s.store.GetExecutionLease(ctx, sessionID)
	if err != nil {
		return err
	}
	if lease != nil {
		if session.Status != SessionStatusFailed && session.Status != SessionStatusStopped {
			return nil
		}
		// 按当前租约补发幂等停止命令；不提前释放执行租约和容量。
		return s.store.PublishCommand(ctx, &RunnerCommand{
			ID:             "stop:" + lease.ExecutionToken,
			Type:           RunnerCommandTypeStop,
			RunnerID:       lease.RunnerID,
			TaskID:         lease.TaskID,
			SessionID:      lease.SessionID,
			ExecutionToken: lease.ExecutionToken,
			ExpiresAt:      lease.ExecutionExpiresAt,
		})
	}
	if session.Status != SessionStatusRunning {
		return nil
	}
	if session.CreatedAt.IsZero() || session.CreatedAt.After(startupBefore) {
		return nil
	}
	// 写入前由 Store 复查，避免扫描期间已有终态或新租约时被误标为失败。
	_, err = s.store.FailSessionIfLeaseExpired(ctx, sessionID, startupBefore, "execution lease expired")
	return err
}
