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
	executionLeaseKeyPrefix    = "infra-agent-cloud:lease:"
	runnerCapacityKeyPrefix    = "infra-agent-cloud:capacity:"
	runnerMaintenanceKeyPrefix = "infra-agent-cloud:maintenance:"
)

// GetExecutionLease 查询指定 Session 的执行租约。
//
//   - 执行租约：infra-agent-cloud:lease:session-1
func (r *Redis) GetExecutionLease(ctx context.Context, sessionID string) (*server.ExecutionLease, error) {
	data, err := r.client.Do(ctx, "GET", executionLeaseKeyPrefix+sessionID).Text()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get execution lease: %w", err)
	}
	var lease server.ExecutionLease
	if err := json.Unmarshal([]byte(data), &lease); err != nil {
		return nil, fmt.Errorf("decode execution lease: %w", err)
	}
	return &lease, nil
}

// ReserveLease 通过 Lua 完成节点检查、执行租约创建和容量预占。
//
//   - 执行租约：infra-agent-cloud:lease:session-1
//   - Runner 容量：infra-agent-cloud:capacity:runner-1
//   - Runner 维护标记：infra-agent-cloud:maintenance:runner-1
//   - Runner 心跳：infra-agent-cloud:heartbeat:runner-1
func (r *Redis) ReserveLease(ctx context.Context, taskID, sessionID, runnerID string, capacity int, ttl time.Duration) (*server.ExecutionLease, error) {
	const reserveLeaseScript = `
local leaseKey = KEYS[1]
local capacityKey = KEYS[2]
local maintenanceKey = KEYS[3]
local heartbeatKey = KEYS[4]
local leasePayload = ARGV[1]
local leaseId = ARGV[2]
local nowMs = ARGV[3]
local runnerCapacity = tonumber(ARGV[4])
local expiresAtMs = ARGV[5]
local ttlMs = ARGV[6]

-- 返回值：1 为成功，0 为满载，-1 为已有租约，-2 为节点不可用。

-- 维护中的节点不接收新任务。
if redis.call('EXISTS', maintenanceKey) == 1 then
  return -2
end

-- 心跳 key 不存在或节点非在线时拒绝预占；心跳 key 依靠自身 TTL 过期。
local raw = redis.call('GET', heartbeatKey)
if not raw then
  return -2
end
local heartbeat = cjson.decode(raw)
if heartbeat.Status ~= 'online' then
  return -2
end

-- 同一 Session 不能覆盖已有租约，也不能重复占用名额。
if redis.call('EXISTS', leaseKey) == 1 then
  return -1
end

-- 容量成员的 score 是租约到期时间，先移除已经到期的占用。
redis.call('ZREMRANGEBYSCORE', capacityKey, '-inf', nowMs)

-- 取调用方与最新心跳容量的较小值，防止使用旧快照超额分配。
local limit = math.min(runnerCapacity, tonumber(heartbeat.Capacity or 0))
if redis.call('ZCARD', capacityKey) >= limit then
  return 0
end

-- 保存带有效期的租约，再以执行 token 为成员占用一个名额。
redis.call('SET', leaseKey, leasePayload, 'PX', ttlMs)
redis.call('ZADD', capacityKey, expiresAtMs, leaseId)

-- 容量集合在剩余租约最晚到期时自动清理，避免提前删除仍有效的占用。
local latest = redis.call('ZREVRANGE', capacityKey, 0, 0, 'WITHSCORES')
redis.call('PEXPIREAT', capacityKey, latest[2])
return 1
`

	if ttl.Milliseconds() <= 0 {
		return nil, errors.New("execution lease TTL must be at least one millisecond")
	}
	now := time.Now()
	lease := &server.ExecutionLease{
		TaskID:             taskID,
		SessionID:          sessionID,
		RunnerID:           runnerID,
		ExecutionToken:     rand.Text(),
		ExecutionExpiresAt: now.Add(ttl),
	}
	data, err := json.Marshal(lease)
	if err != nil {
		return nil, fmt.Errorf("marshal execution lease: %w", err)
	}
	result, err := r.client.Do(ctx, "EVAL", reserveLeaseScript, 4,
		executionLeaseKeyPrefix+sessionID,
		runnerCapacityKeyPrefix+runnerID,
		runnerMaintenanceKeyPrefix+runnerID,
		runnerHeartbeatKeyPrefix+runnerID,
		string(data), lease.ExecutionToken, now.UnixMilli(), capacity,
		lease.ExecutionExpiresAt.UnixMilli(), ttl.Milliseconds(),
	).Int64()
	if err != nil {
		return nil, fmt.Errorf("reserve execution lease: %w", err)
	}
	switch result {
	case 1:
		return lease, nil
	case -1:
		return nil, errors.New("session already has an active execution lease")
	case -2:
		return nil, fmt.Errorf("runner unavailable: %s", runnerID)
	default:
		return nil, fmt.Errorf("runner capacity unavailable: %s", runnerID)
	}
}

// ReleaseLease 校验租约归属，并原子释放执行租约和 Runner 的容量占位。
//
//   - 执行租约：infra-agent-cloud:lease:session-1
//   - Runner 容量：infra-agent-cloud:capacity:runner-1
func (r *Redis) ReleaseLease(ctx context.Context, sessionID, runnerID, leaseID string) (bool, error) {
	const releaseLeaseScript = `
local leaseKey = KEYS[1]
local capacityKey = KEYS[2]
local leaseId = ARGV[1]
local runnerId = ARGV[2]

local raw = redis.call('GET', leaseKey)
if not raw then
  return 0
end

local lease = cjson.decode(raw)
if lease.ExecutionToken ~= leaseId or lease.RunnerID ~= runnerId then
  return 0
end

redis.call('ZREM', capacityKey, leaseId)
redis.call('DEL', leaseKey)

local latest = redis.call('ZREVRANGE', capacityKey, 0, 0, 'WITHSCORES')
if #latest > 0 then
  redis.call('PEXPIREAT', capacityKey, latest[2])
end
return 1
`
	result, err := r.client.Do(ctx, "EVAL", releaseLeaseScript, 2,
		executionLeaseKeyPrefix+sessionID, runnerCapacityKeyPrefix+runnerID, leaseID, runnerID,
	).Int64()
	if err != nil {
		return false, fmt.Errorf("release execution lease: %w", err)
	}
	return result == 1, nil
}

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
