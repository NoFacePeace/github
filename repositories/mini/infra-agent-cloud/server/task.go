package server

import (
	"context"
	"crypto/rand"
	"errors"
	"time"
)

type Task struct {
	ID             string
	AgentID        string
	AgentVersionID string
}

// InvokeTaskInput 定义任务执行输入，TaskID 为空时创建任务，否则继续已有任务。
type InvokeTaskInput struct {
	AgentID string
	TaskID  string
	Prompt  string
}

func (s *service) InvokeTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	if input.TaskID != "" {
		return s.resumeTask(ctx, input)
	}
	return s.createTask(ctx, input)
}

func (s *service) createTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	agent, err := s.store.GetAgent(ctx, input.AgentID)
	if err != nil {
		return nil, err
	}
	if agent.PublishedVersionID == "" {
		return nil, errors.New("agent has no published version")
	}
	version, err := s.store.GetVersion(ctx, agent.PublishedVersionID)
	if err != nil {
		return nil, err
	}
	if version.AgentID != agent.ID || version.Status != AgentVersionStatusSaved {
		return nil, errors.New("invalid published agent version")
	}

	task := &Task{
		ID:             rand.Text(),
		AgentID:        agent.ID,
		AgentVersionID: version.ID,
	}
	if err := s.store.CreateTask(ctx, task); err != nil {
		return nil, err
	}

	session := &Session{
		ID:        rand.Text(),
		TaskID:    task.ID,
		Prompt:    input.Prompt,
		Status:    SessionStatusRunning,
		CreatedAt: time.Now(),
	}
	if err := s.store.CreateSession(ctx, session); err != nil {
		return nil, err
	}

	if err := s.runSession(ctx, task, session, version); err != nil {
		return nil, err
	}
	return task, nil
}

func (s *service) resumeTask(ctx context.Context, input InvokeTaskInput) (*Task, error) {
	task, err := s.store.GetTask(ctx, input.TaskID)
	if err != nil {
		return nil, err
	}
	lastSession, err := s.store.GetLastSession(ctx, task.ID)
	if err != nil {
		return nil, err
	}
	if lastSession != nil && lastSession.Status == SessionStatusRunning {
		return nil, errors.New("task already has an active session")
	}
	// 继续任务始终沿用 Task 绑定的版本，不读取 Agent 当前发布版本或草稿。
	version, err := s.store.GetVersion(ctx, task.AgentVersionID)
	if err != nil {
		return nil, err
	}
	session := &Session{
		ID:        rand.Text(),
		TaskID:    task.ID,
		Prompt:    input.Prompt,
		Status:    SessionStatusRunning,
		CreatedAt: time.Now(),
	}
	if lastSession != nil {
		session.RunnerID = lastSession.RunnerID
		session.ExecutorSessionID = lastSession.ExecutorSessionID
	}
	// CreateSession 的存储实现须通过活跃会话唯一约束保证并发安全。
	if err := s.store.CreateSession(ctx, session); err != nil {
		return nil, err
	}
	if err := s.runSession(ctx, task, session, version); err != nil {
		return nil, err
	}
	return task, nil
}
