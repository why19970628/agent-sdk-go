package contextengine

import (
	"context"
	"fmt"
	"strings"

	"github.com/why19970628/agent-sdk-go/schema"
)

// TruncatePolicy 保留最近消息，丢弃更早的历史。
type TruncatePolicy struct {
	KeepLast  int
	MaxTokens int
}

// Name 实现 Policy。
func (p TruncatePolicy) Name() string { return "truncate" }

// ShouldApply 实现 Policy。
func (p TruncatePolicy) ShouldApply(_ context.Context, st *State) bool {
	if p.MaxTokens > 0 && st.MessageTokens() > p.MaxTokens {
		return true
	}
	return p.KeepLast > 0 && len(st.Messages) > p.KeepLast
}

// Apply 实现 Policy：从最老的消息开始裁剪，直到同时满足条数与 token 预算；
// 同时跳过裁剪后可能出现的孤立 tool 消息，避免破坏消息配对。
func (p TruncatePolicy) Apply(_ context.Context, st *State) error {
	msgs := st.Messages
	for len(msgs) > 0 {
		overCount := p.KeepLast > 0 && len(msgs) > p.KeepLast
		overTokens := p.MaxTokens > 0 && len(msgs) > 1 && st.tokensFor(msgs) > p.MaxTokens
		if !overCount && !overTokens {
			break
		}
		msgs = msgs[1:]
		for len(msgs) > 0 && msgs[0].Role == schema.RoleTool {
			msgs = msgs[1:]
		}
	}
	st.Messages = append([]schema.Message(nil), msgs...)
	return nil
}

// OffloadStore 保存超长内容并按 key 分页读取。
type OffloadStore interface {
	Save(ctx context.Context, content string) (key string, err error)
	Load(ctx context.Context, key string, offset, limit int) (string, error)
}

// OffloadPolicy 把超过阈值的工具结果卸载到外部存储，改为占位提示。
type OffloadPolicy struct {
	Store     OffloadStore
	Threshold int
}

// Name 实现 Policy。
func (p OffloadPolicy) Name() string { return "offload" }

func (p OffloadPolicy) threshold() int {
	if p.Threshold <= 0 {
		return 2000
	}
	return p.Threshold
}

// ShouldApply 实现 Policy。
func (p OffloadPolicy) ShouldApply(_ context.Context, st *State) bool {
	if p.Store == nil {
		return false
	}
	limit := p.threshold()
	for _, msg := range st.Messages {
		if msg.Role == schema.RoleTool && len(msg.Content) > limit {
			return true
		}
	}
	return false
}

// Apply 实现 Policy。
func (p OffloadPolicy) Apply(ctx context.Context, st *State) error {
	if p.Store == nil {
		return nil
	}
	limit := p.threshold()
	for i := range st.Messages {
		msg := &st.Messages[i]
		if msg.Role != schema.RoleTool || len(msg.Content) <= limit {
			continue
		}
		key, err := p.Store.Save(ctx, msg.Content)
		if err != nil {
			return err
		}
		msg.Content = fmt.Sprintf("[tool result offloaded] key=%s bytes=%d; 使用 load_storage 工具按 key 分页读取。", key, len(msg.Content))
	}
	return nil
}

// Summarizer 把较早的上下文压缩成摘要。
type Summarizer interface {
	Summarize(ctx context.Context, messages []schema.Message) (string, error)
}

// SummaryPolicy 用摘要替代较早的历史消息。
type SummaryPolicy struct {
	Summarizer Summarizer
	KeepLast   int
	MaxTokens  int
}

// Name 实现 Policy。
func (p SummaryPolicy) Name() string { return "summary" }

// ShouldApply 实现 Policy。
func (p SummaryPolicy) ShouldApply(_ context.Context, st *State) bool {
	if p.Summarizer == nil {
		return false
	}
	keep := p.KeepLast
	if keep <= 0 {
		keep = 4
	}
	if len(st.Messages) <= keep+1 {
		return false
	}
	if p.MaxTokens > 0 {
		return st.MessageTokens() > p.MaxTokens
	}
	return true
}

// Apply 实现 Policy。
func (p SummaryPolicy) Apply(ctx context.Context, st *State) error {
	if p.Summarizer == nil {
		return nil
	}
	keep := p.KeepLast
	if keep <= 0 {
		keep = 4
	}
	if len(st.Messages) <= keep+1 {
		return nil
	}
	old := st.Messages[:len(st.Messages)-keep]
	summary, err := p.Summarizer.Summarize(ctx, old)
	if err != nil {
		return err
	}
	summary = strings.TrimSpace(summary)
	if summary != "" {
		if st.Summary != "" {
			st.Summary += "\n" + summary
		} else {
			st.Summary = summary
		}
	}
	msgs := st.Messages[len(st.Messages)-keep:]
	for len(msgs) > 0 && msgs[0].Role == schema.RoleTool {
		msgs = msgs[1:]
	}
	st.Messages = append([]schema.Message(nil), msgs...)
	return nil
}
