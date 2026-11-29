package protocol

import "time"

// EventType 表示 Runner 和 Executor 共用的事件类型。
type EventType string

const (
	EventTypeAccepted      EventType = "accepted"
	EventTypeStarted       EventType = "started"
	EventTypeExecutorReady EventType = "executor_ready"
	EventTypeSteerResult   EventType = "steer_result"
	EventTypeStdout        EventType = "stdout"
	EventTypeStderr        EventType = "stderr"
	EventTypeChannelOutput EventType = "channel_output"
	EventTypeCompleted     EventType = "completed"
	EventTypeFailed        EventType = "failed"
	EventTypeStopped       EventType = "stopped"
)

// RunnerEvent 是 Runner 回传给 Server 的执行事件。
type RunnerEvent struct {
	// Seq 是单次执行内从 1 开始递增的上报序号。
	Seq     int64          `json:"seq"`
	Payload map[string]any `json:"payload"`
	Type    EventType      `json:"type"`
	Error   string         `json:"error,omitempty"`
}

// ExecutorEvent 是 Executor 通过 stdout JSONL 回传的统一进程事件。
type ExecutorEvent struct {
	// SchemaVersion 标识进程事件协议版本。
	SchemaVersion string `json:"schemaVersion"`
	// ExecutionID 标识事件所属的执行。
	ExecutionID string `json:"executionId"`
	// Seq 是本次执行内从 1 开始递增的事件序号。
	Seq int64 `json:"seq"`
	// Timestamp 记录事件产生时间。
	Timestamp time.Time `json:"timestamp"`
	// Type 指定事件类型。
	Type EventType `json:"type"`
	// Payload 保存输出、结果或错误等具体事件内容。
	Payload map[string]any `json:"payload,omitempty"`
}
