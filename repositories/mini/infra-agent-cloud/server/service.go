package server

import (
	"context"
	"log/slog"
	"time"
)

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
	// Wait 等待后台调度退出，或在 ctx 取消时返回错误。
	Wait(ctx context.Context) error
}

type service struct {
	store         Store
	config        Config
	schedulerWake chan struct{}
	schedulerDone chan struct{}
}

// NewService 使用传入的配置创建服务并启动调度循环，ctx 应使用服务生命周期的上下文。
func NewService(ctx context.Context, store Store, config Config) *service {
	s := &service{
		store:         store,
		config:        config,
		schedulerWake: make(chan struct{}, 1),
		schedulerDone: make(chan struct{}),
	}
	go func() {
		defer close(s.schedulerDone)
		s.runScheduler(ctx)
	}()
	return s
}

// Wait 等待后台调度退出，ctx 仅控制本次等待。
func (s *service) Wait(ctx context.Context) error {
	select {
	case <-s.schedulerDone:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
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
