package executor

import (
	"fmt"
	"sync"
	"time"

	"infra-agent-cloud/protocol"
)

// eventPublisher 为单次执行组装事件，并按序号串行写出。
type eventPublisher struct {
	schemaVersion string
	executionID   string
	writeEvent    func(protocol.ExecutorEvent) error

	mu       sync.Mutex
	seq      int64
	writeErr error
}

func (p *eventPublisher) publish(kind protocol.EventType, payload map[string]any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.writeErr != nil {
		return p.writeErr
	}
	p.seq++
	if err := p.writeEvent(protocol.ExecutorEvent{
		SchemaVersion: p.schemaVersion,
		ExecutionID:   p.executionID,
		Seq:           p.seq,
		Timestamp:     time.Now().UTC(),
		Type:          kind,
		Payload:       payload,
	}); err != nil {
		p.writeErr = fmt.Errorf("emit %s event: %w", kind, err)
	}
	return p.writeErr
}
