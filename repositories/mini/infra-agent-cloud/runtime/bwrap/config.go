package bwrap

import "time"

// Config 保存 Bubblewrap Runtime 的配置。
type Config struct {
	DataRoot           string
	BwrapExecutable    string
	ExecutorExecutable string
	// NetworkIsolation 启用 RootlessKit 网络隔离。
	NetworkIsolation bool
	Cgroup           CgroupConfig
	// StopGracePeriod 为零或负数时使用 5 秒停止宽限期。
	StopGracePeriod time.Duration
}

// CgroupConfig 定义 cgroup v2 父目录和每次执行的资源上限。
type CgroupConfig struct {
	Root   string
	Limits ResourceLimits
}

// ResourceLimits 定义每次执行的 cgroup v2 资源上限。
type ResourceLimits struct {
	MemoryBytes int64
	// CPUQuotaMicros 是每 100000 微秒可用的 CPU 时间，100000 表示一个核心。
	CPUQuotaMicros int64
	PIDs           int64
}
