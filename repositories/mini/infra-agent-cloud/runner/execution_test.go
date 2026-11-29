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
		failStart     bool
		failFailure   bool
		rejectSecrets bool
		want          []string
	}{
		{
			name:  "completed",
			final: `{"schemaVersion":"1","executionId":"execution","seq":3,"type":"completed","payload":{"result":{"exitCode":0,"text":"done"}}}`,
			want:  []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "stdout", "stdout", "stdout", "destroy", "completed"},
		},
		{
			name:  "terminal event larger than the default scanner limit",
			final: `{"schemaVersion":"1","executionId":"execution","seq":3,"type":"completed","payload":{"result":{"exitCode":0,"text":"` + strings.Repeat("x", 64*1024) + `"}}}`,
			want:  []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "stdout", "stdout", "stdout", "destroy", "completed"},
		},
		{
			name:     "nonzero executor exit",
			exitCode: 1,
			want:     []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "ack", "stdout", "stdout", "failed"},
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
			name:      "executor startup failed",
			failStart: true,
			want:      []string{"heartbeat", "claim", "accepted", "secrets", "renew", "start", "failed", "ack"},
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
			record := func(call string) {
				calls = append(calls, call)
				if call == "completed" || (tc.exitCode != 0 && call == "failed") {
					cancel()
				}
			}
			var stdout []string
			outputLines := []string{
				`{"schemaVersion":"1","executionId":"execution","seq":1,"type":"started"}`,
				"  plain executor output  ",
			}
			if tc.final != "" {
				outputLines = append(outputLines, tc.final)
			}
			job := &protocol.Job{
				MessageID: "execution", TaskID: "task", SessionID: "session", RunnerID: "runner",
				LeaseID: "lease", LeaseExpiresAt: time.Now().Add(time.Minute),
				Engine: "codex", Prompt: "hello", ExecutorSessionID: "previous",
			}
			if tc.expired {
				job.LeaseExpiresAt = time.Now().Add(-time.Minute)
			}
			acknowledged := make(chan struct{})
			stdoutReported := make(chan struct{})
			startupOnly := tc.reject || tc.expired || tc.rejectSecrets || tc.failStart
			store := &executionTestStore{
				jobs: []*protocol.Job{job}, record: record, failFailure: tc.failFailure,
				onStdout: func(data string) {
					stdout = append(stdout, data)
					if len(stdout) == len(outputLines) {
						close(stdoutReported)
					}
				},
				onAck: func(string) {
					close(acknowledged)
					if startupOnly {
						cancel()
					}
				},
			}
			client := &executionTestClient{record: record, reject: tc.reject, rejectSecrets: tc.rejectSecrets}
			process := &executionTestRuntime{
				record: record,
				start: func(spec *executor.Spec, secrets *executor.Secrets) (*runtime.Execution, error) {
					if tc.failStart {
						return nil, errors.New("executor startup failed")
					}
					if spec.ExecutionID != job.MessageID || spec.ResumeSessionID != job.ExecutorSessionID ||
						spec.Prompt != job.Prompt || secrets == nil || secrets.ExecutionID != spec.ExecutionID ||
						secrets.SchemaVersion != spec.SchemaVersion || secrets.ProviderAPIKey != "test-key" ||
						secrets.CodexAuthJSON != "{}" {
						return nil, errors.New("incorrect spec or secrets")
					}
					return &runtime.Execution{
						Stdout: io.MultiReader(waitForTestSignal{ctx, acknowledged}, strings.NewReader(strings.Join(outputLines, "\n"))),
						Stderr: strings.NewReader("diagnostic"),
						Wait: func(ctx context.Context) error {
							if tc.exitCode != 0 {
								select {
								case <-stdoutReported:
									return fmt.Errorf("executor exited with code %d", tc.exitCode)
								case <-ctx.Done():
									return ctx.Err()
								}
							}
							return nil
						},
					}, nil
				},
			}

			cfg := DefaultConfig()
			cfg.RunnerID = job.RunnerID
			cfg.Capacity = 1
			node := New(cfg, client, store, process)
			if err := node.Run(ctx); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Fatalf("calls = %v, want %v", calls, tc.want)
			}
			if startupOnly && len(node.active) != 0 {
				t.Fatal("startup failure left an active execution registered")
			}
			if !startupOnly && !slices.Equal(stdout, outputLines) {
				t.Fatal("stdout payload did not preserve the executor output lines")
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
			wait := func(ctx context.Context) error {
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			final := fmt.Sprintf(`{"schemaVersion":"1","executionId":%q,"seq":1,"type":"completed","payload":{"result":{"text":"done"}}}`, spec.ExecutionID)
			return &runtime.Execution{
				Stdout: io.MultiReader(waitForTestSignal{ctx, release}, strings.NewReader(final)),
				Stderr: strings.NewReader(""), Wait: wait,
			}, nil
		},
		stop: func(context.Context) error { return nil },
	}
	cfg := DefaultConfig()
	cfg.RunnerID = "runner"
	cfg.Capacity = 2
	node := New(cfg, &executionTestClient{record: record}, store, process)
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
	wait := func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	process := &executionTestRuntime{
		record: record,
		start: func(*executor.Spec, *executor.Secrets) (*runtime.Execution, error) {
			return &runtime.Execution{Stdout: output, Stderr: strings.NewReader(""), Wait: wait}, nil
		},
		stop: func(ctx context.Context) error {
			record("stop")
			_, err := io.WriteString(writer, `{"schemaVersion":"1","executionId":"execution","seq":1,"type":"stopped","payload":{"result":{}}}`+"\n")
			_ = writer.Close()
			return err
		},
	}
	t.Cleanup(func() { _ = output.Close(); _ = writer.Close() })
	cfg := DefaultConfig()
	cfg.RunnerID = job.RunnerID
	node := New(cfg, &executionTestClient{record: record}, &executionTestStore{record: record}, process)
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
	if want := []string{"accepted", "secrets", "renew", "start", "stop", "destroy"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestStopFailureReturnsCanceledPublishError(t *testing.T) {
	execution := newExecution(context.Background(), &protocol.Job{MessageID: "execution"})
	execution.cancel()
	execution.handle = &runtime.Execution{
		Stdout: strings.NewReader(""),
		Stderr: strings.NewReader(""),
		Wait:   func(ctx context.Context) error { return ctx.Err() },
	}
	var calls []string
	record := func(call string) { calls = append(calls, call) }
	store := &executionTestStore{record: record}
	process := &executionTestRuntime{
		record: record,
		stop: func(context.Context) error {
			record("stop")
			return errors.New("executor stop failed")
		},
	}
	node := New(DefaultConfig(), nil, store, process)
	if err := node.consumeExecution(execution); !errors.Is(err, context.Canceled) {
		t.Fatalf("consumeExecution() error = %v, want context.Canceled", err)
	}
	if want := []string{"stop"}; !slices.Equal(calls, want) {
		t.Fatalf("calls = %v, want %v", calls, want)
	}
}

func TestStdoutPublishFailureDoesNotStopExecution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, writer := io.Pipe()
	defer output.Close()
	defer writer.Close()
	exited := make(chan error, 1)
	go func() {
		_, err := io.WriteString(writer, "first line\n")
		if err == nil {
			_, err = io.WriteString(writer, "remaining output\n")
		}
		_ = writer.Close()
		exited <- err
	}()

	execution := newExecution(ctx, &protocol.Job{MessageID: "execution"})
	defer execution.cancel()
	execution.handle = &runtime.Execution{
		Stdout: output,
		Stderr: strings.NewReader(""),
		Wait: func(ctx context.Context) error {
			select {
			case err := <-exited:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	record := func(string) {}
	store := &executionTestStore{record: record, failStdout: true}
	process := &executionTestRuntime{
		record: record,
		stop:   func(context.Context) error { return errors.New("unexpected executor stop") },
	}
	node := New(DefaultConfig(), nil, store, process)
	if err := node.consumeExecution(execution); err != nil {
		t.Fatal(err)
	}
}

type executionTestStore struct {
	Store
	jobs        []*protocol.Job
	record      func(string)
	failFailure bool
	failStdout  bool
	onAck       func(string)
	onStdout    func(string)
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

func (s *executionTestStore) PublishEvent(ctx context.Context, event *protocol.RunnerEvent) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.record(string(event.Type))
	if event.Type == protocol.EventTypeStdout && s.failStdout {
		return errors.New("stdout publication failed")
	}
	if event.Type == protocol.EventTypeStdout && s.onStdout != nil {
		data, ok := event.Payload["data"].(string)
		if !ok {
			return errors.New("missing executor stdout data")
		}
		s.onStdout(data)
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

func (c *executionTestClient) ClaimSecrets(context.Context, *protocol.Job) (*protocol.Secrets, error) {
	c.record("secrets")
	if c.rejectSecrets {
		return nil, errors.New("secret claim rejected")
	}
	return &protocol.Secrets{ProviderAPIKey: "test-key", CodexAuthJSON: "{}"}, nil
}

type executionTestRuntime struct {
	record func(string)
	start  func(*executor.Spec, *executor.Secrets) (*runtime.Execution, error)
	stop   func(context.Context) error
}

func (r *executionTestRuntime) Wait(ctx context.Context, handle *runtime.Execution) error {
	err := handle.Wait(ctx)
	if err != nil && errors.Is(err, context.Cause(ctx)) {
		if stopErr := r.Stop(context.WithoutCancel(ctx), handle); stopErr != nil {
			return errors.Join(stopErr, err)
		}
		return nil
	}
	return err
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
