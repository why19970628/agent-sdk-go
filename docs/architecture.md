# 架构说明

`agent-sdk-go` 是一个通用、轻量的 Go Agent SDK：核心包零第三方依赖，业务通过接口注入模型、工具、审批策略、存储与监控实现。SDK 不包含任何具体业务领域逻辑。

## 1. 总体分层

```text
┌──────────────────────────────────────────────────────────────┐
│                         业务侧服务                             │
│  领域工具 / 业务 Prompt / 审批策略 / 存储适配 / HTTP·SSE 接口     │
└──────────────────────────────┬───────────────────────────────┘
                               │ 依赖注入
┌──────────────────────────────▼───────────────────────────────┐
│                         Runner 运行时                          │
│  ReAct Loop · 预算与超时 · 事件流 · 审批挂起/恢复 · 状态持久化     │
└───────┬───────────────┬──────────────┬───────────────┬────────┘
        │               │              │               │
   ┌────▼────┐    ┌─────▼─────┐   ┌────▼────┐    ┌─────▼─────┐
   │  Agent  │    │   Tool    │   │ Context │    │  Plugin   │
   │  模型配置 │    │ 注册表/执行 │   │ Engine  │    │  Hooks/插件│
   └────┬────┘    └─────┬─────┘   └────┬────┘    └─────┬─────┘
        │               │              │               │
   ┌────▼────┐    ┌─────▼─────┐   ┌────▼────┐    ┌─────▼─────┐
   │  Model  │    │ Approval  │   │ Session │    │ Telemetry │
   │ 多供应商/ │    │ 策略/快照  │   │ Memory  │    │ 内存/OTel │
   │ 路由/容错 │    │           │   │ Artifact│    │           │
   └─────────┘    └───────────┘   └─────────┘    └───────────┘
```

## 2. 包职责

| 包 | 职责 |
| --- | --- |
| `schema` | 统一消息、工具调用、用量 `Usage`、工具参数 Schema |
| `event` | 运行事件协议：delta、工具、审批、挂起/恢复、完成/失败 |
| `model` | `ChatModel` 接口、OpenAI 兼容客户端、路由 `Router`、`APIError`、重试 `RetryModel`、故障转移 `FallbackModel`、模型上下文限制 `limits`、token 裁剪包装 `TokenTailored` |
| `model/anthropic` | Anthropic Messages API 客户端（文本/thinking/工具调用/SSE/缓存 token） |
| `model/ollama` | Ollama 原生 `/api/chat` 客户端（NDJSON 流式、thinking、工具调用与 usage） |
| `model/provider` | 模型供应商注册表与统一构造工厂（`openai` / `openai-compatible` / `anthropic` / `ollama`，支持 `Register` 扩展） |
| `agent` | Agent 接口、`LLMAgent`、生成参数；`RunInfo` 通过 context 传递身份与 Metadata |
| `runner` | ReAct 运行循环、预算、审批挂起恢复、会话提交、技能状态管理 |
| `tool` | `Tool` / `InvokableTool` / `ToolSet` / `Registry` / `FuncTool` / `StateDeltaProvider` |
| `tool/local` | 可选本地文件与 bash 工具（带工作区越界校验） |
| `approval` | 审批策略 `Policy`、动作、运行快照 `RunSnapshot`、`SnapshotStore` 与内存实现 |
| `contextengine` | 上下文预算与策略链：截断、卸载读取、摘要 |
| `contextengine/tiktoken` | 可选 tiktoken token 计数器（实现 `contextengine.TokenCounter`，未知模型回退 cl100k_base） |
| `session` | 会话、事件历史、`State`、`Service` 与内存实现 |
| `memory` | 长期记忆接口、内存实现与记忆工具 |
| `artifact` | 版本化产物接口与内存实现 |
| `skill` | `SKILL.md` + 文档仓库、索引渲染、加载状态与 `load_skill` 工具 |
| `planner` | 可插拔规划器接口与默认 ReAct 规划器 |
| `plugin` | 生命周期钩子 `Hooks`、具名 `Plugin`/`Registry`/`Closer` |
| `telemetry` | 无依赖监控接口、内存聚合 `InMemoryRecorder`、监控插件 |
| `telemetry/otel` | 可选 OpenTelemetry span / metrics 适配 |
| `modelmock` | 测试用脚本化模型 |

## 3. 一次运行的生命周期

```text
Run(req)
  → 校验参数、创建 RunID、注册 active run / cancel
  → BeforeRun hooks
  → 获取 Session、初始化技能与状态
  → 预加载 SkillLoads / turn 模式清理旧技能状态
  → ReAct Loop（最多 MaxSteps）:
      1. Build system prompt：
         Agent Instruction + 技能索引（相关性排序/截断）+ 已加载技能正文/文档 + 预加载记忆
      2. ContextEngine 裁剪历史与可用上下文
      3. 调用模型（流式）：
         Messages + Tools + GenerationConfig + Planner 指令
         → 模型流式片段 → message.delta / reasoning.delta 事件
      4. 若存在工具调用：
         - 参数 JSON 修复与大小校验
         - BeforeTool 钩子（可改写参数或短路返回）
         - 审批策略 Policy 决策：
             Allow → 执行
             RequireApproval → 保存 RunSnapshot，发出 approval.required / run.suspended，结束本次运行
             Deny → 返回拒绝结果
         - 工具执行（超时、panic 保护、状态增量 StateDelta）
         - AfterTool 钩子（可覆盖结果）
         - 结果截断与工具消息回填，发出 tool.finished 事件
      5. 无工具调用 → 结束循环
  → 达到 MaxSteps 时：若配置 FinalizationInstruction，追加一次无工具收尾回答
  → finishLoop:
      - 持久化状态变更
      - 成功时提交本轮消息到 Session（失败/取消/挂起不污染历史）
      - 发出 run.completed / run.failed
      - AfterRun hooks（填充 outcome、步骤数、耗时、usage）
```

### 审批挂起与恢复

- 挂起时保存 `approval.RunSnapshot`：运行身份、HistoryLen、已含助手工具调用的消息、待执行工具、审批目标、Metadata 与过期时间。
- 恢复 `Resume(ctx, ResumeRequest)` 时校验：快照存在且未过期、App/Session/User/RunID 归属一致、当前会话历史长度与快照一致。
- `always_allow` 写入 Session State 的 `approval.always_allow`，策略仍会参与每次决策，通过 `Request.SessionApproved` 感知，避免绕过策略。
- 会话失败/取消/挂起均不提交消息；恢复成功后才提交完整本轮对话。

## 4. 核心扩展点

### 模型层
- `ChatModel`：自定义模型只需实现 `Generate` 与 `Stream`。
- 内置 OpenAI 兼容客户端、Anthropic 客户端与 Ollama 原生客户端；`model/provider` 统一按供应商名创建模型并支持可选重试包装与自定义供应商注册；`model.Router` 按请求模型名路由到多个供应商/模型；`FallbackModel` 支持生成与流式（首片段前）故障转移；`RetryModel` 处理可重试错误。
- `schema.Usage` 包含输入/输出/总 token，以及缓存读、缓存写、推理 token，供业务侧计费与成本分析。
- 模型限制与 token 预算：`model/limits.go` 内置常见模型上下文窗口与最大输出表，支持自定义注册（`RegisterContextWindow` / `RegisterMaxOutputTokens`）与最长前缀解析；提供 `ClampMaxTokens` 与输入/输出 token 预算计算公式（协议开销、输出预留、安全余量与输入下限）。OpenAI 与 Anthropic 客户端构建请求时自动钳制 `MaxTokens`。
- 自动裁剪包装：`model.NewTokenTailored(inner, TokenTailorConfig)` 在 `Generate` / `Stream` 前按模型窗口计算输入预算，调用 `contextengine.TrimMessages` 保留 system 与最近消息并跳过孤立 tool 消息，同时钳制 `MaxTokens`；可通过 `OnTailored` 观测裁剪前后消息条数。

### 工具与审批
- 工具只接收 `ctx` 与 JSON 参数；身份、用户、租户等必须从 `agent.RunInfoFromContext(ctx)` 获取，禁止由模型参数传递。
- 可选实现 `tool.InvokableTool` 与 `tool.StateDeltaProvider`（声明工具执行成功后的会话状态变更）。
- 审批策略由业务实现 `approval.Policy`，SDK 提供默认策略：高风险且未在会话内 `always_allow` 时要求审批。

### 上下文工程
- `contextengine.Engine` 由策略链组成：`TruncatePolicy`（按条数与 token 预算裁剪，跳过孤立 tool 消息）、`OffloadPolicy` + `OffloadStore`、`SummaryPolicy`。
- 裁剪基础能力以公开函数 `contextengine.CountMessages` / `TrimMessages` 暴露，模型层 `TokenTailored` 与业务侧可复用同一套 token 估算与裁剪逻辑。
- 默认使用无依赖的 `HeuristicCounter`；需要精确计数时可引入可选包 `contextengine/tiktoken`（`tiktoken.New(modelName)`），实现 `contextengine.TokenCounter` 并注入 `Engine.Counter` 或 `model.TokenTailorConfig.Counter`。
- 每次模型请求前重新构建上下文并产生 `context.policy` 事件，便于观测裁剪行为。

### 技能系统
- 技能以 `<dir>/<name>/SKILL.md` 定义，可附带辅助文档；目录索引常驻 system prompt，正文按需通过 `load_skill` 加载。
- 加载状态持久化到 `session.State`（键前缀 `skill.loaded/`、`skill.docs/`，按 Agent 作用域隔离），支持 `once` / `turn` / `session` 生命周期、加载数量上限与预加载 `SkillLoads`。
- 默认把已加载正文注入 system prompt；可切换为材料化到工具结果以稳定 system prompt（利于缓存），历史缺少对应工具结果时自动回退。

### 插件与监控
- `plugin.Hooks` 提供 Run / Model / Tool 前后钩子，After 钩子可读取耗时、TTFT、outcome、usage 等字段；钩子 panic 会被 Runner 捕获，Before 钩子 panic 转为错误并结束运行（`run.failed`），After 钩子 panic 被忽略不影响结果。
- 监控通过 `telemetry.Plugin` 将钩子转换为 `Recorder` 记录；`InMemoryRecorder` 适合单机/测试，`telemetry/otel` 输出 span 与指标，Provider/exporter 由业务初始化。
- 默认不采集 prompt 或工具参数，避免泄露敏感信息。

### 状态与存储
- `session.Service`、`memory.Service`、`artifact.Service`、`approval.SnapshotStore` 均为接口；SDK 提供内存实现，业务可替换为 MySQL/Redis/OSS 等。
- 运行/记忆/产物/会话均按 `AppName` 命名空间隔离，支持多业务共用。

## 5. 目录结构

```text
agent-sdk-go/
├── docs/                 架构文档、更新记录与资源
├── schema/               统一数据结构与用量
├── event/                事件定义
├── model/                模型抽象、OpenAI 兼容、Router、重试/故障转移
│   ├── anthropic/        Anthropic 客户端
│   ├── ollama/           Ollama 原生客户端
│   └── provider/         模型供应商注册与工厂
├── agent/                Agent 与运行身份上下文
├── runner/               ReAct 循环、审批恢复、技能状态
├── tool/                 工具协议与注册表
│   └── local/            本地工具包（可选）
├── approval/             审批策略与快照
├── contextengine/        上下文策略引擎
│   └── tiktoken/         可选 tiktoken token 计数器
├── session/              会话与状态
├── memory/               长期记忆与工具
├── artifact/             版本化产物
├── skill/                技能仓库与渐进式加载
├── planner/              规划器抽象
├── plugin/               生命周期钩子与具名插件
├── telemetry/            监控接口、内存聚合与插件
│   └── otel/             可选 OpenTelemetry 适配
└── modelmock/            脚本化模型
```

## 6. 设计原则与边界

- **通用核心**：SDK 不包含诊断、客服等业务语义；业务工具、Prompt、策略、存储与 HTTP/SSE 服务在业务项目实现。
- **安全默认**：拒绝未知/不可调用工具；工具超时与 panic 捕获；参数/结果限额；挂起快照身份与一致性校验。
- **失败不污染会话**：只有成功完成才提交消息；状态更新只回写本次修改的键。
- **状态可恢复**：审批挂起与跨运行技能状态持久化在 `Session.State`，支持恢复与会话级保留。
- **暂未包含**：并行工具执行、流式工具结果、子 Agent / AgentTool、ToolSet 按技能动态激活、MCP、远程/容器沙箱实现、HTTP/SSE 服务端适配、模型定价计费、具体监控 exporter 后端。
