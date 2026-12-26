<div align="center">
  <img src="docs/assets/logo.svg" alt="agent-sdk-go logo" width="140" height="140">

  <a id="agent-sdk-go"></a>
  <h1>agent-sdk-go</h1>

  <p>
    <a href="README.md">English</a> | 中文
  </p>

<p align="center">
  <a href="https://pkg.go.dev/github.com/why19970628/agent-sdk-go"><img src="https://pkg.go.dev/badge/github.com/why19970628/agent-sdk-go.svg" alt="Go Reference"></a>
  <a href="https://github.com/why19970628/agent-sdk-go/releases"><img src="https://img.shields.io/github/release/why19970628/agent-sdk-go.svg?style=flat-square" alt="Releases"></a>
  <a href="go.mod"><img src="https://img.shields.io/badge/Go-1.24.6-blue.svg" alt="Go Version"></a>
  <a href="docs/architecture.md"><img src="https://img.shields.io/badge/docs-architecture-blue.svg" alt="Docs"></a>
</p>

  <hr />
</div>

**agent-sdk-go 是一个轻量、通用、供多个业务方复用的 Go Agent SDK。**

它提供 ReAct Agent 运行时、多模型接入、工具调用、人工审批（HITL）、上下文工程、会话/记忆/产物、
渐进式技能、生命周期钩子与 OpenTelemetry 可观测性。核心包**零第三方依赖**，业务侧通过接口注入
自己的模型、工具、审批策略、存储适配与 HTTP/SSE 接入层。

设计上参考了 baby-agent、eino / ai-mechanic 与 tRPC-Agent-Go 的思路，但**不依赖也不复制它们的代码**，
只保留最小通用内核。

**为什么选择 agent-sdk-go？**

- **通用内核**：不包含任何业务领域逻辑，按 `AppName` 命名空间隔离，多业务复用
- **Go-Native ReAct 运行时**：流式输出、预算/超时、context 取消、事件流
- **多模型接入**：OpenAI 兼容、Anthropic、Ollama，统一供应商工厂、路由、重试与故障转移
- **模型限制与 Token 裁剪**：内置上下文窗口/最大输出表、预算计算、自动钳制 `max_tokens` 与消息裁剪，可选 tiktoken 精确计数
- **丰富工具系统**：函数工具、工具集、风险等级、参数/结果限额、超时与 panic 保护
- **人工审批**：策略驱动，支持挂起/恢复与快照校验
- **上下文工程**：token 估算、截断、卸载读取、摘要策略链
- **状态与存储接口**：Session、Memory、Artifact、审批快照存储均可替换
- **渐进式技能**：`SKILL.md` + 辅助文档，按需加载并支持生命周期控制
- **生产可观测性**：钩子/插件、内存指标聚合，可选 OpenTelemetry span/metrics

## 使用场景

**非常适合构建：**

- **业务助手** - 注入自定义工具、Prompt 与审批策略的领域 Agent
- **多渠道服务** - 嵌入现有 Go HTTP/SSE/gRPC 服务的 Agent 能力
- **流程自动化** - 带人工确认、可恢复的多步骤 Agent 运行
- **知识与文档助手** - 面向技能仓库/代码库的渐进式上下文加载
- **可观测 AI 服务** - 具备结构化事件、指标与链路追踪的生产级 Agent

## 核心特性

<table>
<tr>
<td width="50%" valign="top">

### ReAct Agent 循环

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

### 多模型接入

```go
// OpenAI 兼容客户端
var llm model.ChatModel = model.NewOpenAI(model.OpenAIConfig{
    BaseURL: "https://api.openai.com/v1",
    APIKey:  os.Getenv("OPENAI_API_KEY"),
    Model:   "gpt-4o",
})

// 统一供应商工厂
llm, _ = provider.Model("anthropic", "claude-sonnet-4",
    provider.WithAPIKey(os.Getenv("ANTHROPIC_API_KEY")))
```

</td>
</tr>
<tr>
<td valign="top">

### 工具系统

```go
lookup := tool.NewFuncTool(
    "search_docs",
    "检索业务资料",
    []schema.ParamSpec{{
        Name: "keyword", Type: "string",
        Description: "关键词", Required: true,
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

### 人工审批（HITL）

```go
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithApprovalPolicy(approval.DefaultPolicy{}),
    runner.WithSnapshotStore(mySnapshotStore),
)

// 收到 approval.required / run.suspended 后：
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

### 上下文工程与 Token 裁剪

```go
counter, _ := tiktoken.New("gpt-4o")

// 按模型限制裁剪消息并钳制 max_tokens
llm = model.NewTokenTailored(llm, model.TokenTailorConfig{
    Counter: counter,
})

// 或使用上下文策略链
engine := contextengine.NewEngine(
    contextengine.TruncatePolicy{KeepLast: 20, MaxTokens: 8000},
)
```

</td>
<td valign="top">

### 渐进式技能

```go
// 技能是包含 SKILL.md 的目录
repo, _ := skill.NewFSRepository("./skills")

r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithSkills(repo),
)
// 技能索引自动注入提示词，load_skill 按需加载正文
```

</td>
</tr>
<tr>
<td valign="top">

### 生产可观测性

```go
recorder := telemetry.NewInMemoryRecorder()
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithPlugin(telemetry.NewPlugin(recorder)),
)

// 或输出 OpenTelemetry span 与指标：
otelPlugin, _ := oteltelemetry.NewPlugin()
r, _ = runner.New(
    runner.WithAgent(a),
    runner.WithPlugin(otelPlugin),
)
```

</td>
<td valign="top">

### 会话、记忆与产物

```go
r, _ := runner.New(
    runner.WithAgent(a),
    runner.WithSessionService(session.NewMemoryService()),
    runner.WithMemoryService(memory.NewMemoryService()),
    runner.WithArtifactService(artifact.NewMemoryService()),
)
// 全部为接口，生产可替换为 MySQL / Redis / OSS
```

</td>
</tr>
</table>

## 目录

- [agent-sdk-go](#agent-sdk-go)
  - [使用场景](#使用场景)
  - [核心特性](#核心特性)
    - [ReAct Agent 循环](#react-agent-循环)
    - [多模型接入](#多模型接入)
    - [工具系统](#工具系统)
    - [人工审批hitl](#人工审批hitl)
    - [上下文工程与-token-裁剪](#上下文工程与-token-裁剪)
    - [渐进式技能](#渐进式技能)
    - [生产可观测性](#生产可观测性)
    - [会话记忆与产物](#会话记忆与产物)
  - [目录](#目录)
  - [文档](#文档)
  - [快速开始](#快速开始)
    - [前置条件](#前置条件)
    - [安装](#安装)
    - [基础用法](#基础用法)
    - [多模型接入](#多模型接入-1)
    - [模型限制与自动裁剪](#模型限制与自动裁剪)
    - [精确 Token 计数（可选）](#精确-token-计数可选)
  - [人工审批流程](#人工审批流程)
    - [工具执行顺序（护栏）](#工具执行顺序护栏)
    - [在工具中获取运行上下文](#在工具中获取运行上下文)
  - [模型重试与容错](#模型重试与容错)
  - [本地工具](#本地工具)
  - [架构概览](#架构概览)
    - [执行流程](#执行流程)
    - [核心包](#核心包)
  - [参与贡献](#参与贡献)
  - [致谢](#致谢)
  - [License](#license)

## 文档

想深入了解 agent-sdk-go？可以先阅读仓库内文档：

- [架构说明](docs/architecture.md) — 分层结构、运行流程、审批挂起恢复、技能/上下文/监控/多模型设计与扩展点
- [更新记录](docs/changelog.md) — 版本变更历史与功能更新
- [文档索引](docs/README.md) — 文档导航与维护约定

> **维护约定**：每次功能性更新都需要在 [docs/changelog.md](docs/changelog.md) 补充记录；涉及架构、模块边界或核心流程的变更，同步更新 [docs/architecture.md](docs/architecture.md)。

## 快速开始

### 前置条件

- Go 1.24.6 或更高版本
- 一个 LLM 供应商的 API Key（OpenAI 兼容、Anthropic、Ollama 等）

### 安装

```bash
go get github.com/why19970628/agent-sdk-go
```

### 基础用法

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
		BaseURL: "https://api.openai.com/v1", // 任意 OpenAI 兼容服务
		APIKey:  "YOUR_API_KEY",
		Model:   "YOUR_MODEL",
	})
	// 可选：为模型调用增加可重试错误的重试能力
	llm = model.NewRetrying(llm, model.RetryConfig{MaxAttempts: 3})

	lookup := tool.NewFuncTool(
		"search_docs",
		"检索业务资料",
		[]schema.ParamSpec{{Name: "keyword", Type: "string", Description: "关键词", Required: true}},
		func(_ context.Context, args json.RawMessage) (string, error) {
			return `{"items":["示例结果"]}`, nil
		},
	)

	a := agent.NewLLMAgent("my-agent",
		agent.WithModel(llm),
		agent.WithInstruction("你是一个通用业务助手，信息不足时明确说明。"),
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
		Query:     "帮我查询相关资料",
		Metadata:  map[string]string{"tenant": "t1", "role": "member"}, // 可选：业务上下文
	})
	if err != nil {
		panic(err)
	}
	for ev := range events {
		switch ev.Type {
		case "message.delta":
			fmt.Print(ev.Content)
		case "run.completed":
			fmt.Println("\n[完成]", ev.Result.Answer)
		case "approval.required":
			fmt.Printf("\n[等待审批] %s %s\n", ev.Approval.Tool, ev.Approval.Arguments)
		}
	}
}
```

### 多模型接入

```go
// 统一供应商工厂：openai | openai-compatible | anthropic | ollama
llm, err := provider.Model("openai", "gpt-4o",
	provider.WithAPIKey(os.Getenv("OPENAI_API_KEY")),
	provider.WithRetry(model.RetryConfig{MaxAttempts: 3}),
)

// Ollama 原生客户端
ollamaLLM, err := provider.Model("ollama", "llama3.2",
	provider.WithBaseURL("http://localhost:11434"),
	provider.WithKeepAlive("5m"),
)

// 按 GenerationConfig.Model 路由，支持重试与故障转移
llm = model.NewRouter("gpt-4o", map[string]model.ChatModel{
	"gpt-4o": llm,
	"claude": claudeLLM,
})
llm = model.NewFallback(llm, claudeLLM)
```

- OpenAI 兼容客户端：`model.NewOpenAI`
- Anthropic Messages API 客户端：`model/anthropic`（文本、thinking、工具调用、SSE、缓存 token）
- Ollama 原生 `/api/chat` 客户端：`model/ollama`（NDJSON 流式、thinking、工具调用、usage、`OLLAMA_HOST`）
- `provider.Register(name, fn)` 可注册自定义供应商
- `schema.Usage` 包含 prompt/completion/total、缓存读、缓存写与推理 token，便于业务侧计费核算

### 模型限制与自动裁剪

```go
// 内置上下文窗口/最大输出表，按最长前缀匹配解析
window := model.ResolveContextWindow("gpt-4o")
maxOut := model.ResolveMaxOutputTokens("gpt-4o")

// 注册自定义模型
model.RegisterContextWindow("my-model", 128000)
model.RegisterMaxOutputTokens("my-model", 16384)

// 预算计算（公式与 tRPC-Agent-Go 对齐）
inputBudget := model.CalculateMaxInputTokens(128000)
outputBudget := model.CalculateMaxOutputTokens(128000, 100000)

// 自动裁剪 + max_tokens 钳制包装
llm = model.NewTokenTailored(llm, model.TokenTailorConfig{
	OnTailored: func(before, after int) {
		fmt.Printf("trimmed messages: %d -> %d\n", before, after)
	},
})
```

OpenAI 与 Anthropic 客户端构建请求时会自动通过 `model.ClampMaxTokens` 钳制 `MaxTokens`。

### 精确 Token 计数（可选）

```go
import (
	"github.com/why19970628/agent-sdk-go/contextengine/tiktoken"
	"github.com/why19970628/agent-sdk-go/model"
)

counter, err := tiktoken.New("gpt-4o") // 未知模型自动回退 cl100k_base
if err == nil {
	// 注入自动裁剪包装，或传给 contextengine.Engine.Counter
	llm = model.NewTokenTailored(llm, model.TokenTailorConfig{Counter: counter})

	tokens, _ := counter.CountTokens(msg)
	total, _ := counter.CountTokensRange(messages, 0, len(messages))
	_, _ = tokens, total
}
```

## 人工审批流程

1. 模型调用风险工具（如 `bash` / `write`），Runner 询问 `approval.Policy`。
2. 策略返回 `require_approval`：Runner 保存 `RunSnapshot`（消息、待执行工具调用、审批目标），发出 `approval.required` 与 `run.suspended`。
3. 业务侧向前端返回 `run_id`、`call_id`；人工确认后调用：

```go
events, err := r.Resume(ctx, approval.ResumeRequest{
	RunID:     runID,
	UserID:    uid,
	SessionID: sessionID,
	Decisions: []approval.ResumeDecision{{CallID: callID, Action: approval.ActionAllow}},
})
```

- `allow`：执行该工具调用并继续
- `reject`：不执行，回填“用户拒绝”工具消息，让模型调整方案
- `always_allow`：写入会话状态 `approval.always_allow`，后续该工具以 `approval.Request.SessionApproved=true` 交给策略判定（自定义策略仍可覆盖）
- `Discard(ctx, runID)`：放弃等待审批的运行并删除快照

恢复时会校验：快照存在且未过期、App/Session/User/RunID 归属匹配、会话历史长度与挂起时一致（避免并发写入后错位恢复）。对应错误：`approval.ErrSnapshotNotFound`、`approval.ErrSnapshotMismatch`、`runner.ErrSessionChanged`、`runner.ErrInvalidRequest`。

### 工具执行顺序（护栏）

```text
参数大小校验 → BeforeTool 钩子（可改写参数 / 返回 CustomResult 跳过执行）
→ 审批策略（基于最终参数判定，可 Deny 或挂起人工确认）
→ 工具执行（超时 + panic 保护） → AfterTool 钩子（可覆盖结果） → 截断 → 回填工具消息
```

高风险工具的参数改写完成后才进入审批，保证用户确认的是实际执行的参数。

### 在工具中获取运行上下文

```go
func myTool(ctx context.Context, args json.RawMessage) (string, error) {
	info, ok := agent.RunInfoFromContext(ctx)
	if !ok || info.UserID == "" {
		return "", errors.New("missing identity")
	}
	// 使用 info.RunID / info.SessionID / info.AppName / info.UserID / info.ToolCallID / info.Metadata
	return "...", nil
}
```

身份、租户、角色等上下文必须从 `agent.RunInfoFromContext(ctx)` 获取，禁止由模型参数传递。

## 模型重试与容错

```go
llm = model.NewRetrying(llm, model.RetryConfig{MaxAttempts: 3})
```

仅对可重试错误（5xx、429、网络错误）重试；4xx 与取消/超时不重试；流式调用只重试建流阶段。
`model.NewFallback` 支持生成与流式（首个有效片段前）故障转移。

生命周期钩子 panic 会被 Runner 捕获：`Before*` 钩子 panic 转为错误并结束运行（`run.failed`），`After*` 钩子 panic 被忽略，不影响运行结果。

## 本地工具

```go
localTools, _ := local.NewTools(local.Options{Workspace: "/data/workspaces/s-1"})
a := agent.NewLLMAgent("mechanic",
	agent.WithModel(llm),
	agent.WithTools(localTools...),
)

r, _ := runner.New(
	runner.WithAgent(a),
	runner.WithApprovalPolicy(approval.DefaultPolicy{}), // 高风险默认需确认
	runner.WithSnapshotStore(myRedisSnapshotStore),
)
```

`tool/local` 提供 `read` / `write` / `edit` / `bash`（含工作区越界与符号链接校验）。
`local.LocalExecutor` 直接在宿主机执行命令，仅适合开发调试；生产请注入 `tool/local.BashExecutor` 的沙箱实现（Docker / 独立沙箱服务）。

## 架构概览

### 执行流程

```text
Run(req)
  → 校验参数、创建 RunID、注册 active run / cancel
  → BeforeRun hooks
  → 获取 Session、初始化技能与状态
  → 预加载 SkillLoads / turn 模式清理旧技能状态
  → ReAct Loop（最多 MaxSteps）:
      1. 构建 system prompt：指令 + 技能索引 + 已加载技能 + 预加载记忆
      2. ContextEngine 裁剪历史与可用上下文
      3. 调用模型（流式）：消息 + 工具 + 生成配置 + 规划器指令
      4. 存在工具调用：解析/修复参数 → BeforeTool → 审批策略 →
         执行（超时、panic 保护、状态增量）→ AfterTool → 截断 → 回填工具消息
      5. 无工具调用 → 结束循环
  → 达到 MaxSteps：可选一次无工具收尾回答
  → finishLoop：持久化状态、成功时提交消息、
    发出 run.completed / run.failed、执行 AfterRun hooks
```

### 核心包

| 包 | 职责 |
| --- | --- |
| `schema` | 统一消息、工具调用、用量、工具参数 Schema |
| `event` | 运行事件协议：delta、工具、审批、挂起/恢复、完成/失败 |
| `model` | `ChatModel`、OpenAI 兼容客户端、Router、APIError、重试、故障转移、模型限制、TokenTailored |
| `model/anthropic` | Anthropic Messages API 客户端（文本 / thinking / 工具调用 / SSE / 缓存 token） |
| `model/ollama` | Ollama 原生 `/api/chat` 客户端（NDJSON 流式、thinking、工具调用与 usage） |
| `model/provider` | 模型供应商注册与统一构造工厂（`openai` / `openai-compatible` / `anthropic` / `ollama`） |
| `agent` | Agent 接口、`LLMAgent`、生成参数、`RunInfo` 上下文 |
| `runner` | ReAct 循环、预算、审批挂起恢复、会话提交、技能状态 |
| `tool` | `Tool` / `InvokableTool` / `ToolSet` / `Registry` / `FuncTool` / `StateDeltaProvider` |
| `tool/local` | 可选本地 `read` / `write` / `edit` / `bash` 工具 |
| `approval` | 审批策略 `Policy`、动作、`RunSnapshot`、`SnapshotStore` 与内存实现 |
| `contextengine` | 上下文预算与策略链：截断、卸载读取、摘要 |
| `contextengine/tiktoken` | 可选 tiktoken token 计数器（实现 `contextengine.TokenCounter`） |
| `session` | 会话、事件历史、`State`、`Service` 与内存实现 |
| `memory` | 长期记忆接口、内存实现与记忆工具 |
| `artifact` | 版本化产物接口与内存实现 |
| `skill` | `SKILL.md` + 文档仓库、索引渲染、加载状态与 `load_skill` 工具 |
| `planner` | 可插拔规划器接口与默认 ReAct 规划器 |
| `plugin` | 生命周期钩子 `Hooks`、具名 `Plugin`/`Registry`/`Closer` |
| `telemetry` | 无依赖监控接口、内存聚合 `InMemoryRecorder`、监控插件 |
| `telemetry/otel` | 可选 OpenTelemetry span / metrics 适配 |
| `modelmock` | 测试/评测用脚本化模型 |

## 参与贡献

欢迎贡献代码与想法！

- **反馈问题或建议功能**：通过 [Issues](https://github.com/why19970628/agent-sdk-go/issues)
- **完善文档**：帮助更多人快速上手
- **提交 PR**：Bug 修复、新功能或示例

```bash
# 克隆仓库
git clone https://github.com/why19970628/agent-sdk-go.git
cd agent-sdk-go

# 提交前运行验证
gofmt -l .
go vet ./...
go test ./...
```

提交前请遵循文档维护约定：每次功能性更新更新 `docs/changelog.md`，架构或流程变更同步更新 `docs/architecture.md`。

## 致谢

### 开源灵感

在 ReAct 循环、Runner 预算、事件协议、中断恢复、可插拔上下文策略与多模型接入等方面，参考了 **baby-agent**、**eino / ai-mechanic** 与 **tRPC-Agent-Go** 的设计思想。本 SDK 不依赖也不复制它们的代码。

---

## License

仓库目前尚未添加 LICENSE 文件；如需在生产环境使用或再分发，请先联系仓库所有者。

---

<div align="center">

### **GitHub Repository** • **Report Issues** • **Docs**

如果 agent-sdk-go 对你的 Go Agent 项目有帮助，欢迎点 Star。

_保持内核精简，把业务能力交给插件与接口。_

</div>
