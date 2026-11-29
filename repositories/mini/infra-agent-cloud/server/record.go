package server

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"infra-agent-cloud/protocol"

	"github.com/redis/go-redis/v9"
)

const (
	jobClaimTTL         = 30 * time.Second
	jobRetentionSeconds = 24 * 60 * 60
)

type RecordStatus string

const (
	RecordStatusQueued      RecordStatus = "queued"
	RecordStatusDispatching RecordStatus = "dispatching"
	RecordStatusDispatched  RecordStatus = "dispatched"
	RecordStatusFailed      RecordStatus = "failed"
	RecordStatusCancelled   RecordStatus = "cancelled"
)

// Record 保存 Server 的调度状态和投递所需的执行参数。
type Record struct {
	Status         RecordStatus `json:"status"`
	Error          string       `json:"error"`
	QueuedAt       time.Time    `json:"queued_at"`
	ClaimToken     string       `json:"claim_token"`
	ClaimExpiresAt time.Time    `json:"claim_expires_at"`
	// Deadline 是排队调度的截止时间。
	Deadline time.Time `json:"deadline"`
	// Job 保存执行参数。选定 Runner 后补齐租约，投递重试复用已保存的消息。
	Job protocol.Job `json:"job"`
}

func (s *service) submitRecord(ctx context.Context, record *Record) error {
	if record.Job.MessageID == "" {
		record.Job.MessageID = rand.Text()
	}
	if record.Status == "" {
		record.Status = RecordStatusQueued
	}
	if record.QueuedAt.IsZero() {
		record.QueuedAt = time.Now()
	}
	if record.Deadline.IsZero() {
		record.Deadline = record.QueuedAt.Add(s.config.Scheduler.QueueTimeout)
	}
	return s.store.EnqueueRecord(ctx, record)
}

func (s *service) dispatchPending(ctx context.Context) error {
	sessionIDs, err := s.store.ListPendingSessionIDs(ctx)
	if err != nil {
		return err
	}
	for _, sessionID := range sessionIDs {
		if err := s.dispatchPendingJob(ctx, sessionID); err != nil {
			// 单条失败保留待调度记录，继续处理其他记录。
			slog.Warn("Job dispatch requires recovery", "sessionID", sessionID, "error", err)
		}
	}
	return nil
}

// dispatchPendingJob 处理单条调度记录，返回时尝试释放已获取的调度锁。
func (s *service) dispatchPendingJob(ctx context.Context, sessionID string) (err error) {
	claimToken, err := s.store.ClaimRecord(ctx, sessionID, jobClaimTTL)
	if err != nil {
		return err
	}
	if claimToken == "" {
		return nil
	}
	defer func() {
		err = errors.Join(err, s.store.ReleaseJobClaim(ctx, sessionID, claimToken))
	}()
	renewCtx, cancelRenewal := context.WithCancelCause(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := s.startJobClaimRenewal(renewCtx, sessionID, claimToken); err != nil {
			cancelRenewal(err)
		}
	})
	// 先取消并等待续期退出，再释放调度锁。
	renewalStopped := errors.New("job claim renewal stopped")
	defer func() {
		cancelRenewal(renewalStopped)
		wg.Wait()
		if cause := context.Cause(renewCtx); cause != renewalStopped {
			err = errors.Join(err, cause)
		}
	}()

	record, err := s.store.GetRecord(renewCtx, sessionID)
	if err != nil {
		return err
	}
	if record == nil {
		return nil
	}
	record.ClaimToken = claimToken
	if record.Status == RecordStatusQueued {
		// 准备前同步排队状态，业务层可能根据最新 Session 取消排队。
		if _, err := s.syncSessionDispatch(renewCtx, record); err != nil {
			return err
		}
		latest, err := s.store.GetRecord(renewCtx, sessionID)
		if err != nil {
			return err
		}
		if latest == nil || latest.Status != RecordStatusQueued {
			return nil
		}
		record = latest
		record.ClaimToken = claimToken
	}
	if record.Status == RecordStatusQueued && !record.Deadline.IsZero() && !time.Now().Before(record.Deadline) {
		failed := *record
		failed.Status = RecordStatusFailed
		failed.Error = "job dispatch deadline exceeded"
		// 先保存调度失败，再由后面的统一入口同步 Session。
		saved, err := s.store.SaveRecord(renewCtx, &failed, claimToken)
		if err != nil {
			return err
		}
		if !saved {
			return nil
		}
		*record = failed
	}
	if record.Status == RecordStatusQueued {
		lease, err := s.store.GetExecutionLease(renewCtx, record.Job.SessionID)
		if err != nil {
			return err
		}
		if lease != nil {
			// queued 尚无可发布的固定消息，先清理遗留预占。
			released, err := s.store.ReleaseExecutionLease(renewCtx, record.Job.SessionID, lease.ExecutionToken)
			if err != nil {
				return err
			}
			if !released {
				return nil
			}
		}
		runners, err := s.store.ListRunners(renewCtx)
		if err != nil {
			return err
		}
		var selected *Runner
		for i := range runners {
			runner := &runners[i]
			if record.Job.RunnerID != "" && runner.ID != record.Job.RunnerID {
				continue
			}
			if runner.Status != RunnerStatusOnline ||
				!slices.Contains(runner.Engines, record.Job.Engine) ||
				(record.Job.RunnerID == "" && runner.ActiveSessions >= runner.Capacity) {
				continue
			}
			selected = runner
			break
		}
		if selected == nil {
			return errors.New("no available compatible runner")
		}
		lease, err = s.store.ReserveExecutionLease(renewCtx, record.Job.TaskID, record.Job.SessionID, selected.ID, selected.Capacity, 5*time.Minute)
		if err != nil {
			return err
		}
		record.Job.RunnerID = lease.RunnerID
		record.Job.LeaseID = lease.ExecutionToken
		record.Job.LeaseExpiresAt = lease.ExecutionExpiresAt
		record.Status = RecordStatusDispatching
		// 固定消息持久化成功后才允许投递；保存结果不确定时保留租约供后续恢复。
		saved, err := s.store.SaveRecord(renewCtx, record, claimToken)
		if err != nil {
			return err
		}
		if !saved {
			return nil
		}
	}
	if record.Status == RecordStatusDispatching {
		// 调度记录保存后更新 Session 绑定；重试时同样补写，成功后才投递。
		if err := s.store.UpdateSessionRunner(renewCtx, record.Job.SessionID, record.Job.RunnerID); err != nil {
			return err
		}
		dispatchErr := s.store.PublishJob(renewCtx, &record.Job)
		if renewCtx.Err() != nil {
			return renewCtx.Err()
		}
		result := *record
		result.Status = RecordStatusDispatched
		if dispatchErr != nil {
			if !errors.Is(dispatchErr, ErrExecutionLeaseExpired) && !errors.Is(dispatchErr, ErrDispatchConflict) {
				return dispatchErr
			}
			// 确定失败先保存调度结果，再交给后面的业务同步和收尾；其他错误保留原阶段重试。
			result.Status = RecordStatusFailed
			result.Error = dispatchErr.Error()
		}
		saved, err := s.store.SaveRecord(renewCtx, &result, claimToken)
		if err != nil {
			return err
		}
		if !saved {
			return errors.New("job dispatch confirmation rejected")
		}
		*record = result
	}
	settled, err := s.syncSessionDispatch(renewCtx, record)
	if err != nil {
		return err
	}
	if !settled {
		return nil
	}
	if record.Status == RecordStatusDispatched || record.Status == RecordStatusFailed || record.Status == RecordStatusCancelled {
		_, err = s.store.AcknowledgeJobDispatch(renewCtx, record.Job.SessionID, claimToken)
		return err
	}
	return nil
}

// syncSessionDispatch 统一复查最新 Session、同步调度摘要，并处理失败、取消排队及停止补偿。
// 调度层须先分类异常并保存调度结果，本方法仅同步已形成的调度状态。
// 返回 true 表示业务处理完成，允许调度收尾；false 表示仍需补偿，保留待调度记录。
func (s *service) syncSessionDispatch(ctx context.Context, record *Record) (bool, error) {
	session, err := s.store.UpdateSessionDispatch(ctx, record.Job.SessionID, &SessionDispatch{
		MessageID: record.Job.MessageID,
		Status:    record.Status,
		QueuedAt:  record.QueuedAt,
		Deadline:  record.Deadline,
		Error:     record.Error,
	})
	if err != nil {
		return false, err
	}
	if session == nil {
		return false, errors.New("session not found")
	}
	if session.Status == SessionStatusRunning {
		return true, nil
	}
	// queued 尚未形成固定执行消息；没有执行 token 的失败或取消也只可能留下未发布的预占。
	unpublished := record.Status == RecordStatusQueued ||
		((record.Status == RecordStatusFailed || record.Status == RecordStatusCancelled) && record.Job.LeaseID == "")
	if record.Status == RecordStatusQueued {
		cancelled := *record
		cancelled.Status = RecordStatusCancelled
		saved, err := s.store.SaveRecord(ctx, &cancelled, record.ClaimToken)
		if err != nil {
			return false, err
		}
		if !saved {
			return false, nil
		}
		*record = cancelled
		s.wakeScheduler()
	}
	if !unpublished && session.Status == SessionStatusCompleted {
		return true, nil
	}
	lease, err := s.store.GetExecutionLease(ctx, record.Job.SessionID)
	if err != nil {
		return false, err
	}
	if lease == nil {
		return true, nil
	}
	if unpublished {
		// 明确尚未发布的预占可以直接释放；token 已变化时保留记录，交给后续扫描复查。
		released, err := s.store.ReleaseExecutionLease(ctx, record.Job.SessionID, lease.ExecutionToken)
		if err != nil {
			return false, err
		}
		if released {
			s.wakeScheduler()
		}
		return released, nil
	}
	// 已进入投递阶段时按当前租约发送停止命令，重试复用命令 ID，不提前释放执行容量。
	if err := s.store.PublishCommand(ctx, &RunnerCommand{
		ID:             "stop:" + lease.ExecutionToken,
		Type:           RunnerCommandTypeStop,
		RunnerID:       lease.RunnerID,
		TaskID:         lease.TaskID,
		SessionID:      lease.SessionID,
		ExecutionToken: lease.ExecutionToken,
		ExpiresAt:      lease.ExecutionExpiresAt,
	}); err != nil {
		return false, err
	}
	return false, nil
}

// startJobClaimRenewal 定期续期，直到上下文取消或续期失败。
func (s *service) startJobClaimRenewal(ctx context.Context, sessionID, claimToken string) error {
	ticker := time.NewTicker(jobClaimTTL / 3)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if err := s.renewJobClaim(ctx, sessionID, claimToken); err != nil {
				return err
			}
		}
	}
}

func (s *service) renewJobClaim(ctx context.Context, sessionID, claimToken string) error {
	requestCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	ok, err := s.store.RenewRecordClaim(requestCtx, sessionID, claimToken, jobClaimTTL)
	if err != nil {
		return fmt.Errorf("renew job claim: %w", err)
	}
	if !ok {
		return errors.New("job claim is no longer valid")
	}
	return nil
}

var saveRecordScript = redis.NewScript(`
-- 校验当前调度锁，阻止已失去处理权的调度器覆盖记录。
if redis.call('GET', KEYS[2]) ~= ARGV[1] then return 0 end
-- 保存调用方准备好的状态和固定消息，保留待调度集合成员及当前锁。
redis.call('SET', KEYS[1], ARGV[2])
return 1
`)

var cancelQueuedJobScript = redis.NewScript(`
-- 仅在排队阶段取消，不能覆盖已经形成固定消息的投递阶段。
local raw = redis.call('GET', KEYS[1])
if not raw then return 0 end
local record = cjson.decode(raw)
if record.status == 'cancelled' then return 1 end
if record.status ~= 'queued' then return 0 end
record.status = 'cancelled'
redis.call('SET', KEYS[1], cjson.encode(record))
-- 使旧调度器的带 token 保存失效，pending 成员仍保留供后续收尾。
redis.call('DEL', KEYS[2])
return 1
`)

var acknowledgeJobDispatchScript = redis.NewScript(`
-- KEYS：1 为调度记录，2 为调度锁，3 为待调度集合。
-- ARGV：1 为锁 token，2 为 SessionID，3 为调度记录保留秒数。
if redis.call('GET', KEYS[2]) ~= ARGV[1] then return 0 end
local raw = redis.call('GET', KEYS[1])
if not raw then return 0 end
-- 读取存储中的最新状态，不能移除仍在排队或投递的记录。
local record = cjson.decode(raw)
if record.status ~= 'dispatched' and record.status ~= 'failed' and record.status ~= 'cancelled' then return 0 end
-- 只结束调度；完整记录短期保留，执行租约、容量和调度锁由各自流程处理。
redis.call('ZREM', KEYS[3], ARGV[2])
redis.call('EXPIRE', KEYS[1], ARGV[3])
return 1
`)

var releaseJobClaimScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
return redis.call('DEL', KEYS[1])
`)

func (s *store) GetRecord(ctx context.Context, sessionID string) (*Record, error) {
	data, err := s.redis.Get(ctx, s.RecordKey(sessionID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get dispatch record: %w", err)
	}
	var record Record
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("decode dispatch record: %w", err)
	}
	return &record, nil
}

// SaveRecord 通过 Lua 校验调度锁 token，并写入完整调度记录。
func (s *store) SaveRecord(ctx context.Context, record *Record, claimToken string) (bool, error) {
	data, err := json.Marshal(record)
	if err != nil {
		return false, fmt.Errorf("marshal dispatch record: %w", err)
	}
	key := s.RecordKey(record.Job.SessionID)
	result, err := saveRecordScript.Run(ctx, s.redis, []string{key, key + ":claim"}, claimToken, string(data)).Int64()
	if err != nil {
		return false, fmt.Errorf("save dispatch record: %w", err)
	}
	return result == 1, nil
}

// CancelQueuedJob 不依赖调用方持有调度锁，以状态条件更新和锁失效阻止继续准备。
func (s *store) CancelQueuedJob(ctx context.Context, sessionID string) (bool, error) {
	key := s.RecordKey(sessionID)
	result, err := cancelQueuedJobScript.Run(ctx, s.redis, []string{key, key + ":claim"}).Int64()
	if err != nil {
		return false, fmt.Errorf("cancel queued job: %w", err)
	}
	return result == 1, nil
}

// AcknowledgeJobDispatch 通过 Lua 校验调度锁及最新状态，并完成队列移除和记录过期设置。
func (s *store) AcknowledgeJobDispatch(ctx context.Context, sessionID, claimToken string) (bool, error) {
	key := s.RecordKey(sessionID)
	result, err := acknowledgeJobDispatchScript.Run(ctx, s.redis,
		[]string{key, key + ":claim", s.PendingRecordsKey()},
		claimToken, sessionID, jobRetentionSeconds,
	).Int64()
	if err != nil {
		return false, fmt.Errorf("acknowledge job dispatch: %w", err)
	}
	return result == 1, nil
}

func (s *store) ReleaseJobClaim(ctx context.Context, sessionID, token string) error {
	key := s.RecordKey(sessionID) + ":claim"
	if err := releaseJobClaimScript.Run(ctx, s.redis, []string{key}, token).Err(); err != nil {
		return fmt.Errorf("release job claim: %w", err)
	}
	return nil
}
