package server

import (
	"time"

	"infra-agent-cloud/protocol"
)

type RecordStatus string

const (
	RecordStatusQueued      RecordStatus = "queued"
	RecordStatusDispatching RecordStatus = "dispatching"
	RecordStatusDispatched  RecordStatus = "dispatched"
	RecordStatusFailed      RecordStatus = "failed"
	RecordStatusCancelled   RecordStatus = "cancelled"
)

// Record 保存 Server 的调度状态和投递所需的执行参数。
type Record struct {
	// MessageID 标识固定的执行消息，投递重试时必须复用，不得重新生成。
	MessageID string
	Status    RecordStatus
	Error     string
	QueuedAt  time.Time
	TaskID    string
	SessionID string
	RunnerID  string
	// ExecutorSessionID 为空时启动新引擎会话，非空时恢复已有会话。
	ExecutorSessionID string
	Prompt            string
	AgentVersionID    string
	Engine            string
	Model             string
	SystemPrompt      string
	ClaimToken        string
	ClaimExpiresAt    time.Time
	// ExecutionToken 用于校验执行租约的续约和释放权限，与调度领取 token 独立。
	ExecutionToken string
	// ExecutionExpiresAt 表示执行租约的过期时间，用于 Runner 容量占用和执行失联判断。
	ExecutionExpiresAt time.Time
	// Deadline 表示排队调度的截止时间，不是 Runner 执行超时。
	Deadline time.Time
}

func (record *Record) job() *protocol.Job {
	return &protocol.Job{
		MessageID:         record.MessageID,
		TaskID:            record.TaskID,
		SessionID:         record.SessionID,
		RunnerID:          record.RunnerID,
		ExecutorSessionID: record.ExecutorSessionID,
		Prompt:            record.Prompt,
		AgentVersionID:    record.AgentVersionID,
		Engine:            record.Engine,
		Model:             record.Model,
		SystemPrompt:      record.SystemPrompt,
		LeaseID:           record.ExecutionToken,
		LeaseExpiresAt:    record.ExecutionExpiresAt,
	}
}
