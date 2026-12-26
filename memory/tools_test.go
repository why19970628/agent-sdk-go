package memory_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/memory"
	"github.com/why19970628/agent-sdk-go/schema"
)

type invokableTool interface {
	Invoke(ctx context.Context, args json.RawMessage) (*schema.ToolResult, error)
}

func TestMemoryTools(t *testing.T) {
	svc := memory.NewMemoryService()
	tools := memory.NewTools(svc, "app")
	if len(tools) != 2 {
		t.Fatalf("tools = %d, want 2", len(tools))
	}
	byName := map[string]invokableTool{}
	for _, tl := range tools {
		byName[tl.Declaration().Name] = tl.(invokableTool)
	}
	save := byName["memory_save"]
	search := byName["memory_search"]

	ctx := agent.WithRunInfo(context.Background(), agent.RunInfo{AppName: "app", UserID: "u1"})
	if _, err := save.Invoke(ctx, json.RawMessage(`{"content":"车主偏好原厂配件","topics":["parts"]}`)); err != nil {
		t.Fatal(err)
	}
	res, err := search.Invoke(ctx, json.RawMessage(`{"query":"配件"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Content, "原厂配件") {
		t.Fatalf("search result = %q", res.Content)
	}

	// 另一个用户看不到该记忆。
	otherCtx := agent.WithRunInfo(context.Background(), agent.RunInfo{AppName: "app", UserID: "u2"})
	res, err = search.Invoke(otherCtx, json.RawMessage(`{"query":"配件"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(res.Content, "原厂配件") {
		t.Fatalf("memory leaked across users: %q", res.Content)
	}

	// 缺少身份上下文必须报错。
	if _, err := search.Invoke(context.Background(), json.RawMessage(`{"query":"x"}`)); err == nil {
		t.Fatal("expected error without run info in context")
	}
	if empty := memory.NewTools(nil, "app"); len(empty) != 0 {
		t.Fatalf("nil service should return no tools")
	}
}
