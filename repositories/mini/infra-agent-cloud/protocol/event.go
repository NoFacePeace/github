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

// Event 是 Runner 和 Executor 共用的执行事件。
type Event struct {
	// SchemaVersion 标识事件协议版本。
	SchemaVersion string `json:"schemaVersion,omitempty"`
	// ExecutionID 标识事件所属的执行。
	ExecutionID string `json:"executionId,omitempty"`
	// TaskID、SessionID、JobID、RunnerID 和 LeaseID 标识 Runner 上报事件的归属。
	TaskID    string `json:"task_id,omitempty"`
	SessionID string `json:"session_id,omitempty"`
	JobID     string `json:"job_id,omitempty"`
	RunnerID  string `json:"runner_id,omitempty"`
	LeaseID   string `json:"lease_id,omitempty"`
	// Seq 是单次执行内从 1 开始递增的事件序号。
	Seq int64 `json:"seq"`
	// Timestamp 记录事件产生时间。
	Timestamp time.Time `json:"timestamp,omitzero"`
	Type      EventType `json:"type"`
	// Payload 保存输出或结果等具体事件内容。
	Payload map[string]any `json:"payload,omitzero"`
	Error   string         `json:"error,omitempty"`
}
