# Retain the Word · 工程 README

> 面向开发者与贡献者的工程入口；面向学习者的产品介绍见 [根目录 README](../README.md)。

> 英语单词记忆 App —— 以 **FSRS 记忆调度 + 词元归一生词率 + 画布式阅读** 为核心的单词学习工具。

用户不从 A 背到 Z：每天从词书里随机拿到该学的词，按记忆模型复习，再通过读真实文章把词用起来。

## 核心特性

- **分层随机抽词**：词书按词频分高/中/低频三层，按 5:3:2 层内随机抽取，避免冷僻词劝退
- **FSRS 记忆调度**：冷参数统一启动，数据积累后训练专属权重，复习量更优
- **词关系网络**：每个词自带近义 / 反义 / 形近 / 派生词，学习时即时辨析
- **词元归一生词率**：`running / runs / ran` 全部归为 `run`，阅读前给出「这篇文章适不适合你读」的判断
- **画布式阅读**：Figma 式无限画布，自由高亮 / 便签 / 连线；后期接入 LLM 单句语法拆分

## 服务划分

按域拆成 7 个独立服务，各自拥有数据，跨服务只走 HTTP 接口，**无跨库外键、无跨库 JOIN**。

| 服务 | 目录 | 职责 | 优先级 |
|---|---|---|---|
| 鉴权服务 | `services/auth-service` | 账号、登录、token 签发/校验、service token | P0 |
| 用户服务 | `services/user-service` | 用户设置、FSRS 模型状态 | P0 |
| 单词服务 | `services/word-service` | 词条、词关系、例句、词元归一 | P0 |
| 学习复习服务 | `services/srs-service` | 词书、分层抽词、学习/复习会话、FSRS 调度、生词本 | P0 |
| 阅读服务 | `services/read-service` | 文章、生词率、画布标注 | P0 |
| 训练服务 | `services/train-service` | FSRS 计算、参数管理、模型导入/切换 | P0 |
| 统计服务 | `services/stats-service` | 实时聚合报表，只读 | P0 已上线（today/learning curve） |

## 文档索引

> 已被取代、已执行或已过期的历史设计统一保存在 [docs/historyDesign/](historyDesign/README.md)，仅用于追溯，不当作现行规范。

| 文档 | 说明 |
|---|---|
| [docs/historyDesign/](historyDesign/README.md) | **历史设计归档索引**：已归档的设计、实施记录及原因 |
| [技术栈选定.md（已归档）](historyDesign/技术栈选定.md) | 2026-12-15 的总体架构与技术选型报告；仅供追溯，现状见进度看板和服务 README |
| [docs/00-PRD.md](00-PRD.md) | 产品需求文档（融合团队 PRD 的定稿版） |
| [docs/01-architecture.md](01-architecture.md) | 服务划分、依赖拓扑、边界红线 |
| [docs/02-api-contract.md](02-api-contract.md) | 跨服务 HTTP 接口契约 |
| [docs/03-db-schema.md](03-db-schema.md) | 数据表设计 |
| [docs/04-dev-handbook.md](04-dev-handbook.md) | 后端开发手册（分工、联调顺序、规范） |
| [docs/05-progress.md](05-progress.md) | **进度看板**：谁做到哪了、交汇接口状态、阻塞项 |
| [docs/06-fsrs.md](06-fsrs.md) | FSRS 调度规格：参数集、公式、评分映射、黄金用例 |
| [docs/07-fsrs-architecture.md](07-fsrs-architecture.md) | **FSRS 架构决策**：训练/ compute 分离、单一写者、降级策略 |
| [docs/09-前端接口冻结清单.md](09-前端接口冻结清单.md) | **前端接入索引**：当前可用接口、未交付项与联调限制 |
| [docs/api/README.md](api/README.md) | OpenAPI 快照索引：哪些现行、哪些已归档（字段仍以 docs/02 为准） |
| [db/README.md](../db/README.md) | 数据库基线、角色与迁移流程 |

## 快速开始

当前后端 7 个服务与开发期网关已部署；状态和验收证据看 [docs/05-progress.md](05-progress.md)，字段契约看 [docs/02-api-contract.md](02-api-contract.md)，各服务本地启动见 [services/](../services/) 下各自的 README。

前端开发从 [docs/09-前端接口冻结清单.md](09-前端接口冻结清单.md) 开始：其中列了已上线接口、缺口，以及当前网关的同源/CORS/请求体限制。机器可读快照的覆盖范围见 [docs/api/README.md](api/README.md)。阅读画布与 L2 语法拆分前端见 [Reader 前端（独立前端仓库 reader/）](https://github.com/Taler97/retain-the-word-frontend/tree/main/reader)。

> `scripts/dev-up.ps1` 与 `scripts/smoke_srs.py` 是 v1 Python 过渡期的本地脚本，不再代表当前 Go v2 的启动或冒烟方式；不要按旧脚本判断当前服务能否启动。

## 协作

- 团队 2 人，按服务主线分工：见 [docs/04-dev-handbook.md](04-dev-handbook.md) 第 4 节
- 提交规范、分支策略、联调顺序：见 [CONTRIBUTING.md](../CONTRIBUTING.md)
