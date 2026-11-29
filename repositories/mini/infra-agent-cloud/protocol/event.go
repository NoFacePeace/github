package protocol

import "infra-agent-cloud/executor"

// EventType 表示 Runner 上报的事件类型。
type EventType string

const (
	EventTypeAccepted  EventType = "accepted"
	EventTypeStarted   EventType = "started"
	EventTypeOutput    EventType = "output"
	EventTypeCompleted EventType = "completed"
	EventTypeFailed    EventType = "failed"
	EventTypeStopped   EventType = "stopped"
)

// Event 是 Runner 回传给 Server 的执行事件。
type Event struct {
	// Seq 是单次执行内从 1 开始递增的上报序号。
	Seq     int64        `json:"seq"`
	Payload EventPayload `json:"payload"`
	Type    EventType    `json:"type"`
	Error   string       `json:"error,omitempty"`
}

// EventPayload 保存事件的输出或结果。
type EventPayload struct {
	Output *executor.Event  `json:"output,omitempty"`
	Result *executor.Result `json:"result,omitempty"`
}
