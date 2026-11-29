package redis

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"infra-agent-cloud/server"

	"github.com/redis/go-redis/v9"
)

const (
	dispatchKeyPrefix = "infra-agent-cloud:dispatch"
	recordKeyPrefix   = dispatchKeyPrefix + ":session:"
	pendingRecordsKey = dispatchKeyPrefix + ":pending"
)

// RecordKey 返回指定 Session 的调度记录 key。
func (r *Redis) RecordKey(sessionID string) string {
	return recordKeyPrefix + sessionID
}

// PendingRecordsKey 返回待调度集合的 key。
func (r *Redis) PendingRecordsKey() string {
	return pendingRecordsKey
}

// EnqueueRecord 按 SessionID 原子去重，保存调度记录并加入待调度队列。
//
//   - 调度记录：infra-agent-cloud:dispatch:session:session-1
//   - 待调度集合：infra-agent-cloud:dispatch:pending
func (r *Redis) EnqueueRecord(ctx context.Context, record *server.Record) error {
	const enqueueScript = `
local recordKey = KEYS[1]
local pendingKey = KEYS[2]
local record = ARGV[1]
local queuedAt = ARGV[2]
local sessionId = ARGV[3]

if redis.call('GET', recordKey) then
  return 0
end

redis.call('SET', recordKey, record)
redis.call('ZADD', pendingKey, queuedAt, sessionId)
return 1
`
	data, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("marshal dispatch record: %w", err)
	}
	sessionID := record.Job.SessionID
	if err := r.client.Do(ctx, "EVAL", enqueueScript, 2, r.RecordKey(sessionID), r.PendingRecordsKey(),
		data, record.QueuedAt.UnixMilli(), sessionID).Err(); err != nil {
		return fmt.Errorf("enqueue record: %w", err)
	}
	return nil
}

// ListPendingSessionIDs 按入队顺序返回待调度的 Session ID。
//
//   - 待调度集合：infra-agent-cloud:dispatch:pending
func (r *Redis) ListPendingSessionIDs(ctx context.Context) ([]string, error) {
	return r.client.Do(ctx, "ZRANGE", r.PendingRecordsKey(), 0, -1).StringSlice()
}

// ClaimRecord 获取指定 Session 的调度租约，返回租约 ID 和 Redis 到期时间。
//
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) ClaimRecord(ctx context.Context, sessionID string, ttl time.Duration) (string, time.Time, error) {
	const claimRecordScript = `
local leaseKey = KEYS[1]
local leaseId = ARGV[1]
local ttlMillis = tonumber(ARGV[2])

if not redis.call('SET', leaseKey, leaseId, 'NX', 'PX', ttlMillis) then
  return 0
end

local now = redis.call('TIME')
return tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000) + ttlMillis
`
	leaseID := rand.Text()
	key := r.RecordKey(sessionID) + ":claim"
	expiresAtMillis, err := r.client.Do(ctx, "EVAL", claimRecordScript, 1, key, leaseID, ttl.Milliseconds()).Int64()
	if err != nil {
		return "", time.Time{}, fmt.Errorf("claim record: %w", err)
	}
	if expiresAtMillis == 0 {
		return "", time.Time{}, nil
	}
	return leaseID, time.UnixMilli(expiresAtMillis).UTC(), nil
}

// RenewRecordClaim 在租约 ID 匹配时续期调度锁。
//
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) RenewRecordClaim(ctx context.Context, sessionID, leaseID string, ttl time.Duration) (bool, error) {
	const renewRecordClaimScript = `
local leaseKey = KEYS[1]
local leaseId = ARGV[1]
local ttlMillis = ARGV[2]

if redis.call('GET', leaseKey) ~= leaseId then
  return 0
end
return redis.call('PEXPIRE', leaseKey, ttlMillis)
`
	key := r.RecordKey(sessionID) + ":claim"
	result, err := r.client.Do(ctx, "EVAL", renewRecordClaimScript, 1, key, leaseID, ttl.Milliseconds()).Int64()
	if err != nil {
		return false, fmt.Errorf("renew job claim: %w", err)
	}
	return result == 1, nil
}

// ReleaseRecordClaim 仅在租约 ID 匹配时删除调度锁。
//
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) ReleaseRecordClaim(ctx context.Context, sessionID, leaseID string) error {
	const releaseRecordClaimScript = `
local leaseKey = KEYS[1]
local leaseId = ARGV[1]

if redis.call('GET', leaseKey) ~= leaseId then
  return 0
end
return redis.call('DEL', leaseKey)
`
	key := r.RecordKey(sessionID) + ":claim"
	if err := r.client.Do(ctx, "EVAL", releaseRecordClaimScript, 1, key, leaseID).Err(); err != nil {
		return fmt.Errorf("release record claim: %w", err)
	}
	return nil
}

// GetRecord 按 SessionID 读取调度记录。
//
//   - 调度记录：infra-agent-cloud:dispatch:session:session-1
func (r *Redis) GetRecord(ctx context.Context, sessionID string) (*server.Record, error) {
	data, err := r.client.Do(ctx, "GET", r.RecordKey(sessionID)).Text()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get dispatch record: %w", err)
	}
	var record server.Record
	if err := json.Unmarshal([]byte(data), &record); err != nil {
		return nil, fmt.Errorf("decode dispatch record: %w", err)
	}
	return &record, nil
}

// SaveRecord 仅在调度租约 ID 匹配时保存记录。
//
//   - 调度记录：infra-agent-cloud:dispatch:session:session-1
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) SaveRecord(ctx context.Context, record *server.Record, leaseID string) (bool, error) {
	const saveRecordScript = `
local recordKey = KEYS[1]
local leaseKey = KEYS[2]
local leaseId = ARGV[1]
local record = ARGV[2]

if redis.call('GET', leaseKey) ~= leaseId then
  return 0
end
redis.call('SET', recordKey, record)
return 1
`
	data, err := json.Marshal(record)
	if err != nil {
		return false, fmt.Errorf("marshal dispatch record: %w", err)
	}
	key := r.RecordKey(record.Job.SessionID)
	result, err := r.client.Do(ctx, "EVAL", saveRecordScript, 2, key, key+":claim", leaseID, data).Int64()
	if err != nil {
		return false, fmt.Errorf("save dispatch record: %w", err)
	}
	return result == 1, nil
}

// CancelQueuedRecord 将排队中的记录标为取消，并使当前调度锁失效。
//
//   - 调度记录：infra-agent-cloud:dispatch:session:session-1
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) CancelQueuedRecord(ctx context.Context, sessionID string) (bool, error) {
	const cancelQueuedRecordScript = `
local recordKey = KEYS[1]
local leaseKey = KEYS[2]

local raw = redis.call('GET', recordKey)
if not raw then return 0 end

local record = cjson.decode(raw)
if record.status == 'cancelled' then return 1 end
if record.status ~= 'queued' then return 0 end

record.status = 'cancelled'
redis.call('SET', recordKey, cjson.encode(record))
-- 保留待调度集合成员，供后续收尾。
redis.call('DEL', leaseKey)
return 1
`
	key := r.RecordKey(sessionID)
	result, err := r.client.Do(ctx, "EVAL", cancelQueuedRecordScript, 2, key, key+":claim").Int64()
	if err != nil {
		return false, fmt.Errorf("cancel queued record: %w", err)
	}
	return result == 1, nil
}

// AcknowledgeRecord 移除已完成调度的队列成员，并保留记录 24 小时。
//
//   - 调度记录：infra-agent-cloud:dispatch:session:session-1
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
//   - 待调度集合：infra-agent-cloud:dispatch:pending
func (r *Redis) AcknowledgeRecord(ctx context.Context, sessionID, leaseID string) (bool, error) {
	const recordRetentionSeconds = 24 * 60 * 60
	const acknowledgeRecordScript = `
local recordKey = KEYS[1]
local leaseKey = KEYS[2]
local pendingKey = KEYS[3]
local leaseId = ARGV[1]
local sessionId = ARGV[2]
local retentionSeconds = ARGV[3]

if redis.call('GET', leaseKey) ~= leaseId then return 0 end
local raw = redis.call('GET', recordKey)
if not raw then return 0 end

local record = cjson.decode(raw)
if record.status ~= 'dispatched' and record.status ~= 'failed' and record.status ~= 'cancelled' then return 0 end

redis.call('ZREM', pendingKey, sessionId)
redis.call('EXPIRE', recordKey, retentionSeconds)
return 1
`
	key := r.RecordKey(sessionID)
	result, err := r.client.Do(ctx, "EVAL", acknowledgeRecordScript, 3, key, key+":claim", r.PendingRecordsKey(),
		leaseID, sessionID, recordRetentionSeconds).Int64()
	if err != nil {
		return false, fmt.Errorf("acknowledge record: %w", err)
	}
	return result == 1, nil
}
