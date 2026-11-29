package runner

import (
	"context"
	"time"

	"infra-agent-cloud/executor"
	"infra-agent-cloud/protocol"
)

// Client 封装 Runner 对 Server 的 HTTP 调用。
type Client interface {
	// RenewExecution 返回 Server 确认的租约过期时间。
	RenewExecution(ctx context.Context, job *protocol.Job) (time.Time, error)
	// ClaimSecrets 领取本轮凭证，无凭证时返回 nil, nil。
	ClaimSecrets(ctx context.Context, job *protocol.Job) (*executor.Secrets, error)
}
