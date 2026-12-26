package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/approval"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/plugin"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/tool"
)

func TestRunInfoContextAndGenerationConfig(t *testing.T) {
	ctx := context.Background()
	var gotInfo agent.RunInfo
	mock := modelmock.New(
		toolCallStep("call-1", "inspect", `{}`),
		answerStep("ok"),
	)
	inspect := tool.NewFuncTool("inspect", "inspect context", nil, func(ctx context.Context, _ json.RawMessage) (string, error) {
		info, ok := agent.RunInfoFromContext(ctx)
		if !ok {
			return "", errors.New("missing run info in context")
		}
		gotInfo = info
		return "seen", nil
	})
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithInstruction("sys"),
		agent.WithTools(inspect),
		agent.WithModelName("m1"),
		agent.WithTemperature(0.3),
		agent.WithMaxTokens(256),
	)
	r, err := runner.New(runner.WithAgent(ag), runner.WithConfig(runner.Config{AppName: "app"}))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "run-info", SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	if gotInfo.RunID != "run-info" || gotInfo.AppName != "app" || gotInfo.SessionID != "s1" ||
		gotInfo.UserID != "u1" || gotInfo.ToolCallID != "call-1" {
		t.Fatalf("unexpected run info: %+v", gotInfo)
	}
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if reqs[0].Model != "m1" || reqs[0].Temperature == nil || *reqs[0].Temperature != 0.3 ||
		reqs[0].MaxTokens == nil || *reqs[0].MaxTokens != 256 {
		t.Fatalf("generation config not propagated: %+v", reqs[0])
	}
}

func TestResumeExpiredSnapshot(t *testing.T) {
	ctx := context.Background()
	store := approval.NewMemorySnapshotStore()
	snap := &approval.RunSnapshot{
		RunID:     "r-expired",
		AppName:   "app",
		SessionID: "s1",
		UserID:    "u1",
		Pending:   []schema.ToolCall{{ID: "c1", Name: "echo"}},
		Targets:   []approval.Target{{CallID: "c1", ToolName: "echo"}},
		ExpireAt:  time.Now().Add(-time.Minute),
	}
	if err := store.Save(ctx, snap, time.Hour); err != nil {
		t.Fatal(err)
	}
	ag := agent.NewLLMAgent("a", agent.WithModel(modelmock.New()))
	r, err := runner.New(runner.WithAgent(ag), runner.WithSnapshotStore(store), runner.WithConfig(runner.Config{AppName: "app"}))
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "r-expired",
		Decisions: []approval.ResumeDecision{{CallID: "c1", Action: approval.ActionAllow}},
	})
	if !errors.Is(err, approval.ErrSnapshotNotFound) {
		t.Fatalf("want ErrSnapshotNotFound, got %v", err)
	}
	if _, err := store.Load(ctx, "r-expired"); !errors.Is(err, approval.ErrSnapshotNotFound) {
		t.Fatalf("expired snapshot should be deleted, got %v", err)
	}
}

func TestDiscardSuspendedRun(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(toolCallStep("c1", "write", `{}`), answerStep("never"))
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(writeTool(&calls)))
	r, err := runner.New(runner.WithAgent(ag), runner.WithConfig(runner.Config{AppName: "app"}))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "r-discard", SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	if err := r.Discard(ctx, "r-discard"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resume(ctx, approval.ResumeRequest{
		RunID:     "r-discard",
		Decisions: []approval.ResumeDecision{{CallID: "c1", Action: approval.ActionAllow}},
	}); !errors.Is(err, approval.ErrSnapshotNotFound) {
		t.Fatalf("want ErrSnapshotNotFound after discard, got %v", err)
	}
}

func TestResumeSessionChanged(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(toolCallStep("c1", "write", `{}`), answerStep("done"))
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(writeTool(&calls)))
	sessions := session.NewMemoryService()
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithSessionService(sessions),
		runner.WithConfig(runner.Config{AppName: "app"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "r-changed", SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)

	msg := schema.UserMessage("concurrent message")
	if err := sessions.Append(ctx, session.Key{AppName: "app", UserID: "u1", SessionID: "s1"},
		&event.Event{Type: event.TypeMessage, Message: &msg}); err != nil {
		t.Fatal(err)
	}
	_, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "r-changed",
		Decisions: []approval.ResumeDecision{{CallID: "c1", Action: approval.ActionAllow}},
	})
	if !errors.Is(err, runner.ErrSessionChanged) {
		t.Fatalf("want ErrSessionChanged, got %v", err)
	}
}

func TestToolArgsTooLarge(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("c1", "echo", `{"text":"0123456789"}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(echoTool(&calls)))
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithConfig(runner.Config{AppName: "app", MaxToolArgsBytes: 8}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if calls != 0 {
		t.Fatalf("tool should not execute with oversized args, calls=%d", calls)
	}
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	reqs := mock.Requests()
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if last.Role != schema.RoleTool || !strings.Contains(last.Content, "参数过长") {
		t.Fatalf("expected oversized args tool message, got %+v", last)
	}
}

func TestPolicyCanOverrideSessionApproved(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("c1", "write", `{}`),
		answerStep("done1"),
		toolCallStep("c2", "write", `{}`),
		answerStep("done2"),
	)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(writeTool(&calls)))
	var sawSessionApproved bool
	policy := approval.PolicyFunc(func(_ context.Context, req approval.Request) (approval.Decision, error) {
		if req.SessionApproved {
			sawSessionApproved = true
			return approval.DecisionDeny, nil
		}
		return approval.DecisionRequireApproval, nil
	})
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithApprovalPolicy(policy),
		runner.WithConfig(runner.Config{AppName: "app"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "r-p1", SessionID: "s1", UserID: "u1", Query: "1"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	ch, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "r-p1",
		Decisions: []approval.ResumeDecision{{CallID: "c1", Action: approval.ActionAlwaysAllow}},
	})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	if calls != 1 {
		t.Fatalf("first run calls = %d, want 1", calls)
	}

	ch, err = r.Run(ctx, runner.RunRequest{RunID: "r-p2", SessionID: "s1", UserID: "u1", Query: "2"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if calls != 1 {
		t.Fatalf("policy should be able to deny after always_allow, calls=%d", calls)
	}
	if !sawSessionApproved {
		t.Fatal("policy did not receive SessionApproved=true")
	}
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
}

func TestHooksModifyArgsAndOverrideResult(t *testing.T) {
	ctx := context.Background()
	var gotText string
	mock := modelmock.New(
		toolCallStep("c1", "echo", `{"text":"orig"}`),
		answerStep("done"),
	)
	echo := tool.NewFuncTool("echo", "echo", []schema.ParamSpec{{Name: "text", Type: "string", Required: true}},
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
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(echo))
	hooks := plugin.Hooks{
		BeforeTool: func(_ context.Context, _ *plugin.ToolInfo) (*plugin.BeforeToolResult, error) {
			return &plugin.BeforeToolResult{ModifiedArguments: `{"text":"modified"}`}, nil
		},
		AfterTool: func(_ context.Context, _ *plugin.ToolInfo, _ *schema.ToolResult, _ error) (*plugin.AfterToolResult, error) {
			return &plugin.AfterToolResult{OverrideResult: &schema.ToolResult{Content: "overridden"}}, nil
		},
	}
	sessions := session.NewMemoryService()
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithHooks(hooks),
		runner.WithSessionService(sessions),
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
	if gotText != "modified" {
		t.Fatalf("tool args not modified, got %q", gotText)
	}
	finished := findEvent(events, event.TypeToolFinished)
	if finished == nil || finished.ToolResult.Content != "overridden" {
		t.Fatalf("unexpected tool.finished: %+v", finished)
	}
	sess, _ := sessions.Get(ctx, session.Key{AppName: "app", UserID: "u1", SessionID: "s1"})
	msgs := sess.Messages()
	if len(msgs) != 4 || msgs[2].Content != "overridden" {
		t.Fatalf("unexpected session messages: %+v", msgs)
	}
}

func TestHooksCustomResultSkipsTool(t *testing.T) {
	ctx := context.Background()
	executed := 0
	mock := modelmock.New(
		toolCallStep("c1", "danger", `{}`),
		answerStep("done"),
	)
	danger := tool.NewFuncTool("danger", "danger tool", nil, func(_ context.Context, _ json.RawMessage) (string, error) {
		executed++
		return "executed", nil
	}).WithRisk(tool.RiskHigh)
	ag := agent.NewLLMAgent("a", agent.WithModel(mock), agent.WithTools(danger))
	hooks := plugin.Hooks{
		BeforeTool: func(_ context.Context, info *plugin.ToolInfo) (*plugin.BeforeToolResult, error) {
			if info.Call.Name == "danger" {
				return &plugin.BeforeToolResult{CustomResult: &schema.ToolResult{Content: "blocked by hook", IsError: true}}, nil
			}
			return nil, nil
		},
	}
	r, err := runner.New(runner.WithAgent(ag), runner.WithHooks(hooks), runner.WithConfig(runner.Config{AppName: "app"}))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if executed != 0 {
		t.Fatalf("tool should be skipped, executed=%d", executed)
	}
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	reqs := mock.Requests()
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if last.Role != schema.RoleTool || last.Content != "blocked by hook" {
		t.Fatalf("unexpected tool message: %+v", last)
	}
}

func TestCloseWaitsForActiveRuns(t *testing.T) {
	ctx := context.Background()
	mock := modelmock.New(modelmock.Step{WaitForCtx: true})
	ag := agent.NewLLMAgent("a", agent.WithModel(mock))
	r, err := runner.New(runner.WithAgent(ag), runner.WithConfig(runner.Config{AppName: "app"}))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "r-close", SessionID: "s1", UserID: "u1", Query: "slow"})
	if err != nil {
		t.Fatal(err)
	}
	if ev, ok := <-ch; !ok || ev.Type != event.TypeRunStarted {
		t.Fatalf("unexpected first event: %+v", ev)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	failed := findEvent(events, event.TypeRunFailed)
	if failed == nil || failed.Outcome != event.OutcomeCancelled {
		t.Fatalf("expected cancelled failure, got %+v (%v)", failed, eventTypes(events))
	}
}
