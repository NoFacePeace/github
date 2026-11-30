package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"infra-agent-cloud/protocol"
	"infra-agent-cloud/server"

	"github.com/redis/go-redis/v9"
)

// Redis key 常量。
const (
	// Runner 向 Server 回传执行事件的共享 Stream。
	runnerEventsKey = "infra-agent-cloud:runner:events"
)

const eventGroup = "server-events-group"

// PublishEvent 将 Runner 的执行事件写入 Redis 事件流。
//
//   - Event Stream：infra-agent-cloud:runner:events
func (r *Redis) PublishEvent(ctx context.Context, event *protocol.Event) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal runner event: %w", err)
	}
	return r.client.Do(ctx, "XADD", runnerEventsKey, "*", "payload", string(payload)).Err()
}

// ConsumeEvents 优先接管空闲的未确认事件，再阻塞读取新事件。
//
//   - Event Stream：infra-agent-cloud:runner:events
func (r *Redis) ConsumeEvents(ctx context.Context, count int, pendingMinIdle time.Duration) ([]server.EventEntry, error) {
	if count <= 0 || pendingMinIdle < 0 {
		return nil, errors.New("event count must be positive and pending idle time must be non-negative")
	}
	claimArgs := []any{"XAUTOCLAIM", runnerEventsKey, eventGroup, r.eventConsumer,
		pendingMinIdle.Milliseconds(), "0-0", "COUNT", count}
	groupCreated := false
	for {
		reply, err := r.client.Do(ctx, claimArgs...).Slice()
		if !groupCreated && redis.HasErrorPrefix(err, "NOGROUP ") {
			if err := r.ensureGroup(ctx, runnerEventsKey, eventGroup); err != nil {
				return nil, fmt.Errorf("create event consumer group: %w", err)
			}
			groupCreated = true
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("claim pending events: %w", err)
		}
		if len(reply) < 2 {
			return nil, errors.New("unexpected XAUTOCLAIM reply")
		}
		next, cursorOK := reply[0].(string)
		messages, messagesOK := reply[1].([]any)
		if !cursorOK || !messagesOK {
			return nil, errors.New("unexpected XAUTOCLAIM cursor or messages")
		}
		if len(messages) > 0 {
			return decodeEventEntries(messages)
		}
		if next == "0-0" {
			break
		}
		claimArgs[5] = next
	}

	reply, err := r.client.Do(ctx, "XREADGROUP", "GROUP", eventGroup, r.eventConsumer,
		"COUNT", count, "BLOCK", 5000, "STREAMS", runnerEventsKey, ">").Result()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read new events: %w", err)
	}

	// RESP2 返回 Stream 与消息的列表，RESP3 返回 Stream 到消息的映射。
	var rawMessages any
	switch streams := reply.(type) {
	case []any:
		if len(streams) == 0 {
			return nil, nil
		}
		stream, ok := streams[0].([]any)
		if !ok || len(stream) != 2 || stream[0] != runnerEventsKey {
			return nil, errors.New("unexpected XREADGROUP stream")
		}
		rawMessages = stream[1]
	case map[any]any:
		rawMessages = streams[runnerEventsKey]
	default:
		return nil, errors.New("unexpected XREADGROUP reply")
	}
	messages, ok := rawMessages.([]any)
	if !ok {
		return nil, errors.New("unexpected XREADGROUP messages")
	}
	return decodeEventEntries(messages)
}

func decodeEventEntries(messages []any) ([]server.EventEntry, error) {
	entries := make([]server.EventEntry, len(messages))
	for i, message := range messages {
		raw, ok := message.([]any)
		if !ok || len(raw) != 2 {
			return nil, errors.New("unexpected event stream entry")
		}
		entryID, ok := raw[0].(string)
		if !ok {
			return nil, errors.New("unexpected event stream entry ID")
		}
		entry := &entries[i]
		entry.EntryID = entryID
		fields, ok := raw[1].([]any)
		if !ok || len(fields)%2 != 0 {
			entry.Err = fmt.Errorf("event stream entry %q has invalid fields", entryID)
			continue
		}
		var payload string
		for j := 0; j < len(fields); j += 2 {
			if fields[j] == "payload" {
				payload, _ = fields[j+1].(string)
				break
			}
		}
		if payload == "" {
			entry.Err = fmt.Errorf("event stream entry %q is missing a string payload", entryID)
			continue
		}
		var event *protocol.Event
		if err := json.Unmarshal([]byte(payload), &event); err != nil {
			entry.Err = fmt.Errorf("decode event stream entry %q: %w", entryID, err)
			continue
		}
		if event == nil {
			entry.Err = fmt.Errorf("event stream entry %q has a null payload", entryID)
		}
		entry.Event = event
	}
	return entries, nil
}
