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
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/tool"
)

func collect(t *testing.T, ch <-chan *event.Event) []*event.Event {
	t.Helper()
	var events []*event.Event
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ev, ok := <-ch:
			if !ok {
				return events
			}
			events = append(events, ev)
		case <-deadline:
			t.Fatalf("timeout waiting for events, got %d events", len(events))
		}
	}
}

func findEvent(events []*event.Event, typ event.Type) *event.Event {
	for _, ev := range events {
		if ev.Type == typ {
			return ev
		}
	}
	return nil
}

func hasEvent(events []*event.Event, typ event.Type) bool {
	return findEvent(events, typ) != nil
}

func echoTool(calls *int) tool.Tool {
	return tool.NewFuncTool(
		"echo",
		"echo text",
		[]schema.ParamSpec{{Name: "text", Type: "string", Required: true}},
		func(_ context.Context, args json.RawMessage) (string, error) {
			*calls++
			var in struct {
				Text string `json:"text"`
			}
			if err := json.Unmarshal(args, &in); err != nil {
				return "", err
			}
			return "echo:" + in.Text, nil
		},
	)
}

func writeTool(calls *int) tool.Tool {
	return tool.NewFuncTool(
		"write",
		"write file",
		[]schema.ParamSpec{{Name: "path", Type: "string", Required: true}},
		func(_ context.Context, _ json.RawMessage) (string, error) {
			*calls++
			return "written", nil
		},
	).WithRisk(tool.RiskHigh)
}

func toolCallStep(id, name, args string) modelmock.Step {
	return modelmock.Step{Response: model.Response{
		Message: schema.Message{
			Role:      schema.RoleAssistant,
			ToolCalls: []schema.ToolCall{{ID: id, Name: name, Arguments: args}},
		},
		FinishReason: "tool_calls",
	}}
}

func answerStep(content string) modelmock.Step {
	return modelmock.Step{Response: model.Response{
		Message:      schema.Message{Role: schema.RoleAssistant, Content: content},
		FinishReason: "stop",
	}}
}

func TestRunToolLoop(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("call-1", "echo", `{"text":"hi"}`),
		answerStep("final answer"),
	)
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithInstruction("you are a test agent"),
		agent.WithTools(echoTool(&calls)),
	)
	sessions := session.NewMemoryService()
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-test"}),
		runner.WithAgent(ag),
		runner.WithSessionService(sessions),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if calls != 1 {
		t.Fatalf("tool calls = %d, want 1", calls)
	}
	for _, typ := range []event.Type{event.TypeRunStarted, event.TypeToolStarted, event.TypeToolFinished, event.TypeRunCompleted} {
		if !hasEvent(events, typ) {
			t.Fatalf("missing event %s, got %v", typ, eventTypes(events))
		}
	}
	completed := findEvent(events, event.TypeRunCompleted)
	if completed.Result == nil || completed.Result.Answer != "final answer" {
		t.Fatalf("unexpected result: %+v", completed.Result)
	}
	if completed.Result.Steps != 2 || completed.Result.ToolCalls != 1 {
		t.Fatalf("steps=%d toolCalls=%d, want 2/1", completed.Result.Steps, completed.Result.ToolCalls)
	}
	if len(mock.Requests()) != 2 {
		t.Fatalf("model requests = %d, want 2", len(mock.Requests()))
	}
	if len(mock.Requests()[0].Messages) < 2 || mock.Requests()[0].Messages[0].Role != schema.RoleSystem {
		t.Fatalf("expected system prompt first, got %+v", mock.Requests()[0].Messages)
	}

	sess, err := sessions.Get(ctx, session.Key{AppName: "app-test", UserID: "u1", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	msgs := sess.Messages()
	if len(msgs) != 4 {
		t.Fatalf("session messages = %d, want 4: %+v", len(msgs), msgs)
	}
	wantRoles := []schema.Role{schema.RoleUser, schema.RoleAssistant, schema.RoleTool, schema.RoleAssistant}
	for i, want := range wantRoles {
		if msgs[i].Role != want {
			t.Fatalf("message[%d] role = %s, want %s", i, msgs[i].Role, want)
		}
	}
	if msgs[2].Content != "echo:hi" {
		t.Fatalf("tool message = %q, want echo:hi", msgs[2].Content)
	}
}

func TestApprovalSuspendResumeAllow(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("call-1", "write", `{"path":"a.txt"}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithTools(writeTool(&calls)),
	)
	store := approval.NewMemorySnapshotStore()
	sessions := session.NewMemoryService()
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-test"}),
		runner.WithAgent(ag),
		runner.WithSessionService(sessions),
		runner.WithSnapshotStore(store),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "run-approve", SessionID: "s1", UserID: "u1", Query: "please write"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if !hasEvent(events, event.TypeApprovalRequired) || !hasEvent(events, event.TypeRunSuspended) {
		t.Fatalf("expected suspend events, got %v", eventTypes(events))
	}
	if hasEvent(events, event.TypeRunCompleted) {
		t.Fatal("should not complete before approval")
	}
	if calls != 0 {
		t.Fatalf("tool called %d times before approval", calls)
	}
	snap, err := store.Load(ctx, "run-approve")
	if err != nil {
		t.Fatalf("snapshot not saved: %v", err)
	}
	if len(snap.Pending) != 1 || len(snap.Targets) != 1 || snap.Targets[0].CallID != "call-1" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	sess, err := sessions.Get(ctx, session.Key{AppName: "app-test", UserID: "u1", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Messages()) != 0 {
		t.Fatalf("suspended run should not commit messages, got %d", len(sess.Messages()))
	}

	// 身份不匹配应被拒绝。
	if _, err := r.Resume(ctx, approval.ResumeRequest{
		RunID:     "run-approve",
		UserID:    "other",
		Decisions: []approval.ResumeDecision{{CallID: "call-1", Action: approval.ActionAllow}},
	}); !errors.Is(err, approval.ErrSnapshotMismatch) {
		t.Fatalf("want ErrSnapshotMismatch, got %v", err)
	}
	// 缺少审批决定应被拒绝。
	if _, err := r.Resume(ctx, approval.ResumeRequest{RunID: "run-approve"}); !errors.Is(err, runner.ErrInvalidRequest) {
		t.Fatalf("want ErrInvalidRequest, got %v", err)
	}

	ch, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "run-approve",
		UserID:    "u1",
		SessionID: "s1",
		Decisions: []approval.ResumeDecision{{CallID: "call-1", Action: approval.ActionAllow}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events = collect(t, ch)
	if !hasEvent(events, event.TypeRunResumed) || !hasEvent(events, event.TypeRunCompleted) {
		t.Fatalf("unexpected resume events: %v", eventTypes(events))
	}
	if calls != 1 {
		t.Fatalf("tool calls = %d, want 1", calls)
	}
	completed := findEvent(events, event.TypeRunCompleted)
	if completed.Result.Answer != "done" {
		t.Fatalf("answer = %q, want done", completed.Result.Answer)
	}
	sess, err = sessions.Get(ctx, session.Key{AppName: "app-test", UserID: "u1", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(sess.Messages()) != 4 {
		t.Fatalf("session messages = %d, want 4", len(sess.Messages()))
	}
	if _, err := store.Load(ctx, "run-approve"); !errors.Is(err, approval.ErrSnapshotNotFound) {
		t.Fatalf("snapshot should be deleted after completion, got %v", err)
	}
}

func TestApprovalReject(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("call-1", "write", `{"path":"a.txt"}`),
		answerStep("adjusted plan"),
	)
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithTools(writeTool(&calls)),
	)
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-test"}),
		runner.WithAgent(ag),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "run-reject", SessionID: "s1", UserID: "u1", Query: "write"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)

	ch, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "run-reject",
		Decisions: []approval.ResumeDecision{{CallID: "call-1", Action: approval.ActionReject}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if calls != 0 {
		t.Fatalf("rejected tool should not execute, calls=%d", calls)
	}
	completed := findEvent(events, event.TypeRunCompleted)
	if completed == nil || completed.Result.Answer != "adjusted plan" {
		t.Fatalf("unexpected completion: %+v", completed)
	}
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if last.Role != schema.RoleTool || !strings.Contains(last.Content, "拒绝") {
		t.Fatalf("expected rejection tool message, got %+v", last)
	}
}

func TestAlwaysAllowAcrossRuns(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("call-1", "write", `{}`),
		answerStep("done1"),
		toolCallStep("call-2", "write", `{}`),
		answerStep("done2"),
	)
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithTools(writeTool(&calls)),
	)
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-test"}),
		runner.WithAgent(ag),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "run-1", SessionID: "s1", UserID: "u1", Query: "first"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	ch, err = r.Resume(ctx, approval.ResumeRequest{
		RunID:     "run-1",
		Decisions: []approval.ResumeDecision{{CallID: "call-1", Action: approval.ActionAlwaysAllow}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("first run not completed: %v", eventTypes(events))
	}

	ch, err = r.Run(ctx, runner.RunRequest{RunID: "run-2", SessionID: "s1", UserID: "u1", Query: "second"})
	if err != nil {
		t.Fatal(err)
	}
	events = collect(t, ch)
	if hasEvent(events, event.TypeRunSuspended) {
		t.Fatalf("second run should inherit always_allow, got suspend: %v", eventTypes(events))
	}
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("second run not completed: %v", eventTypes(events))
	}
	if calls != 2 {
		t.Fatalf("tool calls = %d, want 2", calls)
	}
}

func TestCancel(t *testing.T) {
	ctx := context.Background()
	mock := modelmock.New(modelmock.Step{WaitForCtx: true})
	ag := agent.NewLLMAgent("test-agent", agent.WithModel(mock))
	r, err := runner.New(runner.WithAgent(ag), runner.WithConfig(runner.Config{AppName: "app-test"}))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{RunID: "run-cancel", SessionID: "s1", UserID: "u1", Query: "slow"})
	if err != nil {
		t.Fatal(err)
	}
	first, ok := <-ch
	if !ok || first.Type != event.TypeRunStarted {
		t.Fatalf("first event = %+v", first)
	}
	if !r.Cancel("run-cancel") {
		t.Fatal("Cancel returned false")
	}
	events := collect(t, ch)
	failed := findEvent(events, event.TypeRunFailed)
	if failed == nil {
		t.Fatalf("missing run.failed, got %v", eventTypes(events))
	}
	if failed.Outcome != event.OutcomeCancelled {
		t.Fatalf("outcome = %s, want cancelled", failed.Outcome)
	}
}

func TestMaxSteps(t *testing.T) {
	ctx := context.Background()
	calls := 0
	mock := modelmock.New(
		toolCallStep("c1", "echo", `{"text":"1"}`),
		toolCallStep("c2", "echo", `{"text":"2"}`),
		toolCallStep("c3", "echo", `{"text":"3"}`),
	)
	ag := agent.NewLLMAgent("test-agent",
		agent.WithModel(mock),
		agent.WithTools(echoTool(&calls)),
	)
	r, err := runner.New(
		runner.WithAgent(ag),
		runner.WithConfig(runner.Config{AppName: "app-test", MaxSteps: 2}),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "loop"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	completed := findEvent(events, event.TypeRunCompleted)
	if completed == nil || completed.Outcome != event.OutcomeMaxSteps {
		t.Fatalf("expected max_steps completion, got %+v (events %v)", completed, eventTypes(events))
	}
	if completed.Result.Steps != 2 {
		t.Fatalf("steps = %d, want 2", completed.Result.Steps)
	}
}

func eventTypes(events []*event.Event) []event.Type {
	out := make([]event.Type, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.Type)
	}
	return out
}
