package redis

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"infra-agent-cloud/server"
)

// ListRunners 返回心跳有效的执行节点快照，无节点时返回空列表。
//
//   - 在线索引：infra-agent-cloud:heartbeats
//   - 心跳记录：infra-agent-cloud:heartbeat:runner-1
func (r *Redis) ListRunners(ctx context.Context) ([]server.Runner, error) {
	now := time.Now()
	score := now.UnixMilli()
	if err := r.client.Do(ctx, "ZREMRANGEBYSCORE", runnerHeartbeatsKey, "-inf", score).Err(); err != nil {
		return nil, fmt.Errorf("clean expired runner heartbeats: %w", err)
	}
	ids, err := r.client.Do(ctx, "ZRANGE", runnerHeartbeatsKey, score, "+inf", "BYSCORE").StringSlice()
	if err != nil {
		return nil, fmt.Errorf("list runner heartbeat IDs: %w", err)
	}
	if len(ids) == 0 {
		return []server.Runner{}, nil
	}
	args := make([]any, 1, len(ids)+1)
	args[0] = "MGET"
	for _, id := range ids {
		args = append(args, runnerHeartbeatKeyPrefix+id)
	}
	values, err := r.client.Do(ctx, args...).Slice()
	if err != nil {
		return nil, fmt.Errorf("get runner heartbeats: %w", err)
	}
	runners := make([]server.Runner, 0, len(values))
	for i, value := range values {
		if value == nil {
			continue
		}
		var heartbeat server.Runner
		if err := json.Unmarshal([]byte(value.(string)), &heartbeat); err != nil {
			return nil, fmt.Errorf("decode runner heartbeat %q: %w", ids[i], err)
		}
		if !heartbeat.ExpiresAt.After(now) {
			continue
		}
		runners = append(runners, heartbeat)
	}
	return runners, nil
}
