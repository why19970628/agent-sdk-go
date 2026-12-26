package runner_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/event"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/modelmock"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/session"
	"github.com/why19970628/agent-sdk-go/skill"
)

func writeRunnerSkill(t *testing.T, root, name, description, body string, docs map[string]string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	text := "---\nname: " + name + "\ndescription: " + description + "\n---\n\n" + body
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	for rel, content := range docs {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func systemOf(req model.Request) string {
	for _, msg := range req.Messages {
		if msg.Role == schema.RoleSystem {
			return msg.Content
		}
	}
	return ""
}

func TestSkillLoadedBodyInjectedNextRequestAndTurnClear(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeRunnerSkill(t, dir, "brake-check", "刹车故障排查流程", "BRAKE-BODY", map[string]string{
		"references/safety.md": "SAFETY-DOC",
	})
	repo, err := skill.NewFSRepository(dir)
	if err != nil {
		t.Fatal(err)
	}
	mock := modelmock.New(
		toolCallStep("c1", "load_skill", `{"name":"brake-check","docs":["references/safety.md"]}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("skill-agent", agent.WithModel(mock), agent.WithInstruction("base instruction"))
	sessions := session.NewMemoryService()
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-skill"}),
		runner.WithAgent(ag),
		runner.WithSessionService(sessions),
		runner.WithSkills(repo),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "帮我排查刹车"})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	firstSys := systemOf(reqs[0])
	if !strings.Contains(firstSys, "可用技能") || !strings.Contains(firstSys, "brake-check") {
		t.Fatalf("first system prompt missing overview: %q", firstSys)
	}
	if !strings.Contains(firstSys, "最相关的技能：`brake-check`") {
		t.Fatalf("first system prompt missing recommendation: %q", firstSys)
	}
	secondSys := systemOf(reqs[1])
	for _, want := range []string{"[Loaded] brake-check", "BRAKE-BODY", "references/safety.md", "SAFETY-DOC", "Docs loaded:"} {
		if !strings.Contains(secondSys, want) {
			t.Fatalf("second system prompt missing %q: %q", want, secondSys)
		}
	}

	sess, err := sessions.Get(ctx, session.Key{AppName: "app-skill", UserID: "u1", SessionID: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := sess.State[skill.LoadedKey("skill-agent", "brake-check")]; !ok {
		t.Fatalf("loaded state not persisted: %+v", sess.State)
	}
	if docs := skill.ReadDocsState(sess.State, "skill-agent", "brake-check"); len(docs) != 1 || docs[0] != "references/safety.md" {
		t.Fatalf("docs state = %v", docs)
	}

	// 默认 turn 模式：下一次运行开始时清理上次加载的技能正文。
	mock2 := modelmock.New(answerStep("second"))
	r2, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-skill"}),
		runner.WithAgent(agent.NewLLMAgent("skill-agent", agent.WithModel(mock2))),
		runner.WithSessionService(sessions),
		runner.WithSkills(repo),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err = r2.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "继续"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	reqs2 := mock2.Requests()
	if len(reqs2) != 1 || strings.Contains(systemOf(reqs2[0]), "BRAKE-BODY") {
		t.Fatalf("turn mode should clear loaded body: %q", systemOf(reqs2[0]))
	}
	sess, _ = sessions.Get(ctx, session.Key{AppName: "app-skill", UserID: "u1", SessionID: "s1"})
	if _, ok := sess.State[skill.LoadedKey("skill-agent", "brake-check")]; ok {
		t.Fatalf("loaded state should be cleared after new turn: %+v", sess.State)
	}
}

func TestSkillLoadModeOnce(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeRunnerSkill(t, dir, "alpha", "通用流程", "ALPHA-BODY", nil)
	repo, _ := skill.NewFSRepository(dir)
	echoCalls := 0
	mock := modelmock.New(
		toolCallStep("c1", "load_skill", `{"name":"alpha"}`),
		toolCallStep("c2", "echo", `{"text":"hi"}`),
		answerStep("done"),
	)
	ag := agent.NewLLMAgent("once-agent", agent.WithModel(mock), agent.WithTools(echoTool(&echoCalls)))
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-once"}),
		runner.WithAgent(ag),
		runner.WithSkills(repo),
		runner.WithSkillLoadMode("once"),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	reqs := mock.Requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	if !strings.Contains(systemOf(reqs[1]), "ALPHA-BODY") {
		t.Fatalf("next request should include loaded body: %q", systemOf(reqs[1]))
	}
	if strings.Contains(systemOf(reqs[2]), "ALPHA-BODY") {
		t.Fatalf("once mode should remove loaded body after one request: %q", systemOf(reqs[2]))
	}
}

func TestSkillSessionModePersistsAcrossRuns(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeRunnerSkill(t, dir, "alpha", "通用流程", "ALPHA-BODY", nil)
	repo, _ := skill.NewFSRepository(dir)
	sessions := session.NewMemoryService()
	mock1 := modelmock.New(
		toolCallStep("c1", "load_skill", `{"name":"alpha"}`),
		answerStep("done"),
	)
	r1, _ := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-session"}),
		runner.WithAgent(agent.NewLLMAgent("session-agent", agent.WithModel(mock1))),
		runner.WithSessionService(sessions),
		runner.WithSkills(repo),
		runner.WithSkillLoadMode("session"),
	)
	ch, err := r1.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)

	mock2 := modelmock.New(answerStep("second"))
	r2, _ := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-session"}),
		runner.WithAgent(agent.NewLLMAgent("session-agent", agent.WithModel(mock2))),
		runner.WithSessionService(sessions),
		runner.WithSkills(repo),
		runner.WithSkillLoadMode("session"),
	)
	ch, err = r2.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "继续"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	reqs := mock2.Requests()
	if len(reqs) != 1 || !strings.Contains(systemOf(reqs[0]), "ALPHA-BODY") {
		t.Fatalf("session mode should keep loaded body: %q", systemOf(reqs[0]))
	}
}

func TestSkillMaterializeInToolResult(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeRunnerSkill(t, dir, "alpha", "通用流程", "ALPHA-BODY", nil)
	repo, _ := skill.NewFSRepository(dir)
	mock := modelmock.New(
		toolCallStep("c1", "load_skill", `{"name":"alpha"}`),
		answerStep("done"),
	)
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-toolresult"}),
		runner.WithAgent(agent.NewLLMAgent("tr-agent", agent.WithModel(mock))),
		runner.WithSkills(repo),
		runner.WithSkillsLoadedContentInToolResults(true),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{SessionID: "s1", UserID: "u1", Query: "q"})
	if err != nil {
		t.Fatal(err)
	}
	collect(t, ch)
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if strings.Contains(systemOf(reqs[1]), "ALPHA-BODY") {
		t.Fatalf("tool-result mode should not inject body in system prompt: %q", systemOf(reqs[1]))
	}
	found := false
	for _, msg := range reqs[1].Messages {
		if msg.Role == "tool" && strings.Contains(msg.Content, "[Loaded] alpha") && strings.Contains(msg.Content, "ALPHA-BODY") {
			found = true
		}
	}
	if !found {
		t.Fatalf("materialized skill body not found in tool messages: %+v", reqs[1].Messages)
	}
}

func TestSkillPreloadAndMaxLoaded(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeRunnerSkill(t, dir, "alpha", "通用流程 A", "ALPHA-BODY", nil)
	writeRunnerSkill(t, dir, "beta", "通用流程 B", "BETA-BODY", nil)
	repo, _ := skill.NewFSRepository(dir)
	mock := modelmock.New(
		toolCallStep("c1", "load_skill", `{"name":"beta"}`),
		answerStep("done"),
	)
	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "app-preload"}),
		runner.WithAgent(agent.NewLLMAgent("preload-agent", agent.WithModel(mock))),
		runner.WithSkills(repo),
		runner.WithSkillLoadMode("session"),
		runner.WithMaxLoadedSkills(1),
		runner.WithMaxOverviewSkills(1),
	)
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Run(ctx, runner.RunRequest{
		SessionID:  "s1",
		UserID:     "u1",
		Query:      "q",
		SkillLoads: []skill.LoadRequest{{Name: "alpha"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	events := collect(t, ch)
	if findEvent(events, event.TypeRunCompleted) == nil {
		t.Fatalf("run not completed: %v", eventTypes(events))
	}
	reqs := mock.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	firstSys := systemOf(reqs[0])
	if !strings.Contains(firstSys, "ALPHA-BODY") {
		t.Fatalf("preloaded skill body missing in first prompt: %q", firstSys)
	}
	if !strings.Contains(firstSys, "其余技能（仅名称") {
		t.Fatalf("overview cap not applied: %q", firstSys)
	}
	secondSys := systemOf(reqs[1])
	if strings.Contains(secondSys, "ALPHA-BODY") || !strings.Contains(secondSys, "BETA-BODY") {
		t.Fatalf("max loaded should keep only most recent beta: %q", secondSys)
	}
}
