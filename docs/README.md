# agent-sdk-go 文档

本目录保存项目的架构说明与更新记录，**每次功能性更新都需要同步更新 [`changelog.md`](./changelog.md)**。

## 文档索引

| 文档 | 说明 |
| --- | --- |
| [README.md](../README.md) | 英文项目说明（快速开始、核心特性、架构概览） |
| [README.zh_CN.md](../README.zh_CN.md) | 中文项目说明 |
| [architecture.md](./architecture.md) | 整体架构、核心分层、运行流程、审批/技能/上下文/监控/多模型设计、扩展点与边界 |
| [changelog.md](./changelog.md) | 版本更新记录（Keep a Changelog 风格） |
| [assets/logo.svg](./assets/logo.svg) | 项目 Logo |

## 维护约定

1. **新增或修改功能**时，在 `changelog.md` 的 `[Unreleased]` 下按 `Added / Changed / Fixed / Deprecated / Removed / Security` 分类记录。
2. **涉及架构、模块边界、核心流程或新增扩展点的变更**，同步更新 `architecture.md` 对应章节。
3. 发布版本时，将 `[Unreleased]` 内容移动到新的版本号小节，并标注日期。
4. 变更记录只写结论与影响，不粘贴大段实现代码。
