# 更新记录

本文件记录 `agent-sdk-go` 的所有重要变更。

格式参考 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/)，版本号遵循语义化版本。
**每次功能性更新都需要在此补充记录**：未发布内容先写入 `[Unreleased]`，发版时移动到对应版本号。

## [Unreleased]

### Added
- 新增 `docs/` 文档目录：架构说明、更新记录与项目 Logo。
- README 增加项目 Logo、文档入口与维护说明。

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
