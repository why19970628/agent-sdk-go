package contextengine_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestTruncatePolicy(t *testing.T) {
	engine := contextengine.NewEngine(contextengine.TruncatePolicy{KeepLast: 2})
	history := []schema.Message{
		schema.UserMessage("u1"),
		schema.AssistantMessage("a1"),
		schema.Message{Role: schema.RoleTool, Content: "t1", ToolCallID: "c1"},
		schema.UserMessage("u2"),
		schema.AssistantMessage("a2"),
	}
	got, err := engine.Build(context.Background(), "sys", history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 {
		t.Fatalf("messages = %d, want 3 (system + last 2): %+v", len(got), got)
	}
	if got[0].Role != schema.RoleSystem || got[1].Content != "u2" || got[2].Content != "a2" {
		t.Fatalf("unexpected messages: %+v", got)
	}
}

func TestTruncateDropsLeadingTool(t *testing.T) {
	engine := contextengine.NewEngine(contextengine.TruncatePolicy{KeepLast: 2})
	history := []schema.Message{
		schema.UserMessage("u1"),
		schema.AssistantMessage("a1"),
		schema.Message{Role: schema.RoleTool, Content: "t1", ToolCallID: "c1"},
		schema.AssistantMessage("a2"),
	}
	got, err := engine.Build(context.Background(), "", history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Content != "a2" {
		t.Fatalf("unexpected messages: %+v", got)
	}
}

func TestOffloadPolicyAndLoadTool(t *testing.T) {
	store := contextengine.NewMemoryOffloadStore()
	engine := contextengine.NewEngine(contextengine.OffloadPolicy{Store: store, Threshold: 10})
	long := strings.Repeat("a", 50)
	history := []schema.Message{
		schema.UserMessage("u1"),
		schema.Message{Role: schema.RoleTool, Content: long, ToolCallID: "c1"},
	}
	events := make([]contextengine.PolicyEvent, 0)
	got, err := engine.Build(context.Background(), "", history, func(pe contextengine.PolicyEvent) {
		events = append(events, pe)
	})
	if err != nil {
		t.Fatal(err)
	}
	toolMsg := got[len(got)-1]
	if !strings.Contains(toolMsg.Content, "[tool result offloaded]") {
		t.Fatalf("tool message not offloaded: %q", toolMsg.Content)
	}
	if len(events) != 2 || events[0].Name != "offload" || !events[0].Running || events[1].Running {
		t.Fatalf("unexpected policy events: %+v", events)
	}
	// 通过 load_storage 工具能读回原内容。
	loadTool := contextengine.NewLoadStorageTool(store)
	key := extractKey(t, toolMsg.Content)
	res, err := loadTool.(interface {
		Invoke(context.Context, json.RawMessage) (*schema.ToolResult, error)
	}).Invoke(context.Background(), json.RawMessage(`{"key":"`+key+`","offset":0,"limit":100}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.Content != long {
		t.Fatalf("loaded content = %q, want original", res.Content)
	}
}

func extractKey(t *testing.T, placeholder string) string {
	t.Helper()
	const prefix = "key="
	idx := strings.Index(placeholder, prefix)
	if idx < 0 {
		t.Fatalf("no key in placeholder: %s", placeholder)
	}
	rest := placeholder[idx+len(prefix):]
	end := strings.IndexAny(rest, " ;")
	if end < 0 {
		end = len(rest)
	}
	return rest[:end]
}

type stubSummarizer struct {
	got []schema.Message
}

func (s *stubSummarizer) Summarize(_ context.Context, msgs []schema.Message) (string, error) {
	s.got = append(s.got, msgs...)
	return "summary-text", nil
}

func TestSummaryPolicy(t *testing.T) {
	summarizer := &stubSummarizer{}
	engine := contextengine.NewEngine(contextengine.SummaryPolicy{
		Summarizer: summarizer,
		KeepLast:   2,
	})
	history := []schema.Message{
		schema.UserMessage("u1"),
		schema.AssistantMessage("a1"),
		schema.UserMessage("u2"),
		schema.AssistantMessage("a2"),
	}
	got, err := engine.Build(context.Background(), "sys", history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(summarizer.got) != 2 {
		t.Fatalf("summarized %d messages, want 2", len(summarizer.got))
	}
	if len(got) != 4 {
		t.Fatalf("messages = %d, want 4 (system, summary, last 2): %+v", len(got), got)
	}
	if got[0].Content != "sys" || !strings.Contains(got[1].Content, "summary-text") {
		t.Fatalf("unexpected system/summary messages: %+v", got[:2])
	}
}

func TestHeuristicCounter(t *testing.T) {
	c := contextengine.HeuristicCounter{}
	if c.Count("") != 0 {
		t.Fatalf("empty count = %d", c.Count(""))
	}
	if c.Count("故障码") != 3 {
		t.Fatalf("cjk count = %d, want 3", c.Count("故障码"))
	}
	if c.Count("abcdefgh") != 2 {
		t.Fatalf("ascii count = %d, want 2", c.Count("abcdefgh"))
	}
}
