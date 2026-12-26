package runner_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/planner"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

func TestMaxStepsFinalization(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("c1", "echo", `{"text":"x"}`),
		answerStep("summary answer"),
	)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(echoTool(&calls)))
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithConfig(runner.Config{
			AppName:                 "app",
			MaxSteps:                1,
			FinalizationInstruction: "请直接总结已有信息，不要调用工具。",
		}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	completed := findEvent(events, event.TypeRunCompleted)
	if completed == nil || completed.Outcome != event.OutcomeMaxSteps {
		t.Fatalf("expected max_steps completion, got %+v (%v)", completed, eventTypes(events))
	}
	if completed.Result.Answer != "summary answer" {
		t.Fatalf("answer = %q, want summary answer", completed.Result.Answer)
	}
	if completed.Result.Steps != 1 {
		t.Fatalf("steps = %d, want 1", completed.Result.Steps)
	}
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if len(reqs[1].Tools) != 0 {
		t.Fatalf("finalization request should not carry tools: %+v", reqs[1].Tools)
	}
	foundInstruction := false
	for _, msg := range reqs[1].Messages {
		if msg.Role == schema.RoleSystem && strings.Contains(msg.Content, "请直接总结") {
			foundInstruction = true
		}
	}
	if !foundInstruction {
		t.Fatalf("finalization instruction not found in system prompt: %+v", reqs[1].Messages)
	}
}

func TestToolArgumentRepair(t *testing.T) {
	cases := []struct {
		name string
		args string
	}{
		{name: "code fence", args: "```json\n{\"text\":\"fixed\"}\n```"},
		{name: "prose around json", args: "参数如下：{\"text\":\"fixed\"} 请执行"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var gotText string
			ts := tool.NewFuncTool("echo", "echo", []schema.ParamSpec{{Name: "text", Type: "string", Required: true}},
				func(_ context.Context, args json.RawMessage) (string, error) {
					var in struct {
						Text string `json:"text"`
					}
					if err := json.Unmarshal(args, &in); err != nil {
						return "", err
					}
					gotText = in.Text
					return "echo:" + in.Text, nil
				})
			mock := modelmock.New(
				toolCallStep("c1", "echo", tc.args),
				answerStep("done"),
			)
			ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(ts))
			r, err := runner.New(runner.WithAgent(ag), runner.WithConfig(runner.Config{AppName: "app"}))
			if err != nil {
				t.Fatal(err)
			}
			ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
			if err != nil {
				t.Fatal(err)
			}
			events := collect(t, ch)
			if findEvent(events, event.TypeRunCompleted) == nil {
				t.Fatalf("run not completed: %v", eventTypes(events))
			}
			if gotText != "fixed" {
				t.Fatalf("tool received text = %q, want fixed", gotText)
			}
		})
	}
}

func TestPlannerIntegration(t *testing.T) {
	ctx := context.Background()
	mock := modelmock.New(answerStep("RAW:clean"))
	ag := agent.NewLLMAgent("a", agent.WithModel(mock))
	pl := &planner.FuncPlanner{
		Build: func(_ context.Context, _ *model.Request) string { return "PLAN-INSTRUCTION" },
		Process: func(_ context.Context, resp *model.Response) *model.Response {
			resp.Message.Content = strings.TrimPrefix(resp.Message.Content, "RAW:")
			return resp
		},
	}
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithPlanner(pl),
		runner.WithConfig(runner.Config{AppName: "app"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	completed := findEvent(events, event.TypeRunCompleted)
	if completed == nil || completed.Result.Answer != "clean" {
		t.Fatalf("unexpected completion: %+v", completed)
	}
	reqs := mock.Requests()
	if len(reqs) != 1 || len(reqs[0].Messages) == 0 {
		t.Fatalf("unexpected requests: %+v", reqs)
	}
	if !strings.Contains(reqs[0].Messages[0].Content, "PLAN-INSTRUCTION") {
		t.Fatalf("planning instruction not injected: %+v", reqs[0].Messages[0])
	}
}

type testPlugin struct {
	beforeCalled bool
	closed       bool
	registered   bool
}

func (p *testPlugin) Name() string { return "test-plugin" }

func (p *testPlugin) Register(r *plugin.Registry) {
	p.registered = true
	r.BeforeRun(func(_ context.Context, _ *plugin.RunInfo) error {
		p.beforeCalled = true
		return nil
	})
}

func (p *testPlugin) Close(_ context.Context) error {
	p.closed = true
	return nil
}

type staticToolSet struct {
	tools []tool.Tool
}

func (s staticToolSet) Name() string { return "static" }
func (s staticToolSet) Tools(_ context.Context) ([]tool.Tool, error) {
	return s.tools, nil
}

func TestPluginAndToolSet(t *testing.T) {
	ctx := context.Background()
	extraCalls := 0
	extra := tool.NewFuncTool("extra", "extra tool", nil, func(_ context.Context, _ json.RawMessage) (string, error) {
		extraCalls++
		return "extra-ok", nil
	})
	mock := modelmock.New(
		toolCallStep("c1", "extra", `{}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock))
	p := &testPlugin{}
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithPlugin(p),
		runner.WithToolSets(staticToolSet{tools: []tool.Tool{extra}}),
		runner.WithConfig(runner.Config{AppName: "app"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if !p.registered {
		t.Fatal("plugin not registered")
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	if !p.beforeCalled {
		t.Fatal("plugin BeforeRun hook not called")
	}
	if extraCalls != 1 {
		t.Fatalf("extra tool calls = %d, want 1", extraCalls)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !p.closed {
		t.Fatal("plugin Close not called")
	}
}
