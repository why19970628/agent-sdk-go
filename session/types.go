// Package session 定义会话模型与会话服务接口。
package session

import (
	"encoding/json"
	"time"

	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/schema"
)

// Key 唯一标识一个会话。
type Key struct {
	AppName   string
	UserID    string
	SessionID string
}

// Session 保存会话状态、消息事件与摘要。
type Session struct {
	ID        string                     `json:"id"`
	AppName   string                     `json:"app_name"`
	UserID    string                     `json:"user_id"`
	State     map[string]json.RawMessage `json:"state,omitempty"`
	Events    []*event.Event             `json:"events,omitempty"`
	Summaries map[string]string          `json:"summaries,omitempty"`
	CreatedAt time.Time                  `json:"created_at"`
	UpdatedAt time.Time                  `json:"updated_at"`
}

// New 创建会话。
func New(key Key) *Session {
	now := time.Now()
	return &Session{
		ID:        key.SessionID,
		AppName:   key.AppName,
		UserID:    key.UserID,
		State:     make(map[string]json.RawMessage),
		Summaries: make(map[string]string),
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// Clone 深拷贝会话，避免调用方与存储共享引用。
func (s *Session) Clone() *Session {
	if s == nil {
		return nil
	}
	data, err := json.Marshal(s)
	if err != nil {
		cp := *s
		return &cp
	}
	var out Session
	if err := json.Unmarshal(data, &out); err != nil {
		cp := *s
		return &cp
	}
	if out.State == nil {
		out.State = make(map[string]json.RawMessage)
	}
	if out.Summaries == nil {
		out.Summaries = make(map[string]string)
	}
	return &out
}

// GetState 读取会话状态。
func (s *Session) GetState(key string, v any) bool {
	if s == nil || s.State == nil {
		return false
	}
	raw, ok := s.State[key]
	if !ok || len(raw) == 0 {
		return false
	}
	return json.Unmarshal(raw, v) == nil
}

// SetState 写入会话状态。
func (s *Session) SetState(key string, v any) error {
	if s.State == nil {
		s.State = make(map[string]json.RawMessage)
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.State[key] = data
	return nil
}

// Messages 按顺序返回已持久化的对话消息。
func (s *Session) Messages() []schema.Message {
	if s == nil {
		return nil
	}
	out := make([]schema.Message, 0)
	for _, ev := range s.Events {
		if ev == nil || ev.Type != event.TypeMessage || ev.Message == nil {
			continue
		}
		msg := *ev.Message
		if len(msg.ToolCalls) > 0 {
			msg.ToolCalls = append([]schema.ToolCall(nil), msg.ToolCalls...)
		}
		out = append(out, msg)
	}
	return out
}
