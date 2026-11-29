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

// ClaimRecord 获取指定 Session 的调度锁。锁已被占用时返回空 token。
//
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) ClaimRecord(ctx context.Context, sessionID string, ttl time.Duration) (string, error) {
	token := rand.Text()
	key := r.RecordKey(sessionID) + ":claim"
	err := r.client.Do(ctx, "SET", key, token, "NX", "PX", ttl.Milliseconds()).Err()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("claim record: %w", err)
	}
	return token, nil
}

// RenewRecordClaim 在 token 匹配时续期调度锁。
//
//   - 调度锁：infra-agent-cloud:dispatch:session:session-1:claim
func (r *Redis) RenewRecordClaim(ctx context.Context, sessionID, token string, ttl time.Duration) (bool, error) {
	const renewRecordClaimScript = `
local claimKey = KEYS[1]
local token = ARGV[1]
local ttlMillis = ARGV[2]

if redis.call('GET', claimKey) ~= token then
  return 0
end
return redis.call('PEXPIRE', claimKey, ttlMillis)
`
	key := r.RecordKey(sessionID) + ":claim"
	result, err := r.client.Do(ctx, "EVAL", renewRecordClaimScript, 1, key, token, ttl.Milliseconds()).Int64()
	if err != nil {
		return false, fmt.Errorf("renew job claim: %w", err)
	}
	return result == 1, nil
}
