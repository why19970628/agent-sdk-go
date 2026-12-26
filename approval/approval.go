// Package approval 定义人工确认（Human-in-the-loop）的审批策略与运行快照。
package approval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/why19970628/agent-sdk-go/schema"
)

// Decision 是策略对一次工具调用的判定。
type Decision string

const (
	DecisionAllow           Decision = "allow"
	DecisionRequireApproval Decision = "require_approval"
	DecisionDeny            Decision = "deny"
)

// Request 是审批策略的输入。身份与运行信息来自上下文，而非模型参数。
type Request struct {
	RunID     string
	SessionID string
	UserID    string
	CallID    string
	ToolName  string
	Arguments json.RawMessage
	Risk      string
	// SessionApproved 表示当前会话此前已对该工具选择过 always_allow。
	// 策略可据此放行，也可以忽略它执行更严格规则。
	SessionApproved bool
	// Metadata 来自 RunRequest 的业务自定义上下文（租户、角色、渠道等）。
	Metadata map[string]string
}

// Policy 决定工具调用是否允许执行、拒绝或需要人工确认。
// 具体业务规则（哪些工具、哪些角色需要审批）由业务实现注入。
type Policy interface {
	Decide(ctx context.Context, req Request) (Decision, error)
}

// PolicyFunc 适配函数为 Policy。
type PolicyFunc func(ctx context.Context, req Request) (Decision, error)

// Decide 实现 Policy。
func (f PolicyFunc) Decide(ctx context.Context, req Request) (Decision, error) {
	return f(ctx, req)
}

// DefaultPolicy 默认策略：高风险工具需要人工确认，会话已 always_allow 的除外；其余允许。
type DefaultPolicy struct{}

// Decide 实现 Policy。
func (p DefaultPolicy) Decide(_ context.Context, req Request) (Decision, error) {
	if req.Risk == "high" && !req.SessionApproved {
		return DecisionRequireApproval, nil
	}
	return DecisionAllow, nil
}

// Action 是人工确认后的处理动作。
type Action string

const (
	ActionAllow       Action = "allow"
	ActionReject      Action = "reject"
	ActionAlwaysAllow Action = "always_allow"
)

// ResumeDecision 是一次审批结果。
type ResumeDecision struct {
	CallID string `json:"call_id"`
	Action Action `json:"action"`
}

// ResumeRequest 是恢复一次挂起运行的输入。
type ResumeRequest struct {
	RunID     string           `json:"run_id"`
	UserID    string           `json:"user_id,omitempty"`
	SessionID string           `json:"session_id,omitempty"`
	Decisions []ResumeDecision `json:"decisions"`
}

// Target 描述一个等待人工确认的调用。
type Target struct {
	CallID    string          `json:"call_id"`
	ToolName  string          `json:"tool_name"`
	Arguments json.RawMessage `json:"arguments,omitempty"`
	Risk      string          `json:"risk,omitempty"`
}

// RunSnapshot 保存挂起运行继续执行所需的完整状态。
type RunSnapshot struct {
	RunID      string            `json:"run_id"`
	AppName    string            `json:"app_name,omitempty"`
	SessionID  string            `json:"session_id"`
	UserID     string            `json:"user_id"`
	Step       int               `json:"step"`
	HistoryLen int               `json:"history_len"`
	Messages   []schema.Message  `json:"messages"`
	Pending    []schema.ToolCall `json:"pending"`
	Targets    []Target          `json:"targets"`
	Metadata   map[string]string `json:"metadata,omitempty"`
	CreatedAt  time.Time         `json:"created_at"`
	ExpireAt   time.Time         `json:"expire_at"`
}

// SnapshotStore 保存/读取挂起运行的快照。业务可用 Redis 等实现。
type SnapshotStore interface {
	Save(ctx context.Context, snap *RunSnapshot, ttl time.Duration) error
	Load(ctx context.Context, runID string) (*RunSnapshot, error)
	Delete(ctx context.Context, runID string) error
}

var (
	// ErrSnapshotNotFound 表示快照不存在或已过期。
	ErrSnapshotNotFound = errors.New("approval: snapshot not found or expired")
	// ErrSnapshotMismatch 表示恢复请求的身份或会话与快照不匹配。
	ErrSnapshotMismatch = errors.New("approval: snapshot does not match user or session")
)

// MemorySnapshotStore 是内存版 SnapshotStore，适合测试与单进程运行。
type MemorySnapshotStore struct {
	mu    sync.Mutex
	items map[string]*snapshotEntry
}

type snapshotEntry struct {
	data     []byte
	expireAt time.Time
}

// NewMemorySnapshotStore 创建内存快照存储。
func NewMemorySnapshotStore() *MemorySnapshotStore {
	return &MemorySnapshotStore{items: make(map[string]*snapshotEntry)}
}

// Save 保存快照，使用 JSON 序列化隔离调用方引用。
func (s *MemorySnapshotStore) Save(_ context.Context, snap *RunSnapshot, ttl time.Duration) error {
	if snap == nil || snap.RunID == "" {
		return errors.New("approval: invalid snapshot")
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return fmt.Errorf("approval: 序列化快照失败: %w", err)
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items[snap.RunID] = &snapshotEntry{data: data, expireAt: time.Now().Add(ttl)}
	return nil
}

// Load 读取快照，过期或不存在返回 ErrSnapshotNotFound。
func (s *MemorySnapshotStore) Load(_ context.Context, runID string) (*RunSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.items[runID]
	if !ok {
		return nil, ErrSnapshotNotFound
	}
	if !entry.expireAt.IsZero() && time.Now().After(entry.expireAt) {
		delete(s.items, runID)
		return nil, ErrSnapshotNotFound
	}
	var snap RunSnapshot
	if err := json.Unmarshal(entry.data, &snap); err != nil {
		return nil, fmt.Errorf("approval: 解析快照失败: %w", err)
	}
	return &snap, nil
}

// Delete 删除快照。
func (s *MemorySnapshotStore) Delete(_ context.Context, runID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.items, runID)
	return nil
}
