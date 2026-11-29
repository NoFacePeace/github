package runner

import (
	"context"
	"time"

	"infra-agent-cloud/protocol"
)

func (r *Runner) publishEvent(ctx context.Context, execution *activeExecution, kind protocol.EventType, payload map[string]any, cause error) error {
	switch kind {
	case protocol.EventTypeCompleted, protocol.EventTypeFailed, protocol.EventTypeStopped:
		// 执行已取消时仍需上报终态。
		finalCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		ctx = finalCtx
	}
	if payload == nil {
		payload = map[string]any{}
	}
	event := &protocol.RunnerEvent{
		Seq:     execution.seq.Add(1),
		Payload: payload,
		Type:    kind,
	}
	if cause != nil {
		event.Error = cause.Error()
	}
	return r.store.PublishEvent(ctx, event)
}
