# 更新记录

本文件记录 `agent-sdk-go` 的所有重要变更。

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本。
**每次功能性更新都需要在此补充记录**：未发布内容先写入 `[Unreleased]`，发版时移动到对应版本号。

## [Unreleased]

### Added
- 新增 `docs/` 文档目录：架构说明、更新记录与项目 Logo。
- README 增加项目 Logo、文档入口与维护说明。
- 新增 Ollama 原生协议客户端 `model/ollama`：`/api/chat`、NDJSON 流式、thinking、工具调用、usage 与 `OLLAMA_HOST` 默认地址。
- 新增模型供应商工厂 `model/provider`：`provider.Model(providerName, modelName, opts...)`，内置 `openai` / `openai-compatible` / `anthropic` / `ollama`，支持 `Register` 自定义供应商与可选重试包装。
- 补充 Ollama 与 Provider 单元测试及架构/文档更新。
- 新增模型上下文限制与 token 预算（对齐 tRPC-Agent-Go `model/internal` 能力）：`model/limits.go` 内置常见模型上下文窗口/最大输出表，提供 `RegisterContextWindow`、`RegisterMaxOutputTokens`、`LookupContextWindow` / `ResolveContextWindow`、`LookupMaxOutputTokens` / `ResolveMaxOutputTokens`、`ClampMaxTokens`，以及 `CalculateMaxInputTokens` / `CalculateMaxInputTokensWithParams` / `CalculateMaxOutputTokens` / `CalculateMaxOutputTokensWithParams` 预算计算。
- 新增模型请求自动裁剪包装 `model.NewTokenTailored(inner, TokenTailorConfig)`：按模型上下文窗口计算输入预算并裁剪消息（保留 system 与最近消息、跳过孤立 tool 消息），同时自动钳制 `MaxTokens`，支持 `OnTailored` 回调。
- 新增公开上下文裁剪工具 `contextengine.CountMessages` 与 `contextengine.TrimMessages`。
- `model/openai.go` 与 `model/anthropic` 构建请求时自动对 `MaxTokens` 执行 `ClampMaxTokens` 钳制。
- Runner 生命周期钩子增加 panic 恢复：Before 钩子 panic 转为错误并发出 `run.failed`，After 钩子 panic 不影响运行结果。
- 新增可选 token 计数扩展包 `contextengine/tiktoken`（迁移自 tRPC-Agent-Go `model/tiktoken`）：基于 `tiktoken-go/tokenizer` 实现 `contextengine.TokenCounter`，提供 `New`（未知模型回退 `cl100k_base`）、`Count`（编码失败回退启发式估算）、`CountTokens` 与 `CountTokensRange`；可直接注入 `model.TokenTailorConfig.Counter` 或 `contextengine.Engine.Counter` 提升 token 估算精度。
- 重构 `README.md` 为英文主文档，格式参考 tRPC-Agent-Go（居中 Logo、语言切换、徽章、使用场景、核心特性表格、目录、快速开始、架构概览、贡献与致谢），并新增中文版 `README.zh_CN.md`。

### Changed
- `go.mod` 引入可选依赖 `github.com/tiktoken-go/tokenizer v0.7.0`（仅 `contextengine/tiktoken` 使用，核心包保持零第三方依赖）。

## [v0.6] - 2026-12-26

### Added
- 多模型接入：新增 Anthropic Messages API 客户端 `model/anthropic`，支持文本、thinking 推理、工具调用与流式 SSE，映射缓存 token 用量。
- 模型路由 `model.NewRouter`：按 `GenerationConfig.Model` 路由到不同模型或供应商，并自动替换为上游真实模型名。
- `schema.Usage` 增加 `CachedTokens`、`CacheCreationTokens`、`ReasoningTokens` 字段，并同步解析 OpenAI 兼容响应与累计逻辑。
- 文档补充说明：SDK 不内置定价/计费，业务基于 `Usage` 自行核算。

### Changed
- `model.FallbackModel` 流式故障转移增强：首个有效内容/推理/工具片段前的读取失败会继续切换备用模型；已输出片段后中途失败不再切换。
- `RetryModel` 与 `FallbackModel` 透传 `ModelName()`。

## [v0.5] - 2026-12-26

### Added
- 监控遥测包 `telemetry`：`Recorder`、`NoopRecorder`、`Closer`、`ErrorKind` 错误分类。
- `InMemoryRecorder`：线程安全聚合运行/模型/工具指标（次数、错误、耗时、TTFT、token 用量）。
- `telemetry.NewPlugin`：将 Runner 钩子转换为监控记录，支持插件关闭时释放资源。
- 可选 OpenTelemetry 适配 `telemetry/otel`：生成 `invoke_agent` / `chat` / `execute_tool` span 与指标（`agent.run.count`、`agent.run.duration`、`agent.errors`、`gen_ai.client.operation.duration`、`gen_ai.client.token.usage`、`gen_ai.server.time_to_first_token`、`agent.tool.duration`）。
- 插件钩子信息补充耗时、首 token 延迟、运行 outcome / 步骤数 / 工具调用次数 / token 用量，以及 AgentName。

### Changed
- `go.mod` 引入 OpenTelemetry v1.29.0 API/SDK（仅可选 `telemetry/otel` 使用，核心包零第三方依赖）。

## [v0.4] - 2026-12-26

### Added
- 技能渐进式加载：`SKILL.md` 支持同目录辅助文档 `Docs`，`FSRepository` 自动扫描并校验。
- 技能索引按当前请求相关性排序、给出最相关技能推荐，并支持 `WithMaxOverviewSkills` 截断。
- `load_skill` 支持 `name`（兼容 `skill` 别名）、`docs`、`include_all_docs`，并可通过 `StateDeltaProvider` 写入会话状态。
- 技能加载生命周期：`once` / `turn`（默认）/ `session`；`WithSkillLoadMode` 配置。
- 加载状态持久化到 `session.State`，后续请求自动注入已加载正文与文档；支持 `WithMaxLoadedSkills` 淘汰与 `RunRequest.SkillLoads` 预加载。
- `WithSkillsLoadedContentInToolResults`：正文材料化到工具结果，历史缺失时自动回退到 system prompt。
- 通用工具状态扩展接口 `tool.StateDeltaProvider`。

## [v0.3] - 2026-12-26

### Added
- 可插拔规划器 `planner`：`Planner`、`ReactPlanner`、`FuncPlanner`，Runner 支持 `WithPlanner`。
- 具名插件机制 `plugin.Plugin`、`plugin.Registry`、`plugin.Closer`，Runner 支持 `WithPlugin` 并在关闭时释放插件资源。
- 达到最大推理轮次后的收尾回答：`Config.FinalizationInstruction` 追加一次无工具调用。
- 工具参数修复：自动处理空参数、Markdown 代码围栏、JSON 前后夹杂说明文字。
- 静态工具集注册：`WithToolSets`。
- 模型故障转移：`model.NewFallback`。
- 业务上下文 `Metadata` 全链路透传：RunRequest → RunInfo → 工具/策略/钩子 → 审批快照 → Resume。

### Changed
- README 通用化，移除诊断业务示例，明确通用 SDK 定位与边界。

## [v0.2] - 2026-12-26

### Added
- 运行身份上下文：`agent.RunInfo` 通过 context 传递给工具、策略与钩子，身份信息禁止从模型参数获取。
- 模型错误结构化 `model.APIError` 与可选重试包装 `model.NewRetrying`（仅重试 429/5xx/网络错误）。
- 审批挂起前校验：快照过期、身份归属、会话历史长度一致性校验。
- 工具执行护栏顺序调整：参数校验 → BeforeTool（可改写参数/短路）→ 审批策略 → 执行（超时/panic 保护）→ AfterTool → 截断。
- `always_allow` 写入 Session State 并继续通过策略决策，不再直接绕过策略。
- 工具参数与结果大小限制、UTF-8 安全截断、Runner `Close` 等待运行收尾、支持 `Discard` 挂起运行。
- 上下文 `TruncatePolicy` 修复 token 预算裁剪与孤立 tool 消息跳过。
- `memory_search` / `memory_save` 记忆工具与生成参数透传。
- 单元测试补齐。

## [v0.1] - 2026-12-26

### Added
- 初始化 `agent-sdk-go` 通用 Go Agent SDK（module `github.com/why19970628/agent-sdk-go`，Go 1.24）。
- 基础类型 `schema`、事件协议 `event`、`ChatModel` 抽象与 OpenAI 兼容流式客户端。
- 工具抽象 `tool`、注册表与可选本地工具包 `tool/local`。
- 审批 `approval`、上下文策略 `contextengine`、会话 `session`、记忆 `memory`、产物 `artifact`、技能 `skill` 基础能力。
- Runner ReAct 循环、审批中断/恢复、取消、事件流。
- `modelmock` 脚本化模型与基础单元测试。
