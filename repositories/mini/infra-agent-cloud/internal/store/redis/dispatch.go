package redis

import (
	"context"
	"fmt"
	"time"
)

const (
	// JobKeyPrefix 是调度记录的 key 前缀。
	JobKeyPrefix = "infra-agent-cloud:job:"
	// JobQueueKey 是待调度 Session 的有序集合。
	JobQueueKey = "infra-agent-cloud:pending"
)

// EnqueueDispatch 原子保存调度记录和待调度队列成员，返回 Redis 中的记录。
//
//   - 调度记录：infra-agent-cloud:job:session-1
//   - 待调度集合：infra-agent-cloud:pending
func (r *Redis) EnqueueDispatch(ctx context.Context, sessionID string, queuedAt time.Time, record []byte) ([]byte, error) {
	const enqueueScript = `
local recordKey = KEYS[1]
local pendingKey = KEYS[2]
local record = ARGV[1]
local queuedAt = ARGV[2]
local sessionId = ARGV[3]

local existing = redis.call('GET', recordKey)
if existing then
  return existing
end

redis.call('SET', recordKey, record)
redis.call('ZADD', pendingKey, queuedAt, sessionId)
return record
`
	saved, err := r.client.Do(ctx, "EVAL", enqueueScript, 2, JobKeyPrefix+sessionID, JobQueueKey,
		record, queuedAt.UnixMilli(), sessionID).Text()
	if err != nil {
		return nil, fmt.Errorf("enqueue dispatch: %w", err)
	}
	return []byte(saved), nil
}
