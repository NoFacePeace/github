package server

import (
	"context"
	"time"

	"infra-agent-cloud/protocol"
)

// EventEntry 保存从 Stream 读到的消息 ID、事件和单条消息的解码错误。
type EventEntry struct {
	EntryID string
	Event   *protocol.Event
	Err     error
}

// Store 定义任务创建流程所需的数据存取接口。
type Store interface {
	// ConsumeEvents 读取一批执行事件，返回 Stream 消息 ID 和单条解码结果。
	ConsumeEvents(ctx context.Context, count int, pendingMinIdle time.Duration) ([]EventEntry, error)
	// AppendEvents 按序号追加同一 Session 的事件，重复投递可安全重试。
	AppendEvents(ctx context.Context, events []*protocol.Event) error
	// AckEvents 按 Stream 消息 ID 批量确认并删除已处理的事件。
	AckEvents(ctx context.Context, entryIDs []string) error
	GetAgent(ctx context.Context, agentID string) (*Agent, error)
	GetVersion(ctx context.Context, versionID string) (*AgentVersion, error)
	CreateTask(ctx context.Context, task *Task) error
	GetTask(ctx context.Context, taskID string) (*Task, error)
	// GetLastSession 返回任务的上一轮 Session，无记录时返回 nil, nil。
	// 实现须按稳定的执行轮次顺序取最新一条，不能按随机 ID 判断先后。
	GetLastSession(ctx context.Context, taskID string) (*Session, error)
	GetSession(ctx context.Context, sessionID string) (*Session, error)
	// UpdateSession 按 session.ID 更新已有会话。
	// 写入终态时须原子地将 running 改为目标状态，仅更新状态、错误及引擎会话 ID。
	// 若并发操作已提交终态，保留原值并返回 nil；会话不存在或提交失败则返回错误。
	UpdateSession(ctx context.Context, session *Session) error
	// StopSession 在数据库事务中锁定最新 Session，将 running 改为 stopped 并返回最新快照。
	// 重复停止须幂等，不覆盖 completed、failed 等已有终态；不存在时返回 nil, nil。
	// 不释放执行租约或容量；非 running 状态须拒绝后续执行续约。
	StopSession(ctx context.Context, sessionID string) (*Session, error)
	// UpdateSessionDispatch 在数据库事务内锁定并读取最新 Session，返回更新后的快照。
	// 仅对 running 会话更新 Dispatch；已有更晚阶段的摘要时，忽略迟到的 queued 摘要。
	// failed 调度将 running 会话置为 failed 并记录错误，cancelled 调度置为 stopped。
	// 不覆盖已有业务终态，不更新其他会话字段；事务提交后释放行锁，再由 Service 做远程补偿。
	UpdateSessionDispatch(ctx context.Context, sessionID string, dispatch *SessionDispatch) (*Session, error)
	// UpdateSessionRunner 仅更新 Session 的 RunnerID，不修改状态及其他字段。
	// 相同绑定重复更新须幂等；已有不同 Runner 绑定时返回冲突，不得直接覆盖。
	UpdateSessionRunner(ctx context.Context, sessionID, runnerID string) error
	// ListRecoverableSessions 分页查询恢复候选：早于 startupBefore 创建且尚未启动执行的 running 会话、
	// 执行租约已失效的 running 会话，以及已 failed 或 stopped 但仍持有有效执行租约的会话。
	// 租约有效性以存储端当前时间判断；候选仅供 Service 复查，不代表可直接更新状态。
	// cursor 为空表示第一页，limit 须为正数；使用稳定游标分页，返回的下一页游标为空表示扫描结束。
	// Service 须结合 调度状态和截止时间复查，不能仅因尚无执行租约就判定排队会话失败。
	ListRecoverableSessions(ctx context.Context, startupBefore time.Time, cursor string, limit int) ([]Session, string, error)
	// FailSessionIfLeaseExpired 在数据库事务内锁定并复查最新 Session、调度阶段和 Redis 执行租约。
	// 仅当 Session 仍 running、CreatedAt 非零且不晚于 startupBefore，调度记录不存在或已 dispatched，
	// 并且执行租约仍不存在时，才标记 failed 并保存原因；不覆盖已有终态，不释放租约或容量。
	// 更新成功返回 true；复查条件不满足返回 false, nil；存储异常返回错误。
	FailSessionIfLeaseExpired(ctx context.Context, sessionID string, startupBefore time.Time, reason string) (bool, error)
	// CreateSession 创建即为 running，须通过数据库唯一约束保证同一 Task 最多有一个 running 的 Session。
	// MySQL 可使用生成列：running 时取 TaskID，其他状态取 NULL，再对该列建立唯一索引。
	// 历史会话不受影响；并发创建触发唯一键冲突时，应返回任务已有活跃会话的错误。
	// 状态更新进入活跃状态时同样受此约束保护，不能仅依赖 Service 先查询后创建。
	CreateSession(ctx context.Context, session *Session) error
	// FailSession 将未结束的 Session 原子标记为 failed 并保存原因，不覆盖已有终态。
	// 失败状态作为撤销执行授权的依据，后续预留和执行续约须检查并拒绝该 Session。
	// 不立即清除执行 token、执行租约期限或释放容量，等待退出确认或原租约到期后回收。
	// 重复调用不改变已记录的终态；本方法不发送停止指令，也不保证远程进程已退出。
	FailSession(ctx context.Context, sessionID, reason string) error
	// EnqueueRecord 按 SessionID 原子去重，首次提交时保存调度记录并加入待调度队列。
	// SessionID 对应的调度记录已存在时直接成功，不重复入队，也不覆盖已有记录。
	// Redis 实现通过 Lua 原子保存记录和队列成员；数据库实现须使用 SessionID 唯一约束。
	EnqueueRecord(ctx context.Context, record *Record) error
	// ListPendingSessionIDs 按入队顺序返回待调度的 Session ID。
	ListPendingSessionIDs(ctx context.Context) ([]string, error)
	// ClaimRecord 获取调度租约并返回租约 ID 和到期时间，已被占用时返回空 ID、零时间和 nil。
	// ttl 仅控制调度锁的有效期。
	ClaimRecord(ctx context.Context, sessionID string, ttl time.Duration) (leaseID string, expiresAt time.Time, err error)
	// GetRecord 按 SessionID 查询最新调度记录，包含调度状态和执行归属；不存在时返回 nil, nil。
	// 调度流程先获取锁再读取，其他查询场景无需获取调度锁。
	GetRecord(ctx context.Context, sessionID string) (*Record, error)
	// SaveRecord 校验调度租约 ID 后保存完整调度记录，状态由调用方设置。
	// 准备完成时将状态设为 dispatching，并保存固定消息，供后续投递重试复用。
	// 保存成功返回 true；锁不存在或租约 ID 不匹配返回 false, nil，不覆盖记录。
	// 不修改执行租约、Session 或待调度集合，也不释放调度锁。
	SaveRecord(ctx context.Context, record *Record, leaseID string) (bool, error)
	// CancelQueuedRecord 原子将 queued 改为 cancelled，并删除调度锁，阻止旧调度器继续保存。
	// 已 cancelled 返回 true；记录不存在或已进入其他状态返回 false，不覆盖其状态。
	// 保留调度记录和 pending 成员，由业务同步及确认流程完成收尾；不释放执行租约或容量。
	CancelQueuedRecord(ctx context.Context, sessionID string) (bool, error)
	// AcknowledgeRecord 校验调度租约 ID，确认调度记录为 dispatched、failed 或 cancelled 后，
	// 从待调度集合移除 SessionID，并将调度记录保留 24 小时；重复确认可安全重试。
	// 锁失效、记录不存在或状态不符返回 false, nil；不释放执行租约、容量或调度锁。
	AcknowledgeRecord(ctx context.Context, sessionID, leaseID string) (bool, error)
	// RenewRecordClaim 校验调度租约 ID 后按 ttl 续期，锁失效时返回 false, nil。
	RenewRecordClaim(ctx context.Context, sessionID, leaseID string, ttl time.Duration) (bool, error)
	// ReleaseRecordClaim 仅删除租约 ID 匹配的调度锁，锁不存在或已换持有者时不删除。
	ReleaseRecordClaim(ctx context.Context, sessionID, leaseID string) error
	// FailJob 在同一事务中校验调度租约 ID 和有效期，将调度记录及对应 Session 标记为失败并保存原因。
	// 同时清除领取信息，使记录不再参与调度；不得覆盖已结束的 Session 状态。
	// 成功返回 true, nil；领取失效或 记录已结束调度时返回 false, nil；存储异常返回错误。
	FailJob(ctx context.Context, sessionID, leaseID, reason string) (bool, error)
	// GetExecutionLease 查询 Session 当前的执行租约，不存在时返回 nil, nil。
	GetExecutionLease(ctx context.Context, sessionID string) (*ExecutionLease, error)
	// ReleaseLease 校验 Runner ID 和租约 ID，原子释放对应租约和 Runner 容量占用。
	// 租约不存在或归属不匹配时返回 false, nil。
	ReleaseLease(ctx context.Context, sessionID, runnerID, leaseID string) (bool, error)
	// ReserveLease 为指定 Session 创建执行租约，并原子占用目标 Runner 的一个并发名额。
	// 检查 Runner 在线且未维护、Session 无已有租约；清理过期容量成员后检查剩余名额。
	// capacity 是调用方读取的并发上限，预占时须与最新心跳中的上限取较小值；ttl 必须为正数。
	// 成功时生成执行 token、设置租约期限并返回租约；已有租约、节点不可用或满载时返回错误。
	// 不更新调度记录或 Session，不投递消息；调度锁和调度记录的保存由外层负责。
	ReserveLease(ctx context.Context, taskID, sessionID, runnerID string, capacity int, ttl time.Duration) (*ExecutionLease, error)
	// ReserveExecution 原子校验调度租约 ID 和有效期，并为任务预留目标 Runner 的并发名额。
	// 须检查 Runner 在线、支持记录指定的引擎且仍有容量；已绑定 Runner 的任务不得改投其他节点。
	// 首次预留生成执行 token，以存储端当前时间加 ttl 设置执行租约期限，ttl 必须为正数。
	// 同时保存调度记录和 Session 的 Runner 绑定，将记录状态设为 dispatching，返回更新后的记录。
	// 重复预留须复用已保存且有效的同一执行租约，不能重复占用名额或更换目标 Runner。
	// 已有执行租约失效时返回错误，由调用方处理恢复，不得静默生成新租约重新投递。
	// 领取失效、Runner 不可用、容量不足或存储异常均返回错误；本方法不投递消息或启动执行。
	ReserveExecution(ctx context.Context, sessionID, leaseID, runnerID string, ttl time.Duration) (*Record, error)
	// ListRunners 返回执行节点的状态、引擎能力和容量快照，无节点时返回空列表。
	// Service 用于查找已绑定节点或选择候选节点，实际预留仍须原子复查节点状态与容量。
	ListRunners(ctx context.Context) ([]Runner, error)
	// PublishJob 将已确定的执行消息幂等投递至 job.RunnerID 对应的执行通道。
	// 未发布时按 Redis 时间校验消息携带的租约到期时间；使用固定的 MessageID 和消息内容重试。
	// 发布去重标记与消息写入须原子完成；不向 Runner 暴露调度领取 token 等内部字段。
	// 成功仅表示消息已投递，不表示 Runner 已开始执行；结果不确定时返回错误，供同消息重试。
	PublishJob(ctx context.Context, job *protocol.Job, maxLen int) error
	// PublishCommand 将控制指令发送至 command.RunnerID 对应的命令通道。
	// 同一命令重试时复用 ID 和目标执行 token，Runner 须支持重复消费并校验执行归属及有效期。
	// 成功仅表示命令已发送，不保证执行已停止；本方法不清除执行租约或释放容量。
	PublishCommand(ctx context.Context, command *RunnerCommand) error
}
