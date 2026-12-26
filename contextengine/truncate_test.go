package contextengine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/schema"
)

func TestTruncateByMaxTokensOnly(t *testing.T) {
	engine := contextengine.NewEngine(contextengine.TruncatePolicy{MaxTokens: 30})
	history := make([]schema.Message, 0, 5)
	for i := 0; i < 5; i++ {
		history = append(history, schema.UserMessage(strings.Repeat("a", 100))) // 约 25 tokens/条
	}
	got, err := engine.Build(context.Background(), "", history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) == 0 || len(got) >= len(history) {
		t.Fatalf("expected truncation to fit token budget, got %d messages", len(got))
	}
	st := &contextengine.State{Messages: got, Counter: contextengine.HeuristicCounter{}}
	if st.MessageTokens() > 30 {
		t.Fatalf("message tokens = %d, want <= 30", st.MessageTokens())
	}
}

func TestTruncateByTokensKeepsRecent(t *testing.T) {
	engine := contextengine.NewEngine(contextengine.TruncatePolicy{MaxTokens: 30})
	history := []schema.Message{
		schema.UserMessage(strings.Repeat("a", 200)),
		schema.AssistantMessage(strings.Repeat("b", 200)),
		schema.UserMessage("recent"),
	}
	got, err := engine.Build(context.Background(), "", history, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Content != "recent" {
		t.Fatalf("unexpected messages: %+v", got)
	}
}
