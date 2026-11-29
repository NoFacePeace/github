package runner

import "time"

// Config 保存 Runner 的配置。
type Config struct {
	RunnerID  string
	Capacity  int
	Engines   []string
	Heartbeat HeartbeatConfig
	Lifecycle LifecycleConfig
	Lease     LeaseConfig
}

// HeartbeatConfig 定义心跳上报间隔和有效期。
type HeartbeatConfig struct {
	Interval time.Duration
	TTL      time.Duration
}

// LifecycleConfig 定义 Runner 的生命周期配置。
type LifecycleConfig struct {
	// ShutdownTimeout 限制等待活跃执行停止并收尾的时间。
	ShutdownTimeout time.Duration
}

// LeaseConfig 定义执行租约的配置。
type LeaseConfig struct {
	// MaxRetryDelay 限制临时续约失败后等待重试的时间。
	MaxRetryDelay time.Duration
}

// DefaultConfig 返回 Runner 的默认配置。
func DefaultConfig() Config {
	return Config{
		Heartbeat: HeartbeatConfig{
			Interval: 10 * time.Second,
			TTL:      30 * time.Second,
		},
		Lifecycle: LifecycleConfig{
			ShutdownTimeout: 20 * time.Second,
		},
		Lease: LeaseConfig{
			MaxRetryDelay: 10 * time.Second,
		},
	}
}
