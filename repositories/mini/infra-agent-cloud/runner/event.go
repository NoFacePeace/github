package runner

import (
	"context"
	"time"

	"infra-agent-cloud/protocol"
)

func (r *Runner) publishEvent(ctx context.Context, job *protocol.Job, seq int64, kind protocol.EventType, payload protocol.EventPayload, cause error) error {
	switch kind {
	case protocol.EventTypeCompleted, protocol.EventTypeFailed, protocol.EventTypeStopped:
		// 执行已取消时仍需上报终态。
		finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		ctx = finalCtx
	}
	event := &protocol.Event{
		Seq:     seq,
		Payload: payload,
		Type:    kind,
	}
	if cause != nil {
		event.Error = cause.Error()
	}
	return r.store.PublishEvent(ctx, event)
}
