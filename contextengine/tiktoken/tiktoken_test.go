package tiktoken

import (
	"errors"
	"strings"
	"testing"

	"github.com/tiktoken-go/tokenizer"
	"github.com/why19970628/agent-sdk-go/contextengine"
	"github.com/why19970628/agent-sdk-go/schema"
)

type mockCodec struct {
	shouldFail bool
}

func (m *mockCodec) GetName() string { return "mock" }

func (m *mockCodec) Count(text string) (int, error) {
	if m.shouldFail {
		return 0, errors.New("mock count error")
	}
	return len(text), nil
}

func (m *mockCodec) Encode(text string) ([]uint, []string, error) {
	if m.shouldFail {
		return nil, nil, errors.New("mock encoding error")
	}
	tokens := make([]uint, len(text))
	for i := range tokens {
		tokens[i] = uint(text[i])
	}
	return tokens, nil, nil
}

func (m *mockCodec) Decode(tokens []uint) (string, error) {
	if m.shouldFail {
		return "", errors.New("mock decoding error")
	}
	var result []byte
	for _, token := range tokens {
		result = append(result, byte(token))
	}
	return string(result), nil
}

func newWithCodec(codec tokenizer.Codec) *Counter {
	return &Counter{encoding: codec}
}

func newCounter(t *testing.T, modelName string) *Counter {
	t.Helper()
	counter, err := New(modelName)
	if err != nil {
		t.Skip("tiktoken-go not available: ", err)
	}
	return counter
}

func TestNewAndModelFallback(t *testing.T) {
	c1 := newCounter(t, "gpt-4o")
	if got := c1.Count("Hello, world!"); got <= 0 {
		t.Fatalf("Count = %d, want > 0", got)
	}
	c2 := newCounter(t, "unknown-model-name-xyz")
	if got := c2.Count("alpha beta gamma"); got <= 0 {
		t.Fatalf("fallback Count = %d, want > 0", got)
	}
	if got := c1.Count(""); got != 0 {
		t.Fatalf("empty Count = %d, want 0", got)
	}
}

func TestCounterImplementsContextEngine(t *testing.T) {
	counter := newCounter(t, "gpt-4o")
	var counterIface contextengine.TokenCounter = counter
	msgs := []schema.Message{
		schema.SystemMessage("sys"),
		schema.UserMessage("Hello"),
		schema.AssistantMessage("World"),
	}
	if contextengine.CountMessages(msgs, counterIface) <= 0 {
		t.Fatal("CountMessages via tiktoken should be > 0")
	}
	if len(contextengine.TrimMessages(msgs, 1, counterIface)) == 0 {
		t.Fatal("TrimMessages should keep messages")
	}
}

func TestCountTokensFields(t *testing.T) {
	counter := newCounter(t, "gpt-4o")
	empty, err := counter.CountTokens(schema.Message{})
	if err != nil || empty != 0 {
		t.Fatalf("empty = %d, err = %v", empty, err)
	}

	msg := schema.Message{
		Role:             schema.RoleAssistant,
		Content:          "Main content",
		ReasoningContent: "Reasoning process",
		Name:             "assistant-name",
		ToolCallID:       "call_tool",
		ToolCalls: []schema.ToolCall{{
			ID:        "call_123",
			Name:      "get_weather",
			Arguments: `{"location":"Beijing"}`,
		}},
	}
	full, err := counter.CountTokens(msg)
	if err != nil {
		t.Fatal(err)
	}
	contentOnly, err := counter.CountTokens(schema.Message{Content: "Main content"})
	if err != nil {
		t.Fatal(err)
	}
	if full <= contentOnly {
		t.Fatalf("full = %d, contentOnly = %d, want full > contentOnly", full, contentOnly)
	}

	multi := msg
	multi.ToolCalls = append(multi.ToolCalls, schema.ToolCall{ID: "call_456", Name: "get_time", Arguments: `{}`})
	more, err := counter.CountTokens(multi)
	if err != nil {
		t.Fatal(err)
	}
	if more <= full {
		t.Fatalf("more = %d, full = %d, want more > full", more, full)
	}
}

func TestLongMessage(t *testing.T) {
	counter := newCounter(t, "gpt-4o")
	longText := strings.Repeat("This is a very long message that should result in a higher token count. ", 3)
	used, err := counter.CountTokens(schema.UserMessage(longText))
	if err != nil {
		t.Fatal(err)
	}
	if used <= 10 {
		t.Fatalf("used = %d, want > 10", used)
	}
}

func TestCountTokensRange(t *testing.T) {
	counter := newCounter(t, "gpt-4o")
	messages := []schema.Message{
		schema.UserMessage("Hello"),
		schema.UserMessage("World"),
		schema.UserMessage("Test"),
	}
	total, err := counter.CountTokensRange(messages, 0, 3)
	if err != nil || total <= 0 {
		t.Fatalf("range total = %d, err = %v", total, err)
	}
	subset, err := counter.CountTokensRange(messages, 1, 3)
	if err != nil || subset <= 0 || subset >= total {
		t.Fatalf("subset = %d, total = %d, err = %v", subset, total, err)
	}

	invalid := []struct{ start, end int }{{-1, 2}, {0, 5}, {2, 1}, {1, 1}}
	for _, tc := range invalid {
		if _, err := counter.CountTokensRange(messages, tc.start, tc.end); err == nil {
			t.Fatalf("range(%d,%d) expect error", tc.start, tc.end)
		}
	}
}

func TestCountTokensEncodingErrors(t *testing.T) {
	counter := newWithCodec(&mockCodec{shouldFail: true})
	cases := []struct {
		name string
		msg  schema.Message
		want string
	}{
		{"content", schema.Message{Content: "x"}, "encode content failed"},
		{"reasoning", schema.Message{ReasoningContent: "x"}, "encode reasoning failed"},
		{"name", schema.Message{Name: "x"}, "encode name failed"},
		{"tool_call_id", schema.Message{ToolCallID: "x"}, "encode tool call ID failed"},
		{"tool_call_id_field", schema.Message{ToolCalls: []schema.ToolCall{{ID: "x"}}}, "encode tool call failed"},
		{"tool_call_name", schema.Message{ToolCalls: []schema.ToolCall{{Name: "x"}}}, "encode tool call failed"},
		{"tool_call_args", schema.Message{ToolCalls: []schema.ToolCall{{Arguments: "{}"}}}, "encode tool call failed"},
	}
	for _, tc := range cases {
		if _, err := counter.CountTokens(tc.msg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want contains %q", tc.name, err, tc.want)
		}
	}
}

func TestCountFallsBackOnEncodingError(t *testing.T) {
	counter := newWithCodec(&mockCodec{shouldFail: true})
	text := "fallback text"
	if got, want := counter.Count(text), (contextengine.HeuristicCounter{}).Count(text); got != want {
		t.Fatalf("Count = %d, want heuristic %d", got, want)
	}
	var nilCounter *Counter
	if got := nilCounter.Count("x"); got != 0 {
		t.Fatalf("nil counter Count = %d, want 0", got)
	}
	if _, err := nilCounter.CountTokens(schema.UserMessage("x")); err == nil {
		t.Fatal("nil counter CountTokens expect error")
	}
}
