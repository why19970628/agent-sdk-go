// Package event 定义 Agent 运行时输出的事件流模型。
package event

import (
	"time"

	"github.com/why19970628/agent-sdk-go/schema"
)

// Type 是事件类型，通常直接映射为 SSE 的 event 名。
type Type string

const (
	// TypeMessage 是持久化消息事件，仅写入 Session，不直接推送给流式消费端。
	TypeMessage Type = "message"

	TypeRunStarted       Type = "run.started"
	TypeMessageDelta     Type = "message.delta"
	TypeReasoningDelta   Type = "reasoning.delta"
	TypeToolStarted      Type = "tool.started"
	TypeToolFinished     Type = "tool.finished"
	TypeApprovalRequired Type = "approval.required"
	TypeRunSuspended     Type = "run.suspended"
	TypeRunResumed       Type = "run.resumed"
	TypeContextPolicy    Type = "context.policy"
	TypeRunCompleted     Type = "run.completed"
	TypeRunFailed        Type = "run.failed"
)

// Outcome 表示一次运行最终状态。
type Outcome string

const (
	OutcomeCompleted Outcome = "completed"
	OutcomeMaxSteps  Outcome = "max_steps"
	OutcomeCancelled Outcome = "cancelled"
	OutcomeFailed    Outcome = "failed"
)

// ApprovalPayload 描述一个等待人工确认的调用信息。
type ApprovalPayload struct {
	RunID     string `json:"run_id"`
	CallID    string `json:"call_id"`
	Tool      string `json:"tool"`
	Arguments string `json:"arguments,omitempty"`
	Risk      string `json:"risk,omitempty"`
}

// SuspendedPayload 是 run.suspended 事件负载。
type SuspendedPayload struct {
	RunID   string            `json:"run_id"`
	Reason  string            `json:"reason"`
	Targets []ApprovalPayload `json:"targets"`
}

// PolicyPayload 描述上下文策略执行状态。
type PolicyPayload struct {
	Policy  string `json:"policy"`
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
}

// RunResult 是 run.completed 事件携带的最终结果摘要。
type RunResult struct {
	RunID      string       `json:"run_id"`
	Answer     string       `json:"answer"`
	Steps      int          `json:"steps"`
	ToolCalls  int          `json:"tool_calls"`
	Outcome    Outcome      `json:"outcome"`
	Usage      schema.Usage `json:"usage"`
	DurationMS int64        `json:"duration_ms"`
}

// Event 是运行时统一事件结构。
type Event struct {
	Type         Type      `json:"type"`
	RunID        string    `json:"run_id,omitempty"`
	SessionID    string    `json:"session_id,omitempty"`
	InvocationID string    `json:"invocation_id,omitempty"`
	ParentID     string    `json:"parent_id,omitempty"`
	Author       string    `json:"author,omitempty"`
	Timestamp    time.Time `json:"timestamp"`

	Step       int                `json:"step,omitempty"`
	Message    *schema.Message    `json:"message,omitempty"`
	Content    string             `json:"content,omitempty"`
	Reasoning  string             `json:"reasoning,omitempty"`
	ToolCall   *schema.ToolCall   `json:"tool_call,omitempty"`
	ToolResult *schema.ToolResult `json:"tool_result,omitempty"`
	ToolCallID string             `json:"tool_call_id,omitempty"`
	ToolName   string             `json:"tool_name,omitempty"`
	Arguments  string             `json:"arguments,omitempty"`
	DurationMS int64              `json:"duration_ms,omitempty"`
	Error      string             `json:"error,omitempty"`
	Usage      *schema.Usage      `json:"usage,omitempty"`
	Approval   *ApprovalPayload   `json:"approval,omitempty"`
	Suspended  *SuspendedPayload  `json:"suspended,omitempty"`
	Policy     *PolicyPayload     `json:"policy,omitempty"`
	Result     *RunResult         `json:"result,omitempty"`
	Outcome    Outcome            `json:"outcome,omitempty"`
}

// New 创建带时间戳的事件。
func New(t Type) *Event {
	return &Event{Type: t, Timestamp: time.Now()}
}
