package runner

import (
	"context"

	"infra-agent-cloud/protocol"
)

func (r *Runner) publishEvent(ctx context.Context, execution *activeExecution, kind protocol.EventType, payload map[string]any, cause error) error {
	if payload == nil {
		payload = map[string]any{}
	}
	event := &protocol.Event{
		TaskID:    execution.job.TaskID,
		SessionID: execution.job.SessionID,
		JobID:     execution.job.MessageID,
		RunnerID:  r.heartbeat.RunnerID,
		LeaseID:   execution.job.LeaseID,
		Seq:       execution.seq.Add(1),
		Payload:   payload,
		Type:      kind,
	}
	if cause != nil {
		event.Error = cause.Error()
	}
	return r.store.PublishEvent(ctx, event)
}
