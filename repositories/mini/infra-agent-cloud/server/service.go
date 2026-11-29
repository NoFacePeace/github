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

// SaveDraftInput 保存草稿的输入，配置字段后续补充。
type SaveDraftInput struct{}

// InvokeTaskInput 定义任务执行输入，TaskID 为空时创建任务，否则继续已有任务。
type InvokeTaskInput struct {
	AgentID string
	TaskID  string
	Prompt  string
}

// Service 定义 Agent 管理、草稿编辑、版本发布和任务执行的业务接口。
type Service interface {
	// CreateAgent 创建 Agent，同时创建初始草稿。
	CreateAgent(ctx context.Context) (*Agent, error)
	GetAgent(ctx context.Context, agentID string) (*Agent, error)
	ListAgents(ctx context.Context) ([]Agent, error)

	GetDraft(ctx context.Context, agentID string) (*AgentVersion, error)
	// SaveDraft 保存草稿，有则更新，无则创建。
	SaveDraft(ctx context.Context, agentID string, input SaveDraftInput) error

	// SaveVersion 将当前草稿保存为不可修改的版本快照，保留草稿。
	SaveVersion(ctx context.Context, agentID string) (*AgentVersion, error)
	GetVersion(ctx context.Context, versionID string) (*AgentVersion, error)
	ListVersions(ctx context.Context, agentID string) ([]AgentVersion, error)

	// PublishVersion 校验版本归属，并更新 Agent 的当前发布版本。
	PublishVersion(ctx context.Context, agentID, versionID string) error

	// InvokeTask 创建任务或继续已有任务，并发起一轮执行。
	InvokeTask(ctx context.Context, input InvokeTaskInput) (*Task, error)
	// StopSession 持久化业务停止状态，再取消排队或发送停止命令；不保证远程执行已退出。
	StopSession(ctx context.Context, sessionID string) error
}

type service struct {
	store         Store
	config        Config
	schedulerWake chan struct{}
}

// NewService 创建服务并启动调度循环，ctx 应使用服务生命周期的上下文。
func NewService(ctx context.Context, store Store) *service {
	return NewServiceWithConfig(ctx, store, DefaultConfig())
}

// NewServiceWithConfig 使用传入的配置创建服务并启动调度循环。
func NewServiceWithConfig(ctx context.Context, store Store, config Config) *service {
	defaults := DefaultConfig().Scheduler
	if config.Scheduler.ScanInterval <= 0 {
		config.Scheduler.ScanInterval = defaults.ScanInterval
	}
	if config.Scheduler.RunnerJobsMaxLen <= 0 {
		config.Scheduler.RunnerJobsMaxLen = defaults.RunnerJobsMaxLen
	}
	s := &service{
		store:         store,
		config:        config,
		schedulerWake: make(chan struct{}, 1),
	}
	go s.runScheduler(ctx)
	return s
}

func (s *service) InvokeTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	if input.TaskID != "" {
		return s.resumeTask(ctx, input)
	}
	return s.createTask(ctx, input)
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

func (s *service) createTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	agent, err := s.store.GetAgent(ctx, input.AgentID)
	if err != nil {
		return nil, err
	}
	if agent.PublishedVersionID == "" {
		return nil, errors.New("agent has no published version")
	}
	version, err := s.store.GetVersion(ctx, agent.PublishedVersionID)
	if err != nil {
		return nil, err
	}
	if version.AgentID != agent.ID || version.Status != AgentVersionStatusSaved {
		return nil, errors.New("invalid published agent version")
	}

	task := &Task{
		ID:             rand.Text(),
		AgentID:        agent.ID,
		AgentVersionID: version.ID,
	}
	if err := s.store.CreateTask(ctx, task); err != nil {
		return nil, err
	}

	session := &Session{
		ID:        rand.Text(),
		TaskID:    task.ID,
		Prompt:    input.Prompt,
		Status:    SessionStatusRunning,
		CreatedAt: time.Now(),
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return nil, err
	}

	if err := s.runSession(ctx, task, session, version); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *service) resumeTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	task, err := s.store.GetTask(ctx, input.TaskID)
	if err != nil {
		return nil, err
	}
	lastSession, err := s.store.GetLastSession(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	if lastSession != nil && lastSession.Status == SessionStatusRunning {
		return nil, errors.New("task already has an active session")
	}
	// 继续任务始终沿用 Task 绑定的版本，不读取 Agent 当前发布版本或草稿。
	version, err := s.store.GetVersion(ctx, task.AgentVersionID)
	if err != nil {
		return nil, err
	}
	session := &Session{
		ID:        rand.Text(),
		TaskID:    task.ID,
		Prompt:    input.Prompt,
		Status:    SessionStatusRunning,
		CreatedAt: time.Now(),
	}
	if lastSession != nil {
		session.RunnerID = lastSession.RunnerID
		session.ExecutorSessionID = lastSession.ExecutorSessionID
	}
	// CreateSession 的存储实现须通过活跃会话唯一约束保证并发安全。
	if err := s.store.CreateSession(ctx, session); err != nil {
		return nil, err
	}
	if err := s.runSession(ctx, task, session, version); err != nil {
		return nil, err
	}
	return task, nil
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

func (s *service) wakeScheduler() {
	select {
	case s.schedulerWake <- struct{}{}:
	default:
		// 已有待处理的唤醒通知，合并本次通知。
	}
}

func (s *service) runScheduler(ctx context.Context) {
	ticker := time.NewTicker(s.config.Scheduler.ScanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-s.schedulerWake:
		case <-ticker.C:
			if err := s.recoverSessions(ctx); err != nil {
				slog.Error("Failed to recover sessions", "error", err)
			}
		}
		if err := s.dispatchPending(ctx); err != nil {
			slog.Error("Failed to dispatch pending jobs", "error", err)
		}
	}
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
