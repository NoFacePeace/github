package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"infra-agent-cloud/executor"
	"infra-agent-cloud/protocol"
	"infra-agent-cloud/runtime"
)

func TestRunnerExecutionFlow(t *testing.T) {
	for _, tc := range []struct {
		name          string
		final         string
		exitCode      int
		expired       bool
		reject        bool
		failFinal     bool
		failFailure   bool
		rejectSecrets bool
		want          []string
	}{
		{
			name:  "completed",
			final: `{"schemaVersion":"1","executionId":"execution","seq":3,"type":"completed","payload":{"result":{"exitCode":0,"text":"done"}}}`,
			want:  []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "started", "output", "destroy", "completed"},
		},
		{
			name:     "missing terminal",
			exitCode: 1,
			want:     []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "started", "output", "destroy", "failed"},
		},
		{
			name:      "terminal delivery failed",
			final:     `{"schemaVersion":"1","executionId":"execution","seq":3,"type":"completed","payload":{"result":{"exitCode":0,"text":"done"}}}`,
			failFinal: true,
			want:      []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "started", "output", "destroy", "completed"},
		},
		{
			name:    "lease expired",
			expired: true,
			want:    []string{"heartbeat", "claim", "ack"},
		},
		{
			name:          "secret claim rejected",
			rejectSecrets: true,
			want:          []string{"heartbeat", "claim", "accepted", "secrets", "failed", "ack"},
		},
		{
			name:   "lease rejected",
			reject: true,
			want:   []string{"heartbeat", "claim", "accepted", "secrets", "renew", "failed", "ack"},
		},
		{
			name:        "lease rejection event delivery failed",
			reject:      true,
			failFailure: true,
			want:        []string{"heartbeat", "claim", "accepted", "secrets", "renew", "failed", "ack"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var calls []string
			record := func(call string) { calls = append(calls, call) }
			job := &protocol.Job{
				MessageID: "execution", TaskID: "task", SessionID: "session", RunnerID: "runner",
				LeaseID: "lease", LeaseExpiresAt: time.Now().Add(time.Minute),
				Engine: "codex", Prompt: "hello", ExecutorSessionID: "previous",
			}
			if tc.expired {
				job.LeaseExpiresAt = time.Now().Add(-time.Minute)
			}
			acknowledged := make(chan struct{})
			startupOnly := tc.reject || tc.expired || tc.rejectSecrets
			store := &executionTestStore{
				jobs: []*protocol.Job{job}, record: record, failFinal: tc.failFinal, failFailure: tc.failFailure,
				onAck: func(string) {
					close(acknowledged)
					if startupOnly {
						cancel()
					}
				},
				onTerminal: func() {
					if !startupOnly {
						cancel()
					}
				},
			}
			client := &executionTestClient{record: record, reject: tc.reject, rejectSecrets: tc.rejectSecrets}
			process := &executionTestRuntime{
				record: record,
				start: func(spec *executor.Spec, secrets *executor.Secrets) (*runtime.Execution, error) {
					if spec.ExecutionID != job.MessageID || spec.ResumeSessionID != job.ExecutorSessionID ||
						spec.Prompt != job.Prompt || secrets.ExecutionID != spec.ExecutionID {
						return nil, errors.New("incorrect spec or secrets")
					}
					return &runtime.Execution{
						Stdout: io.MultiReader(waitForTestSignal{ctx, acknowledged}, strings.NewReader(`{"schemaVersion":"1","executionId":"execution","seq":1,"type":"started"}
{"schemaVersion":"1","executionId":"execution","seq":2,"type":"channel_output"}
`+tc.final)),
						Stderr: strings.NewReader("diagnostic"),
						Wait:   func(context.Context) (int, error) { return tc.exitCode, nil },
					}, nil
				},
			}

			node := New(Config{RunnerID: job.RunnerID, Capacity: 1}, client, store, process)
			if err := node.Run(ctx); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
		})
	}
}

type waitForTestSignal struct {
	ctx    context.Context
	signal <-chan struct{}
}

func (r waitForTestSignal) Read([]byte) (int, error) {
	select {
	case <-r.signal:
		return 0, io.EOF
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	}
}

func TestRunnerStartsNextJobBeforeFirstExecutionExits(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release := make(chan struct{})
	first := &protocol.Job{
		MessageID: "first", TaskID: "task1", SessionID: "session1", RunnerID: "runner",
		LeaseID: "lease1", LeaseExpiresAt: time.Now().Add(time.Minute),
	}
	second := &protocol.Job{
		MessageID: "second", TaskID: "task2", SessionID: "session2", RunnerID: "runner",
		LeaseID: "lease2", LeaseExpiresAt: first.LeaseExpiresAt,
	}
	var mu sync.Mutex
	var calls []string
	var completed int
	record := func(call string) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call)
		if call == "completed" {
			completed++
			if completed == 2 {
				cancel()
			}
		}
	}
	store := &executionTestStore{
		jobs: []*protocol.Job{first, first, second}, record: record,
		onAck: func(entryID string) {
			if entryID == "entry-"+second.MessageID {
				close(release)
			}
		},
	}
	process := &executionTestRuntime{
		record: record,
		start: func(spec *executor.Spec, _ *executor.Secrets) (*runtime.Execution, error) {
			wait := func(ctx context.Context) (int, error) {
				select {
				case <-release:
					return 0, nil
				case <-ctx.Done():
					return -1, ctx.Err()
				}
			}
			final := fmt.Sprintf(`{"schemaVersion":"1","executionId":%q,"seq":1,"type":"completed","payload":{"result":{"text":"done"}}}`, spec.ExecutionID)
			return &runtime.Execution{
				Stdout: io.MultiReader(waitForTestSignal{ctx, release}, strings.NewReader(final)),
				Stderr: strings.NewReader(""), Wait: wait, WaitForExit: wait,
			}, nil
		},
		stop: func(context.Context) error { return nil },
	}
	node := New(Config{RunnerID: "runner", Capacity: 2}, &executionTestClient{record: record}, store, process)
	if err := node.Run(ctx); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if want := []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "claim", "failed", "ack", "claim", "accepted", "secrets", "renew", "start", "ack"}; !slices.Equal(calls[:min(len(calls), len(want))], want) {
		t.Fatalf("calls = %v, want prefix %v", calls, want)
	}
	if completed != 2 {
		t.Fatalf("completed = %d, want 2", completed)
	}
}

func TestStopCommandWaitsForExecutionCleanup(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var calls []string
	record := func(call string) { calls = append(calls, call) }
	job := &protocol.Job{
		MessageID: "execution", TaskID: "task", SessionID: "session", RunnerID: "runner",
		LeaseID: "lease", LeaseExpiresAt: time.Now().Add(time.Minute),
	}
	output, writer := io.Pipe()
	exited := make(chan struct{})
	wait := func(ctx context.Context) (int, error) {
		select {
		case <-ctx.Done():
			return -1, ctx.Err()
		case <-exited:
			return 130, nil
		}
	}
	process := &executionTestRuntime{
		record: record,
		start: func(*executor.Spec, *executor.Secrets) (*runtime.Execution, error) {
			return &runtime.Execution{Stdout: output, Stderr: strings.NewReader(""), Wait: wait, WaitForExit: wait}, nil
		},
		stop: func(ctx context.Context) error {
			record("stop")
			_, err := io.WriteString(writer, `{"schemaVersion":"1","executionId":"execution","seq":1,"type":"stopped","payload":{"result":{}}}`+"\n")
			_ = writer.Close()
			close(exited)
			return err
		},
	}
	t.Cleanup(func() { _ = output.Close(); _ = writer.Close() })
	node := New(Config{RunnerID: job.RunnerID}, &executionTestClient{record: record}, &executionTestStore{record: record}, process)
	if err := node.handleJob(ctx, job); err != nil {
		t.Fatal(err)
	}
	err := node.handleCommand(ctx, &Command{
		Type: CommandTypeStop, RunnerID: job.RunnerID, TaskID: job.TaskID, SessionID: job.SessionID,
		ExecutionToken: job.LeaseID, ExpiresAt: job.LeaseExpiresAt,
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"accepted", "secrets", "renew", "start", "stop", "destroy", "stopped"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

type executionTestStore struct {
	Store
	jobs        []*protocol.Job
	record      func(string)
	failFinal   bool
	failFailure bool
	onAck       func(string)
	onTerminal  func()
}

func (s *executionTestStore) PublishHeartbeat(context.Context, protocol.Heartbeat, time.Duration) error {
	s.record("heartbeat")
	return nil
}

func (s *executionTestStore) ClaimJob(context.Context) (*protocol.Job, string, error) {
	if len(s.jobs) == 0 {
		return nil, "", nil
	}
	s.record("claim")
	job := s.jobs[0]
	s.jobs = s.jobs[1:]
	return job, "entry-" + job.MessageID, nil
}

func (s *executionTestStore) ClaimCommand(context.Context) (*Command, error) {
	return nil, nil
}

func (s *executionTestStore) PublishEvent(_ context.Context, event *protocol.Event) error {
	s.record(string(event.Type))
	if s.onTerminal != nil && (event.Type == protocol.EventTypeCompleted || event.Type == protocol.EventTypeFailed) {
		s.onTerminal()
	}
	if event.Type == protocol.EventTypeCompleted &&
		(s.failFinal || event.Payload.Result == nil || event.Payload.Result.Text == nil || *event.Payload.Result.Text != "done") {
		return errors.New("event delivery failed")
	}
	if event.Type == protocol.EventTypeFailed && s.failFailure {
		return errors.New("event delivery failed")
	}
	return nil
}

func (s *executionTestStore) AckJob(_ context.Context, entryID string) error {
	s.record("ack")
	if s.onAck != nil {
		s.onAck(entryID)
	}
	return nil
}

type executionTestClient struct {
	record        func(string)
	reject        bool
	rejectSecrets bool
}

func (c *executionTestClient) RenewExecution(context.Context, *protocol.Job) (time.Time, error) {
	c.record("renew")
	if c.reject {
		return time.Time{}, errors.New("execution lease rejected")
	}
	return time.Now().Add(time.Minute), nil
}

func (c *executionTestClient) ClaimSecrets(_ context.Context, job *protocol.Job) (*executor.Secrets, error) {
	c.record("secrets")
	if c.rejectSecrets {
		return nil, errors.New("secret claim rejected")
	}
	return &executor.Secrets{ExecutionID: job.MessageID}, nil
}

type executionTestRuntime struct {
	record func(string)
	start  func(*executor.Spec, *executor.Secrets) (*runtime.Execution, error)
	stop   func(context.Context) error
}

func (r *executionTestRuntime) Stop(ctx context.Context, _ *runtime.Execution) error {
	return r.stop(ctx)
}

func (r *executionTestRuntime) Start(_ context.Context, spec *executor.Spec, secrets *executor.Secrets) (*runtime.Execution, error) {
	r.record("start")
	return r.start(spec, secrets)
}

func (r *executionTestRuntime) Recover(context.Context) error {
	return nil
}

func (r *executionTestRuntime) Destroy(context.Context, *runtime.Execution) error {
	r.record("destroy")
	return nil
}
