package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	executionLeaseKeyPrefix = "infra-agent-cloud:lease:"
	runnerCapacityKeyPrefix = "infra-agent-cloud:capacity:"
)

// RenewLease 校验执行租约的归属，并延长租约和容量占位，返回新的到期时间。
// 租约不存在、已过期或归属不匹配时返回零值时间和 nil。
//
//   - 执行租约：infra-agent-cloud:lease:session-1
//   - Runner 容量：infra-agent-cloud:capacity:runner-1
func (r *Redis) RenewLease(ctx context.Context, taskID, sessionID, runnerID, leaseID string, ttl time.Duration) (time.Time, error) {
	const renewLeaseScript = `
local leaseKey = KEYS[1]
local capacityKey = KEYS[2]
local currentLease = ARGV[1]
local renewedLease = ARGV[2]
local leaseId = ARGV[3]
local expiresAtMs = tonumber(ARGV[4])
local ttlMs = ARGV[5]

-- 防止覆盖读取租约之后的并发更新。
if redis.call('GET', leaseKey) ~= currentLease then
  return 0
end

local now = redis.call('TIME')
local nowMs = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local slotExpiry = tonumber(redis.call('ZSCORE', capacityKey, leaseId) or '0')
if slotExpiry <= nowMs or expiresAtMs <= nowMs then
  return 0
end

redis.call('SET', leaseKey, renewedLease, 'PX', ttlMs)
redis.call('ZADD', capacityKey, expiresAtMs, leaseId)
local latest = redis.call('ZREVRANGE', capacityKey, 0, 0, 'WITHSCORES')
redis.call('PEXPIREAT', capacityKey, latest[2])
return 1
`

	ttlMs := ttl.Milliseconds()
	if ttlMs <= 0 {
		return time.Time{}, errors.New("execution lease TTL must be at least one millisecond")
	}
	leaseKey := executionLeaseKeyPrefix + sessionID
	capacityKey := runnerCapacityKeyPrefix + runnerID
	for range 3 {
		raw, err := r.client.Get(ctx, leaseKey).Bytes()
		if errors.Is(err, redis.Nil) {
			return time.Time{}, nil
		}
		if err != nil {
			return time.Time{}, fmt.Errorf("get execution lease: %w", err)
		}

		// 只替换到期时间，保留 LastSeq 和其他已保存字段。
		var lease map[string]json.RawMessage
		if err := json.Unmarshal(raw, &lease); err != nil {
			return time.Time{}, fmt.Errorf("decode execution lease: %w", err)
		}
		for field, expected := range map[string]string{
			"TaskID": taskID, "SessionID": sessionID, "RunnerID": runnerID, "ExecutionToken": leaseID,
		} {
			var actual string
			if err := json.Unmarshal(lease[field], &actual); err != nil {
				return time.Time{}, fmt.Errorf("decode execution lease field %s: %w", field, err)
			}
			if actual != expected {
				return time.Time{}, nil
			}
		}
		var currentExpiry time.Time
		if err := json.Unmarshal(lease["ExecutionExpiresAt"], &currentExpiry); err != nil {
			return time.Time{}, fmt.Errorf("decode execution lease expiration: %w", err)
		}
		now := time.Now()
		if !currentExpiry.After(now) {
			return time.Time{}, nil
		}
		expiresAt := now.Add(time.Duration(ttlMs) * time.Millisecond).UTC().Truncate(time.Millisecond)
		lease["ExecutionExpiresAt"], err = json.Marshal(expiresAt)
		if err != nil {
			return time.Time{}, fmt.Errorf("encode execution lease expiration: %w", err)
		}
		updated, err := json.Marshal(lease)
		if err != nil {
			return time.Time{}, fmt.Errorf("encode execution lease: %w", err)
		}
		result, err := r.client.Do(ctx, "EVAL", renewLeaseScript, 2, leaseKey, capacityKey,
			string(raw), string(updated), leaseID, expiresAt.UnixMilli(), ttlMs).Int64()
		if err != nil {
			return time.Time{}, fmt.Errorf("renew execution lease: %w", err)
		}
		if result == 1 {
			return expiresAt, nil
		}
	}
	return time.Time{}, errors.New("execution lease renewal contended")
}
