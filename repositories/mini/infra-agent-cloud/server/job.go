package server

import (
	"errors"
	"time"
)

var (
	// ErrExecutionLeaseExpired 表示未发布消息携带的执行租约已到期，不能继续投递。
	ErrExecutionLeaseExpired = errors.New("job execution lease expired")
	// ErrDispatchConflict 表示同一 Runner、Session 的发布标记已对应另一条消息。
	ErrDispatchConflict = errors.New("job dispatch conflict")
)

// ExecutionLease 保存本次执行的归属和有效期，与调度记录分 key 存储。
type ExecutionLease struct {
	TaskID             string
	SessionID          string
	RunnerID           string
	ExecutionToken     string
	ExecutionExpiresAt time.Time
	// LastSeq 是最后接受的执行事件序号。
	LastSeq int64
}
