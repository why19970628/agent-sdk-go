<p align="center">
  <img src="docs/assets/logo.svg" width="140" height="140" alt="agent-sdk-go logo">
</p>

<h1 align="center">agent-sdk-go</h1>

<p align="center">轻量、无重框架依赖的通用 Go Agent SDK，供多个业务方复用。</p>

设计上参考了 baby-agent（手写 ReAct 循环、上下文策略、本地工具与确认）、
eino / ai-mechanic（Runner 预算、事件协议、中断恢复、安全与可观测边界）和
tRPC-Agent-Go（Agent/Runner/Event/Session/Memory/Artifact/ToolSet 分层与审批/产物抽象），
但**不引入它们的代码或依赖**，只保留最小通用内核。

当前版本：v0.6（核心包零第三方依赖，`go 1.24.6`；可选 `telemetry/otel` 适配使用 OpenTelemetry API）。

## 文档

- [架构说明](docs/architecture.md)：分层结构、运行流程、审批挂起恢复、技能/上下文/监控/多模型设计与扩展点
- [更新记录](docs/changelog.md)：版本变更历史
- [文档索引](docs/README.md)：文档导航与维护约定

> **维护约定**：每次功能性更新都需要在 [docs/changelog.md](docs/changelog.md) 补充记录；涉及架构、模块边界或核心流程的变更，同步更新 [docs/architecture.md](docs/architecture.md)。

## 通用 SDK 定位

- **SDK 只提供通用能力**：运行时、事件、模型抽象、工具协议、审批、上下文工程、会话/记忆/产物/技能接口、生命周期钩子；不包含任何业务领域概念。
- **业务侧通过依赖与接口注入定制**：业务项目 import 本 SDK 公开包，注入自己的 `ChatModel` 实现、领域工具、`approval.Policy`、`session.Service` / `memory.Service` / `artifact.Service` / `approval.SnapshotStore` 存储适配、`plugin.Hooks` 以及 HTTP/SSE 接入层。
- **多业务隔离**：`AppName` 作为会话/记忆/产物的命名空间；`RunRequest.Metadata` 透传租户、角色、渠道等业务上下文，进入 `agent.RunInfo`、`approval.Request`、钩子与挂起快照，恢复后仍保留。
- **扩展包按需引入**：本地工具、存储适配、协议适配、沙箱执行器、MCP 等以可选子包或独立适配器项目提供，不把重依赖带进核心。

## 能力范围

- ReAct Agent Loop：模型流式输出 → 工具调用 → 工具结果回填 → 继续推理（含最大轮次限制、模型调用/运行/工具超时预算）；达到最大轮次时可配置 `FinalizationInstruction` 追加一次不带工具的收尾回答
- 可插拔规划器 `planner`：补充 system 规划指令与响应后处理，内置 ReAct 默认实现
- 统一模型抽象与多模型接入：`ChatModel` 接口 + OpenAI 兼容流式客户端 + Anthropic Messages API 客户端（`model/anthropic`）+ Ollama 原生 `/api/chat` 客户端（`model/ollama`）；统一供应商工厂 `model/provider`（`provider.Model("openai"|"openai-compatible"|"anthropic"|"ollama", modelName, opts...)`，支持自定义注册）；`model.NewRouter` 按 `GenerationConfig.Model` 路由到不同模型或供应商；可选重试 `model.NewRetrying`、故障转移 `model.NewFallback`（流式在首个有效片段前的错误会切换备用模型）；`schema.Usage` 包含 cached / cache_creation / reasoning token 字段，便于业务侧计费核算；模型上下文限制与 token 预算 `model/limits.go`（内置常见模型窗口/最大输出表，支持自定义注册与解析，`ClampMaxTokens` 与输入/输出预算计算，OpenAI/Anthropic 请求自动钳制 `MaxTokens`）；可选自动裁剪包装 `model.NewTokenTailored`（按上下文窗口裁剪消息并钳制 `MaxTokens`）
- 工具参数修复：自动处理空参数、Markdown 代码围栏、JSON 前后夹杂说明文字等模型常见输出问题
- 工具系统：`Tool` / `InvokableTool` / `ToolSet`（静态注册）/ `Registry`，风险等级声明，参数大小限制、超时/UTF-8 安全截断/panic 保护
- 可选本地工具包 `tool/local`：`read` / `write` / `edit` / `bash`（工作区路径越界与符号链接逃逸校验，可注入沙箱执行器）
- 人工确认（HITL）：审批策略接口 + 运行快照 + 挂起/恢复（`run.suspended` / `approval.required` / `Resume` / `Discard`），支持 `allow` / `reject` / `always_allow`；恢复时校验快照过期、身份归属与会话历史一致性
- 运行上下文注入：`agent.RunInfoFromContext(ctx)` 提供 RunID / AppName / SessionID / UserID / Step / ToolCallID / Metadata，工具、策略、钩子从 context 获取身份与业务上下文
- 事件流：`run.started`、`message.delta`、`reasoning.delta`、`tool.started`、`tool.finished`、`approval.required`、`run.suspended`、`run.resumed`、`context.policy`、`run.completed`、`run.failed`
- 上下文工程 `contextengine`：token 估算 + Truncate（按条数与 token 预算、避免孤立 tool 消息）/ Offload / Summary 策略链，可观测策略事件；可选 `contextengine/tiktoken` 基于 `tiktoken-go/tokenizer` 精确计数（`tiktoken.New(modelName)`，未知模型回退 `cl100k_base`，可注入 `Engine.Counter` 或 `model.TokenTailorConfig.Counter`）
- 会话与状态 `session`：事件持久化（`message` 事件 → 对话历史）、State 键值、内存实现
- 记忆 `memory`：Add/Search/Preload/Clear + `EnqueueAutoExtract` 扩展点 + 基于上下文的 `memory_search` / `memory_save` 工具，内存实现
- 产物 `artifact`：按会话版本化保存，内存实现
- 技能 `skill`：`SKILL.md` + 可选辅助文档、启动校验；技能索引按当前请求相关性排序并支持数量上限；`load_skill` 渐进加载（支持文档选择与全量加载）；加载状态写入会话状态并在后续请求注入正文，支持 `once` / `turn`（默认）/ `session` 生命周期、`MaxLoadedSkills` 上限、运行前 `SkillLoads` 预加载，以及正文材料化到工具结果（历史缺失时自动回退 system prompt）
- 工具状态扩展：可选实现 `tool.StateDeltaProvider`，在工具执行成功后声明会话状态变更
- 监控遥测 `telemetry`：`Recorder` 接口 + `Plugin`（接入 Runner 插件钩子）+ `InMemoryRecorder` 指标聚合（运行/模型/工具次数、错误、耗时、TTFT、token 用量）+ `ErrorKind` 错误分类；Hook 信息补充耗时、首 token 延迟、运行 outcome/usage/步骤数
- 可选 `telemetry/otel`：基于 OpenTelemetry API 生成 `invoke_agent` / `chat` / `execute_tool` span（含父子关系、GenAI 语义属性、错误状态）与指标 `agent.run.count`、`agent.run.duration`、`agent.errors`、`gen_ai.client.operation.duration`、`gen_ai.client.token.usage`、`gen_ai.server.time_to_first_token`、`agent.tool.duration`；Provider 与 exporter 由业务初始化
- 生命周期钩子与插件：`plugin.Hooks`（Run / Model / Tool 前后回调，`BeforeTool` 可改写参数或直接返回自定义结果跳过执行，`AfterTool` 可覆盖结果；钩子 panic 自动恢复，Before 钩子 panic 转为 `run.failed`，After 钩子 panic 不影响结果）+ 具名 `plugin.Plugin` 注册（`WithPlugin`、`Registry`、可选 `Closer`）
- 测试辅助 `modelmock`：脚本化模型，支持阻塞取消场景

## 不包含（由业务项目或可选适配包实现）

- 存储适配：MySQL / Redis / OSS 等实现 `session.Service`、`memory.Service`、`artifact.Service`、`approval.SnapshotStore`（后续以可选子包或独立适配器仓库提供，核心保持零重依赖）
- 业务领域工具、业务提示词、业务审批策略（默认策略只做到“高风险需确认”，具体规则由业务注入）
- HTTP / SSE 服务端与鉴权（SDK 只输出事件流；业务可自行翻译为 SSE，通用适配可后续以子包提供）
- 监控 exporter / collector / Langfuse 等后端接入（业务初始化 OTel SDK 或自定义 `telemetry.Recorder`，SDK 不绑定具体上报服务）
- Docker / 远程沙箱实现（`tool/local.BashExecutor` 提供扩展接口）
- 并发工具执行、流式工具结果、子 Agent / AgentTool、ToolSet 按技能动态激活、会话摘要持久化与跨会话状态作用域（app/user/session）
- MCP、Graph / 多 Agent 编排、评测流水线、AG-UI / A2A 协议适配、多模型供应商适配（均为后续可选扩展）

## 安装

```bash
go get github.com/why19970628/agent-sdk-go
```

## 快速开始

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
	llm := model.NewOpenAI(model.OpenAIConfig{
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

## 人工确认流程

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
- `always_allow`：写入会话状态 `approval.always_allow`，后续该工具以 `approval.Request.SessionApproved=true` 交给策略判定；默认策略据此放行，业务策略仍可覆盖为拒绝或更严格规则
- `Discard(ctx, runID)`：放弃等待审批的运行并删除快照

恢复时会校验：快照存在且未过期、用户与会话归属匹配、会话历史长度与挂起时一致（避免并发写入后错位恢复）。对应错误：`approval.ErrSnapshotNotFound`、`approval.ErrSnapshotMismatch`、`runner.ErrSessionChanged`、`runner.ErrInvalidRequest`。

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
	// 使用 info.RunID / info.SessionID / info.AppName / info.UserID / info.ToolCallID
	return "...", nil
}
```

### 模型重试

```go
llm = model.NewRetrying(llm, model.RetryConfig{MaxAttempts: 3})
```

仅对可重试错误（5xx、429、网络错误）重试；4xx 与取消/超时不重试；流式调用只重试建流阶段。

### 精确 Token 计数（可选）

```go
import (
	"github.com/why19970628/agent-sdk-go/contextengine/tiktoken"
	"github.com/why19970628/agent-sdk-go/model"
)

counter, err := tiktoken.New("gpt-4o") // 未知模型自动回退 cl100k_base
if err == nil {
	// 注入到自动裁剪包装，或传给 contextengine.Engine.Counter
	llm = model.NewTokenTailored(llm, model.TokenTailorConfig{Counter: counter})
}
```

`counter.CountTokens(msg)` / `counter.CountTokensRange(msgs, start, end)` 可统计消息列表的精确 token 数。

### 本地工具与审批配合示例

```go
localTools, _ := local.NewTools(local.Options{Workspace: "/data/workspaces/s-1"})
a := agent.NewLLMAgent("mechanic",
	agent.WithModel(llm),
	agent.WithTools(localTools...),
)

r, _ := runner.New(
	runner.WithAgent(a),
	runner.WithApprovalPolicy(approval.DefaultPolicy{}), // 高风险默认需确认
	// 业务可自定义策略，例如按角色/工具名放行或拒绝：
	// runner.WithApprovalPolicy(approval.PolicyFunc(func(ctx context.Context, req approval.Request) (approval.Decision, error) { ... })),
	runner.WithSnapshotStore(myRedisSnapshotStore),
)
```

> `local.LocalExecutor` 直接在宿主机执行命令，仅适合开发调试；生产请注入 `BashExecutor` 的沙箱实现（Docker/独立沙箱服务）。

## 包结构

```text
docs/          架构说明、更新记录与 Logo 资源
schema/        消息、工具调用、用量、JSON Schema 辅助
event/         事件类型与事件结构
model/         ChatModel 接口、OpenAI 兼容客户端、Router、重试与故障转移、模型限制与 TokenTailored 裁剪
model/anthropic/ Anthropic Messages API 客户端
model/ollama/  Ollama 原生 /api/chat 客户端
model/provider/ 统一模型供应商注册与构造工厂
agent/         Agent 接口与 LLMAgent 配置
runner/        ReAct 循环、预算、事件流、审批挂起/恢复、取消
tool/          工具接口、注册表、函数工具
tool/local/    可选本地工具：read/write/edit/bash
approval/      审批策略接口、动作、运行快照与内置内存存储
contextengine/ 上下文策略引擎、Truncate/Offload/Summary、load_storage 工具
contextengine/tiktoken/ 可选 tiktoken token 计数器
session/       会话模型与服务接口（内存实现）
memory/        长期记忆接口（内存实现）
artifact/      版本化产物接口（内存实现）
skill/         SKILL.md 技能仓库与 load_skill 工具
telemetry/     监控接口、内存聚合与监控插件
telemetry/otel/ 可选 OpenTelemetry span / metrics 适配
plugin/        生命周期钩子
modelmock/     脚本化模型（测试/评测）
```

## 设计要点

- **工具接口与模型 SDK 解耦**：统一 `schema.Message`，工具 `Invoke` 只拿 `ctx + JSON args`，身份与运行信息必须从 context 获取，禁止模型参数传 uid。
- **审批机制与策略分离**：SDK 提供快照、挂起/恢复和事件；哪些工具需要审批、按什么角色放行由业务 `Policy` 决定。
- **失败不污染会话**：一轮运行的消息先留在内存，成功完成才以 `message` 事件提交到 Session；挂起/取消/失败不会留下半截对话。
- **安全的默认值**：未知工具/不可调用工具返回错误结果；工具 panic 捕获；工具超时；结果长度截断；快照身份校验。
- **可替换存储**：`session.Service`、`memory.Service`、`artifact.Service`、`approval.SnapshotStore` 均为接口，业务侧可接 MySQL/Redis/OSS。

## 已知边界与后续计划

- Session 同一会话并发运行未加分布式锁，由业务层按需保证串行；Resume 已校验会话历史长度防止错位恢复。
- `always_allow` 由 Runner 读写 Session `State` 的 `approval.always_allow` 键，并以 `SessionApproved` 传给策略；业务可覆盖策略语义。
- 并行工具执行、流式工具、ToolSet 动态激活、MCP、Docker/远程沙箱实现、评测用例集、AG-UI/A2A 适配为后续迭代项。
- 监控默认不采集 prompt / 参数等敏感内容，仅记录结构化元信息；如需完整调用内容审计由业务插件自行实现。
- SDK 不内置模型定价与账单计费功能，仅提供标准化 token usage（含缓存/推理 token）；定价表、余额扣减、账单归集由业务侧实现。
- 挂起运行时快照与会话提交非事务，极端崩溃场景由业务存储实现保证快照可靠性（TTL + 状态机）。

## 测试

```bash
gofmt -l .
go vet ./...
go test ./...
```
