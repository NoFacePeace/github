package runner

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"sync"
	"time"

	"infra-agent-cloud/protocol"
	"infra-agent-cloud/runtime"
)

// Runner 负责接收任务和控制命令，管理执行生命周期并回传事件。
type Runner struct {
	config    Config
	heartbeat protocol.Heartbeat
	client    Client
	store     Store
	runtime   runtime.Runtime
	activeMu  sync.Mutex
	active    map[string]*activeExecution
}

// New 根据配置创建 Runner。
func New(cfg Config, client Client, store Store, executionRuntime runtime.Runtime) *Runner {
	defaults := DefaultConfig()
	if cfg.Heartbeat.Interval <= 0 {
		cfg.Heartbeat.Interval = defaults.Heartbeat.Interval
	}
	if cfg.Heartbeat.TTL <= 0 {
		cfg.Heartbeat.TTL = defaults.Heartbeat.TTL
	}
	if cfg.Lifecycle.ShutdownTimeout <= 0 {
		cfg.Lifecycle.ShutdownTimeout = defaults.Lifecycle.ShutdownTimeout
	}
	if cfg.Lease.MaxRetryDelay <= 0 {
		cfg.Lease.MaxRetryDelay = defaults.Lease.MaxRetryDelay
	}
	cfg.Engines = append([]string(nil), cfg.Engines...)
	cfg.Capacity = max(1, cfg.Capacity)
	heartbeat := protocol.Heartbeat{
		RunnerID:   cfg.RunnerID,
		InstanceID: rand.Text(),
		Engines:    cfg.Engines,
		Capacity:   cfg.Capacity,
	}
	return &Runner{
		config:    cfg,
		heartbeat: heartbeat,
		client:    client,
		store:     store,
		runtime:   executionRuntime,
		active:    make(map[string]*activeExecution),
	}
}

// Run 启动 Runner，使用 ctx 控制服务生命周期。
func (r *Runner) Run(ctx context.Context) error {
	if err := r.store.PublishHeartbeat(ctx, r.heartbeat, r.config.Heartbeat.TTL); err != nil {
		return err
	}
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		r.consumeJobs(ctx)
	}()
	commandsDone := make(chan struct{})
	go func() {
		defer close(commandsDone)
		r.consumeCommands(ctx)
	}()
	defer func() {
		<-jobsDone
		shutdownCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), r.config.Lifecycle.ShutdownTimeout)
		defer stop()
		if err := r.stopExecutions(shutdownCtx); err != nil {
			slog.Error("Failed to stop active executions", "error", err)
		}
		<-commandsDone
	}()
	ticker := time.NewTicker(r.config.Heartbeat.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := r.store.PublishHeartbeat(ctx, r.heartbeat, r.config.Heartbeat.TTL); err != nil {
				if ctx.Err() != nil {
					return nil
				}
				slog.Error("Failed to publish runner heartbeat", "runnerID", r.heartbeat.RunnerID, "error", err)
			}
		}
	}
}

func (r *Runner) consumeCommands(ctx context.Context) {
	for ctx.Err() == nil {
		command, err := r.store.ClaimCommand(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Error("Failed to claim runner command", "error", err)
		} else if command != nil {
			if err := r.handleCommand(ctx, command); err != nil {
				slog.Error("Failed to handle runner command", "error", err)
				if nackErr := r.store.NackCommand(ctx, command, err.Error()); nackErr != nil {
					slog.Error("Failed to retain runner command for recovery", "error", nackErr)
				}
			} else if err := r.store.AckCommand(ctx, command); err != nil {
				slog.Error("Failed to acknowledge runner command", "error", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func (r *Runner) handleCommand(ctx context.Context, command *Command) error {
	if command.RunnerID != r.heartbeat.RunnerID || !time.Now().Before(command.ExpiresAt) {
		return nil
	}
	if command.Type == CommandTypeStop {
		return r.stopExecution(ctx, command)
	}
	return errors.New("unsupported runner command")
}
