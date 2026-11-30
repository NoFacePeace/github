package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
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

// AppendEvents 按序号追加同一 Task、同一 Session 的一批事件，原子更新事件 ZSet、日志（:log）和状态（:state）。
//
//   - Session 事件 key 示例：infra-agent-cloud:runner:events:{task-1:session-1}
func (r *Redis) AppendEvents(ctx context.Context, events []*protocol.Event) error {
	const appendEventsScript = `
local eventsKey, logKey, stateKey = KEYS[1], KEYS[2], KEYS[3]
local recoveryTTL = 24 * 60 * 60
local finishedLogTTL = 5 * 60
local logLimit = 8 * 1024 * 1024
local marker = '{"type":"system","subtype":"log_truncated","message":"Session log limit reached (8 MiB); further log output omitted."}\n'

-- 先校验整批序号，遇到缺口时不写入前面已通过校验的事件。
local last = tonumber(redis.call('HGET', stateKey, 'seq'))
if not last then
  local tail = redis.call('ZRANGE', eventsKey, -1, -1, 'WITHSCORES')
  last = tonumber(tail[2]) or 0
end
local pending = {}
for _, raw in ipairs(ARGV) do
  local event = cjson.decode(raw)
  if event.seq > last then
    if event.seq ~= last + 1 then
      return redis.error_reply('event sequence gap: expected ' .. (last + 1) .. ', got ' .. event.seq)
    end
    table.insert(pending, {event = event, raw = raw})
    last = event.seq
  end
end
if #pending == 0 then return 0 end

-- logData 可以是空串，表示 Executor 已过滤这段输出。
local function appendLog(payload)
  if type(payload.data) ~= 'string' then return end
  local data = type(payload.logData) == 'string' and payload.logData or payload.data
  if data == '' or redis.call('HGET', stateKey, 'truncated') == '1' then return end
  local size = redis.call('STRLEN', logKey)
  if size + #data + #marker <= logLimit then
    redis.call('APPEND', logKey, data)
    return
  end
  if size + #marker > logLimit then
    local prefix = redis.call('GETRANGE', logKey, 0, logLimit - #marker - 1)
    redis.call('SET', logKey, string.match(prefix, '^.*\n') or '')
  end
  redis.call('APPEND', logKey, marker)
  redis.call('HSET', stateKey, 'truncated', '1')
end

local retain = redis.call('HGET', stateKey, 'callbacks') ~= '0'
local addedBytes = 0
redis.call('SETNX', logKey, '')
for _, row in ipairs(pending) do
  local event, raw = row.event, row.raw
  local payload = event.payload or {}
  if retain then
    redis.call('ZADD', eventsKey, event.seq, raw)
    addedBytes = addedBytes + #raw
  end
  if event.type == 'stdout' or event.type == 'stderr' then
    appendLog(payload)
  elseif event.type == 'completed' or event.type == 'failed' or event.type == 'stopped' then
    redis.call('HSET', stateKey, 'terminal', raw)
  elseif event.type == 'executor_ready' then
    redis.call('SET', eventsKey .. ':control:ready', raw, 'EX', recoveryTTL, 'NX')
  elseif event.type == 'steer_result' and type(payload.commandId) == 'string' and payload.commandId ~= '' then
    redis.call('SET', eventsKey .. ':control:' .. payload.commandId, raw, 'EX', recoveryTTL, 'NX')
  end
end
redis.call('HSET', stateKey, 'seq', last)
redis.call('HINCRBY', stateKey, 'bytes', addedBytes)
local finished = redis.call('HGET', stateKey, 'finished') == '1'
redis.call('EXPIRE', eventsKey, recoveryTTL)
redis.call('EXPIRE', logKey, finished and finishedLogTTL or recoveryTTL)
redis.call('EXPIRE', stateKey, recoveryTTL)
return #pending
`
	if len(events) == 0 {
		return nil
	}
	first := events[0]
	if first == nil || first.TaskID == "" || first.SessionID == "" {
		return errors.New("session events require task and session IDs")
	}
	key := runnerEventsKey + ":{" + url.QueryEscape(first.TaskID) + ":" + url.QueryEscape(first.SessionID) + "}"
	args := []any{"EVAL", appendEventsScript, 3, key, key + ":log", key + ":state"}
	for _, event := range events {
		if event == nil || event.TaskID != first.TaskID || event.SessionID != first.SessionID {
			return errors.New("session event batch must belong to one task and session")
		}
		// ZSet score 和 Lua number 都用双精度浮点数表示序号。
		if event.Seq <= 0 || event.Seq > 1<<53-1 {
			return fmt.Errorf("invalid session event sequence: %d", event.Seq)
		}
		raw, err := json.Marshal(event)
		if err != nil {
			return fmt.Errorf("marshal session event %d: %w", event.Seq, err)
		}
		args = append(args, raw)
	}
	if err := r.client.Do(ctx, args...).Err(); err != nil {
		return fmt.Errorf("append session events: %w", err)
	}
	return nil
}

// AckEvents 按 Redis Stream 消息 ID 批量确认并删除已处理的事件。
//
//   - Event Stream：infra-agent-cloud:runner:events
func (r *Redis) AckEvents(ctx context.Context, entryIDs []string) error {
	if len(entryIDs) == 0 {
		return nil
	}
	const ackEventsScript = `
local streamKey = KEYS[1]
local group = ARGV[1]
for i = 2, #ARGV do
  local entryID = ARGV[i]
  redis.call('XACK', streamKey, group, entryID)
  redis.call('XDEL', streamKey, entryID)
end
return 1
`
	args := []any{"EVAL", ackEventsScript, 1, runnerEventsKey, eventGroup}
	for _, entryID := range entryIDs {
		args = append(args, entryID)
	}
	if err := r.client.Do(ctx, args...).Err(); err != nil {
		return fmt.Errorf("ack events: %w", err)
	}
	return nil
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
