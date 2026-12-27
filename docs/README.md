# Retain the Word · 文档中心

> 面向开发者与贡献者的工程文档入口；面向学习者的产品介绍见 [根目录 README](../README.md)。

> 英语单词记忆 App —— 以 **FSRS 记忆调度 + 词元归一生词率 + 画布式阅读** 为核心的单词学习工具。

## 目录结构

`docs/` 按「现行规范 / 设计稿 / API 快照 / 图片 / 历史归档」分类，新增文档请放到对应目录。

| 目录 | 放什么 | 从这里看起 |
|---|---|---|
| [`core/`](core/) | **现行规范**：产品语义、架构、接口契约、数据库、开发手册、进度、FSRS 与前端接口清单 | [00-PRD](core/00-PRD.md)、[05-progress](core/05-progress.md) |
| [`design/`](design/) | 跨服务设计稿及设计稿模板（已合并的设计基线，是否实现以进度看板和对应实现为准） | [设计稿](#设计稿design) |
| [`api/`](api/README.md) | OpenAPI 快照索引；快照覆盖不完整，字段仍以 [02-api-contract](core/02-api-contract.md) 为准 | [api/README.md](api/README.md) |
| [`img/`](img/) | 文档配图、流程图与产品演示素材 | — |
| [`historyDesign/`](historyDesign/README.md) | 已被取代、已执行或已过期的历史设计；**只用于追溯，不作为现行规范** | [归档索引](historyDesign/README.md) |

## 现行规范（core/）

| 文档 | 说明 |
|---|---|
| [00-PRD.md](core/00-PRD.md) | 产品需求文档（融合团队 PRD 的定稿版） |
| [01-architecture.md](core/01-architecture.md) | 服务划分、依赖拓扑、边界红线 |
| [02-api-contract.md](core/02-api-contract.md) | 跨服务 HTTP 接口契约（字段格式的唯一权威） |
| [03-db-schema.md](core/03-db-schema.md) | 数据表设计 |
| [04-dev-handbook.md](core/04-dev-handbook.md) | 后端开发手册（分工、联调顺序、规范） |
| [05-progress.md](core/05-progress.md) | **进度看板**：谁做到哪了、交汇接口状态、阻塞项 |
| [06-fsrs.md](core/06-fsrs.md) | FSRS 调度规格：参数集、公式、评分映射、黄金用例 |
| [07-fsrs-architecture.md](core/07-fsrs-architecture.md) | **FSRS 架构决策**：训练 / compute 分离、单一写者、降级策略 |
| [09-前端接口冻结清单.md](core/09-前端接口冻结清单.md) | **前端接入索引**：当前可用接口、未交付项与联调限制 |

## 设计稿（design/）

设计稿记录跨服务设计决策；已被取代、已执行或过期的稿件统一移入 [historyDesign/](historyDesign/README.md)。模板：[通用设计稿](design/_模板-设计稿.md)、[服务重写设计稿](design/_模板-服务重写设计稿.md)。

| 文档 | 主题 |
|---|---|
| [21-阅读画布与LLM语法拆分设计稿.md](design/21-阅读画布与LLM语法拆分设计稿.md) | 阅读画布、LLM 语法拆分的分层与数据结构（阅读交互的后续修订见 29） |
| [26-统一学习流程设计稿.md](design/26-统一学习流程设计稿.md) | 统一学习流程 v3：秒了 / 不认识 / 认识、倒计时、单词详情 |
| [27-学习入口频段轻量读取设计稿.md](design/27-学习入口频段轻量读取设计稿.md) | 学习入口按频段轻量读取 |
| [29-阅读页重设计-单图拆句与点词即查.md](design/29-阅读页重设计-单图拆句与点词即查.md) | 阅读页重设计：单图拆句、点词即查（含手机端修订） |
| [30-新用户词汇清单测试设计稿.md](design/30-新用户词汇清单测试设计稿.md) | 新用户词汇清单、跳过词与秒杀名单逐词恢复 |
| [31-生词本接入学习闭环设计稿.md](design/31-生词本接入学习闭环设计稿.md) | 生词本自动成为每日计划的优先新词候选 |
| [32-对外品牌改名-Lword.md](design/32-对外品牌改名-Lword.md) | 对外品牌改名 Retain the Word → Lword（设计已合并，尚未实施） |

## 其他入口

- [OpenAPI 快照](api/README.md) 与 [历史快照归档](api/archive/)
- [数据库基线、角色与迁移流程](../db/README.md)
- [各服务 README 与设计稿](../services/)
- [协作规范](../CONTRIBUTING.md) · [AI agent 规则](../AGENTS.md)

## 核心特性

- **分层随机抽词**：词书按词频分高/中/低频三层，按 5:3:2 层内随机抽取，避免冷僻词劝退
- **FSRS 记忆调度**：冷参数统一启动，数据积累后训练专属权重，复习量更优
- **词关系网络**：每个词自带近义 / 反义 / 形近 / 派生词，学习时即时辨析
- **词元归一生词率**：`running / runs / ran` 全部归为 `run`，阅读前给出「这篇文章适不适合你读」的判断
- **画布式阅读**：Figma 式无限画布，自由高亮 / 便签 / 连线；阅读页的拆句与点词查词设计见 [29](design/29-阅读页重设计-单图拆句与点词即查.md)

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

## 快速开始

当前后端 7 个服务与开发期网关已部署；状态和验收证据看 [05-progress](core/05-progress.md)，字段契约看 [02-api-contract](core/02-api-contract.md)，各服务本地启动见 [services/](../services/) 下各自的 README。

前端开发从 [09-前端接口冻结清单](core/09-前端接口冻结清单.md) 开始：其中列了已上线接口、缺口，以及当前网关的同源/CORS/请求体限制。机器可读快照的覆盖范围见 [api/README.md](api/README.md)。阅读画布与 L2 语法拆分前端见 [Reader 前端（独立前端仓库 reader/）](https://github.com/Taler97/retain-the-word-frontend/tree/main/reader)。

> `scripts/dev-up.ps1` 与 `scripts/smoke_srs.py` 是 v1 Python 过渡期的本地脚本，不再代表当前 Go v2 的启动或冒烟方式；不要按旧脚本判断当前服务能否启动。

## 协作

- 团队 2 人，按服务主线分工：见 [04-dev-handbook](core/04-dev-handbook.md) 第 4 节
- 提交规范、分支策略、联调顺序：见 [CONTRIBUTING.md](../CONTRIBUTING.md)
