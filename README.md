<div align="center">
  <img src="docs/assets/logo.svg" alt="agent-sdk-go logo" width="140" height="140">

  <a id="agent-sdk-go"></a>
  <h1>agent-sdk-go</h1>

  <p>
    English | <a href="README.zh_CN.md">中文</a>
  </p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/why19970628/agent-sdk-go"><img src="https://pkg.go.dev/badge/github.com/why19970628/agent-sdk-go.svg" alt="Go Reference"></a>
  <a href="https://github.com/why19970628/agent-sdk-go/releases"><img src="https://img.shields.io/github/release/why19970628/agent-sdk-go.svg?style=flat-square" alt="Releases"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.24.6-blue.svg" alt="Go Version"></a>
  <a href="docs/architecture.md"><img src="https://img.shields.io/badge/docs-architecture-blue.svg" alt="Docs"></a>
</p>

  <hr />
</div>

**agent-sdk-go is a lightweight, general-purpose Go Agent SDK designed to be reused across business teams.**

It provides a ReAct agent runtime, multi-provider model access, tool calling, human-in-the-loop approval,
context engineering, sessions/memory/artifacts, progressive skills, lifecycle hooks, and OpenTelemetry
observability in a small, Go-native SDK. The core packages have **zero third-party dependencies**, and
business projects inject their own models, tools, policies, storage adapters, and HTTP/SSE layers through
interfaces.

The design draws inspiration from baby-agent, eino / ai-mechanic, and tRPC-Agent-Go, but **it does not
depend on or copy their code** — it keeps only a minimal, general-purpose kernel.

**Why agent-sdk-go?**

- **General-Purpose Core**: No business-domain logic; reuse across services with `AppName` namespacing
- **Go-Native ReAct Runtime**: Streaming runner, budgets/timeouts, context cancellation, event stream
- **Multi-Provider Models**: OpenAI-compatible, Anthropic, Ollama, provider factory, router, retry, fallback
- **Model Context Limits & Token Tailoring**: Built-in context window tables, budget calculation, automatic
  `max_tokens` clamping and message trimming, optional tiktoken counting
- **Rich Tool System**: Function tools, tool sets, risk levels, parameter/result guards, panic recovery
- **Human-in-the-Loop Approval**: Policy-driven suspend/resume with snapshot validation
- **Context Engineering**: Token estimation, truncation, offloading, and summarization policy chains
- **State & Storage Interfaces**: Session, memory, artifact, and approval snapshot stores are pluggable
- **Progressive Agent Skills**: `SKILL.md` + auxiliary docs, loaded on demand with lifecycle control
- **Production Observability**: Hooks/plugins, in-memory metrics recorder, optional OpenTelemetry spans/metrics

## Use Cases

**Perfect for building:**

- **Business Assistants** - Domain agents with custom tools, prompts, and approval policies
- **Multi-Channel Services** - Agents embedded in existing Go HTTP/SSE/gRPC services
- **Workflow Automation** - Multi-step agent loops with human confirmation and resumable runs
- **Knowledge & Docs Assistants** - Skill/codebase-oriented assistants with progressive context loading
- **Observable AI Services** - Production agents with structured events, metrics, and tracing

## Key Features

<table>
<tr>
<td width="50%" valign="top">

### ReAct Agent Loop

```go
a := agent.NewLLMAgent("assistant",
    agent.WithModel(llm),
    agent.WithInstruction("You are a helpful assistant."),
    agent.WithTools(myTool),
)

r, _ := runner.New(
    runner.WithConfig(runner.Config{
        AppName:  "my-app",
        MaxSteps: 6,
    }),
    runner.WithAgent(a),
)
```

</td>
<td width="50%" valign="top">

### Multi-Provider Models

```go
// OpenAI-compatible client
var llm model.ChatModel = model.NewOpenAI(model.OpenAIConfig{
    BaseURL: "https://api.openai.com/v1",
    APIKey:  os.Getenv("OPENAI_API_KEY"),
    Model:   "gpt-4o",
})

// Unified provider factory
llm, _ = provider.Model("anthropic", "claude-sonnet-4",
    provider.WithAPIKey(os.Getenv("ANTHROPIC_API_KEY")))
```

</td>
</tr>
<tr>
<td valign="top">

### Rich Tool Integration

```go
lookup := tool.NewFuncTool(
    "search_docs",
    "Search business documents",
    []schema.ParamSpec{{
        Name: "keyword", Type: "string",
        Description: "Keyword", Required: true,
    }},
    func(ctx context.Context, args json.RawMessage) (string, error) {
        return `{"items":[]}`, nil
    },
)

a := agent.NewLLMAgent("assistant",
    agent.WithModel(llm),
    agent.WithTools(lookup),
)
```

</td>
<td valign="top">

### Human-in-the-Loop Approval

```go
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithApprovalPolicy(approval.DefaultPolicy{}),
    runner.WithSnapshotStore(mySnapshotStore),
)

// On approval.required / run.suspended:
events, _ := r.Resume(ctx, approval.ResumeRequest{
    RunID:     runID,
    UserID:    userID,
    SessionID: sessionID,
    Decisions: []approval.ResumeDecision{
        {CallID: callID, Action: approval.ActionAllow},
    },
})
```

</td>
</tr>
<tr>
<td valign="top">

### Context Engineering & Token Tailoring

```go
counter, _ := tiktoken.New("gpt-4o")

// Trim messages + clamp max_tokens by model limits
llm = model.NewTokenTailored(llm, model.TokenTailorConfig{
    Counter: counter,
})

// Or use a context policy chain
engine := contextengine.NewEngine(
    contextengine.TruncatePolicy{KeepLast: 20, MaxTokens: 8000},
)
```

</td>
<td valign="top">

### Progressive Agent Skills

```go
// Skills are folders with a SKILL.md spec.
repo, _ := skill.NewFSRepository("./skills")

r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithSkills(repo),
)
// The skill index is injected into the prompt,
// and load_skill loads full content on demand.
```

</td>
</tr>
<tr>
<td valign="top">

### Production Observability

```go
recorder := telemetry.NewInMemoryRecorder()
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithPlugin(telemetry.NewPlugin(recorder)),
)

// Or emit OpenTelemetry spans & metrics:
otelPlugin, _ := oteltelemetry.NewPlugin()
r, _ = runner.New(
    runner.WithAgent(a),
    runner.WithPlugin(otelPlugin),
)
```

</td>
<td valign="top">

### Sessions, Memory & Artifacts

```go
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithSessionService(session.NewMemoryService()),
    runner.WithMemoryService(memory.NewMemoryService()),
    runner.WithArtifactService(artifact.NewMemoryService()),
)
// All capabilities are interfaces — back them
// with MySQL / Redis / OSS in production.
```

</td>
</tr>
</table>

## Table of Contents

- [agent-sdk-go](#agent-sdk-go)
  - [Use Cases](#use-cases)
  - [Key Features](#key-features)
    - [ReAct Agent Loop](#react-agent-loop)
    - [Multi-Provider Models](#multi-provider-models)
    - [Rich Tool Integration](#rich-tool-integration)
    - [Human-in-the-Loop Approval](#human-in-the-loop-approval)
    - [Context Engineering \& Token Tailoring](#context-engineering--token-tailoring)
    - [Progressive Agent Skills](#progressive-agent-skills)
    - [Production Observability](#production-observability)
    - [Sessions, Memory \& Artifacts](#sessions-memory--artifacts)
  - [Table of Contents](#table-of-contents)
  - [Documentation](#documentation)
  - [Quick Start](#quick-start)
    - [Prerequisites](#prerequisites)
    - [Installation](#installation)
    - [Basic Usage](#basic-usage)
    - [Multi-Provider Models](#multi-provider-models-1)
    - [Token Limits \& Auto Tailoring](#token-limits--auto-tailoring)
    - [Exact Token Counting (Optional)](#exact-token-counting-optional)
  - [Human-in-the-Loop Approval](#human-in-the-loop-approval-1)
    - [Tool Execution Guardrails](#tool-execution-guardrails)
    - [Passing Run Context to Tools](#passing-run-context-to-tools)
  - [Model Retry & Capabilities](#model-retry--capabilities)
  - [Local Tools](#local-tools)
  - [Architecture Overview](#architecture-overview)
    - [Execution Flow](#execution-flow)
    - [Core Packages](#core-packages)
  - [Contributing](#contributing)
  - [Acknowledgements](#acknowledgements)
  - [License](#license)

## Documentation

Ready to dive into agent-sdk-go? Start with the docs in this repository:

- [Architecture](docs/architecture.md) — layers, run lifecycle, approval suspend/resume, context/skills/telemetry/multi-model design, extension points
- [Changelog](docs/changelog.md) — version history and feature updates
- [Docs Index](docs/README.md) — documentation navigation and maintenance conventions

> **Maintenance convention**: every functional update must be recorded in [docs/changelog.md](docs/changelog.md);
> changes to architecture, module boundaries, or core flows must also update
> [docs/architecture.md](docs/architecture.md).

## Quick Start

### Prerequisites

- Go 1.24.6 or later
- An LLM provider API key (OpenAI-compatible, Anthropic, Ollama, etc.)

### Installation

```bash
go get github.com/why19970628/agent-sdk-go
```

### Basic Usage

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/why19970628/agent-sdk-go/agent"
	"github.com/why19970628/agent-sdk-go/model"
	"github.com/why19970628/agent-sdk-go/runner"
	"github.com/why19970628/agent-sdk-go/schema"
	"github.com/why19970628/agent-sdk-go/tool"
)

func main() {
	var llm model.ChatModel = model.NewOpenAI(model.OpenAIConfig{
		BaseURL: "https://api.openai.com/v1", // Any OpenAI-compatible service
		APIKey:  "YOUR_API_KEY",
		Model:   "YOUR_MODEL",
	})
	// Optional: retry retryable model errors
	llm = model.NewRetrying(llm, model.RetryConfig{MaxAttempts: 3})

	lookup := tool.NewFuncTool(
		"search_docs",
		"Search business documents",
		[]schema.ParamSpec{{Name: "keyword", Type: "string", Description: "Keyword", Required: true}},
		func(_ context.Context, args json.RawMessage) (string, error) {
			return `{"items":["example result"]}`, nil
		},
	)

	a := agent.NewLLMAgent("my-agent",
		agent.WithModel(llm),
		agent.WithInstruction("You are a general-purpose assistant. If information is missing, say so explicitly."),
		agent.WithTools(lookup),
	)

	r, err := runner.New(
		runner.WithConfig(runner.Config{AppName: "my-app", MaxSteps: 6}),
		runner.WithAgent(a),
	)
	if err != nil {
		panic(err)
	}
	defer r.Close()

	events, err := r.Run(context.Background(), runner.RunRequest{
		SessionID: "s-1",
		UserID:    "u-1",
		Query:     "Find related materials",
		Metadata:  map[string]string{"tenant": "t1", "role": "member"},
	})
	if err != nil {
		panic(err)
	}
	for ev := range events {
		switch ev.Type {
		case "message.delta":
			fmt.Print(ev.Content)
		case "run.completed":
			fmt.Println("\n[done]", ev.Result.Answer)
		case "approval.required":
			fmt.Printf("\n[approval] %s %s\n", ev.Approval.Tool, ev.Approval.Arguments)
		}
	}
}
```

### Multi-Provider Models

```go
// Unified provider factory: openai | openai-compatible | anthropic | ollama
llm, err := provider.Model("openai", "gpt-4o",
	provider.WithAPIKey(os.Getenv("OPENAI_API_KEY")),
	provider.WithRetry(model.RetryConfig{MaxAttempts: 3}),
)

// Native Ollama client
ollamaLLM, err := provider.Model("ollama", "llama3.2",
	provider.WithBaseURL("http://localhost:11434"),
	provider.WithKeepAlive("5m"),
)

// Route by GenerationConfig.Model, with retry & fallback
llm = model.NewRouter("gpt-4o", map[string]model.ChatModel{
	"gpt-4o":      llm,
	"claude":      claudeLLM,
})
llm = model.NewFallback(llm, claudeLLM)
```

- OpenAI-compatible client: `model.NewOpenAI`
- Anthropic Messages API client: `model/anthropic` (text, thinking, tool calls, SSE, cache usage)
- Ollama native `/api/chat` client: `model/ollama` (NDJSON stream, thinking, tools, usage, `OLLAMA_HOST`)
- `provider.Register(name, fn)` registers custom providers
- `schema.Usage` includes prompt/completion/total, cached, cache creation, and reasoning tokens for business billing

### Token Limits & Auto Tailoring

```go
// Built-in context window / max output tables with longest-prefix resolution
window := model.ResolveContextWindow("gpt-4o")
maxOut := model.ResolveMaxOutputTokens("gpt-4o")

// Register custom models
model.RegisterContextWindow("my-model", 128000)
model.RegisterMaxOutputTokens("my-model", 16384)

// Budget calculation (aligned with tRPC-Agent-Go formulas)
inputBudget := model.CalculateMaxInputTokens(128000)
outputBudget := model.CalculateMaxOutputTokens(128000, 100000)

// Automatic trimming + max_tokens clamping wrapper
llm = model.NewTokenTailored(llm, model.TokenTailorConfig{
	OnTailored: func(before, after int) {
		fmt.Printf("trimmed messages: %d -> %d\n", before, after)
	},
})
```

OpenAI and Anthropic clients automatically clamp `MaxTokens` through `model.ClampMaxTokens`.

### Exact Token Counting (Optional)

```go
import (
	"github.com/why19970628/agent-sdk-go/contextengine/tiktoken"
	"github.com/why19970628/agent-sdk-go/model"
)

counter, err := tiktoken.New("gpt-4o") // unknown models fall back to cl100k_base
if err == nil {
	// Inject into the auto-tailoring wrapper or contextengine.Engine.Counter
	llm = model.NewTokenTailored(llm, model.TokenTailorConfig{Counter: counter})

	tokens, _ := counter.CountTokens(msg)
	total, _ := counter.CountTokensRange(messages, 0, len(messages))
	_, _ = tokens, total
}
```

## Human-in-the-Loop Approval

1. The model calls a risky tool (e.g., `bash` / `write`); Runner asks the `approval.Policy`.
2. If the policy returns `require_approval`, Runner saves a `RunSnapshot` (messages, pending tool calls,
   approval target) and emits `approval.required` and `run.suspended`.
3. The business layer returns `run_id` and `call_id` to the frontend. After confirmation, call `Resume`:

```go
events, err := r.Resume(ctx, approval.ResumeRequest{
	RunID:     runID,
	UserID:    uid,
	SessionID: sessionID,
	Decisions: []approval.ResumeDecision{{CallID: callID, Action: approval.ActionAllow}},
})
```

- `allow`: execute the tool call and continue
- `reject`: skip execution, fill in a "rejected by user" tool message, and let the model adapt
- `always_allow`: write `approval.always_allow` to session state; subsequent calls pass
  `approval.Request.SessionApproved=true` to the policy (custom policies can still override)
- `Discard(ctx, runID)`: drop a suspended run and delete its snapshot

Resume validates: snapshot exists and is not expired, App/Session/User/RunID ownership match, and the
session history length is consistent with suspend time (avoiding mismatched resume after concurrent writes).
Corresponding errors: `approval.ErrSnapshotNotFound`, `approval.ErrSnapshotMismatch`, `runner.ErrSessionChanged`,
`runner.ErrInvalidRequest`.

### Tool Execution Guardrails

```text
Parameter size check → BeforeTool hook (rewrite args / return CustomResult to skip)
→ Approval policy (based on final args; may Deny or suspend for approval)
→ Tool execution (timeout + panic recovery) → AfterTool hook (may override result) → truncate → tool message
```

Risky tool arguments are rewritten before approval, so the human confirms the exact arguments being executed.

### Passing Run Context to Tools

```go
func myTool(ctx context.Context, args json.RawMessage) (string, error) {
	info, ok := agent.RunInfoFromContext(ctx)
	if !ok || info.UserID == "" {
		return "", errors.New("missing identity")
	}
	// Use info.RunID / info.SessionID / info.AppName / info.UserID / info.ToolCallID / info.Metadata
	return "...", nil
}
```

Identity, tenant, role, and other context must come from `agent.RunInfoFromContext(ctx)`, never from
model-supplied tool arguments.

## Model Retry & Capabilities

```go
llm = model.NewRetrying(llm, model.RetryConfig{MaxAttempts: 3})
```

Only retryable errors (5xx, 429, network) are retried; 4xx and cancellation/timeout are not; streaming
only retries the stream-establishment phase. `model.NewFallback` switches to backup models for generation
and for stream failures before the first valid chunk.

Hooks never crash the runtime: panics in `Before*` hooks are recovered and converted to errors (`run.failed`),
and panics in `After*` hooks are ignored.

## Local Tools

```go
localTools, _ := local.NewTools(local.Options{Workspace: "/data/workspaces/s-1"})
a := agent.NewLLMAgent("mechanic",
	agent.WithModel(llm),
	agent.WithTools(localTools...),
)

r, _ := runner.New(
	runner.WithAgent(a),
	runner.WithApprovalPolicy(approval.DefaultPolicy{}), // high-risk tools require approval
	runner.WithSnapshotStore(myRedisSnapshotStore),
)
```

`tool/local` provides `read` / `write` / `edit` / `bash` with workspace escape and symlink checks.
`local.LocalExecutor` runs commands on the host directly and is for development only; in production inject
a sandbox implementation for `tool/local.BashExecutor` (Docker / isolated sandbox service).

## Architecture Overview

### Execution Flow

```text
Run(req)
  → validate request, create RunID, register active run / cancel
  → BeforeRun hooks
  → load Session, initialize skills & state
  → preload SkillLoads / clear old skill state in turn mode
  → ReAct Loop (up to MaxSteps):
      1. Build system prompt: instruction + skill index + loaded skills + preloaded memory
      2. ContextEngine trims history & available context
      3. Call model (streaming): messages + tools + generation config + planner instructions
      4. If tool calls exist: parse/fix args → BeforeTool → approval policy →
         execute (timeout, panic recovery, state delta) → AfterTool → truncate → tool message
      5. No tool calls → finish loop
  → MaxSteps reached: optional one-shot finalization without tools
  → finishLoop: persist state, commit messages on success only,
    emit run.completed / run.failed, run AfterRun hooks
```

### Core Packages

| Package | Responsibility |
| --- | --- |
| `schema` | Unified messages, tool calls, usage, tool parameter schemas |
| `event` | Run event protocol: delta, tool, approval, suspend/resume, completion/failure |
| `model` | `ChatModel`, OpenAI-compatible client, Router, APIError, Retry, Fallback, model limits, TokenTailored |
| `model/anthropic` | Anthropic Messages API client (text / thinking / tools / SSE / cache tokens) |
| `model/ollama` | Ollama native `/api/chat` client (NDJSON stream, thinking, tools, usage) |
| `model/provider` | Provider registry and factory (`openai` / `openai-compatible` / `anthropic` / `ollama`) |
| `agent` | Agent interface, `LLMAgent`, generation config, `RunInfo` context |
| `runner` | ReAct loop, budgets, approval suspend/resume, session commit, skill state |
| `tool` | `Tool` / `InvokableTool` / `ToolSet` / `Registry` / `FuncTool` / `StateDeltaProvider` |
| `tool/local` | Optional local `read` / `write` / `edit` / `bash` tools |
| `approval` | Approval `Policy`, actions, `RunSnapshot`, `SnapshotStore` and memory implementation |
| `contextengine` | Context budget and policy chain: truncation, offload, summary |
| `contextengine/tiktoken` | Optional tiktoken token counter (`contextengine.TokenCounter`) |
| `session` | Session, event history, `State`, `Service` and memory implementation |
| `memory` | Long-term memory interface, memory implementation and memory tools |
| `artifact` | Versioned artifact interface and memory implementation |
| `skill` | `SKILL.md` + docs repository, index rendering, load state and `load_skill` tool |
| `planner` | Pluggable planner interface and default ReAct planner |
| `plugin` | Lifecycle `Hooks`, named `Plugin` / `Registry` / `Closer` |
| `telemetry` | Dependency-free monitoring interface, `InMemoryRecorder`, telemetry plugin |
| `telemetry/otel` | Optional OpenTelemetry span / metrics adapter |
| `modelmock` | Scripted model for testing / evaluation |

## Contributing

Contributions are welcome!

- **Report bugs** or suggest features via [Issues](https://github.com/why19970628/agent-sdk-go/issues)
- **Improve documentation** — help others learn faster
- **Submit PRs** — bug fixes, new features, or examples

```bash
# Clone the repository
git clone https://github.com/why19970628/agent-sdk-go.git
cd agent-sdk-go

# Run verification before submitting
gofmt -l .
go vet ./...
go test ./...
```

Before submitting, please follow the documentation maintenance convention: update `docs/changelog.md`
for every functional change and `docs/architecture.md` for architecture or flow changes.

## Acknowledgements

### Open Source Inspiration

Inspired by **baby-agent**, **eino / ai-mechanic**, and **tRPC-Agent-Go** in areas such as ReAct loops,
runner budgets, event protocols, interrupt/resume, pluggable context policies, and multi-model access.
This SDK does not depend on or copy their code.

---

## License

No license file has been added to this repository yet. Please contact the repository owner before
redistributing or using it in production.

---

<div align="center">

### **GitHub Repository** • **Report Issues** • **Docs**

If agent-sdk-go is useful for your Go agent projects, stars are welcome.

_Keep the core small, keep business logic pluggable._

</div>
