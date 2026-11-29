package server

import "time"

// Config 保存 Server 的配置。
type Config struct {
	Scheduler SchedulerConfig
}

// SchedulerConfig 定义调度配置。
type SchedulerConfig struct {
	// ScanInterval 是定期恢复会话和扫描待调度队列的间隔。
	ScanInterval time.Duration
	// QueueTimeout 限制记录在调度队列中的等待时间。
	QueueTimeout time.Duration
	// RunnerJobsMaxLen 是 Runner Job Stream 的近似长度上限。
	RunnerJobsMaxLen int
}

// DefaultConfig 返回 Server 的默认配置。
func DefaultConfig() Config {
	return Config{
		Scheduler: SchedulerConfig{
			ScanInterval:     30 * time.Second,
			QueueTimeout:     10 * time.Minute,
			RunnerJobsMaxLen: 10000,
		},
	}
}
