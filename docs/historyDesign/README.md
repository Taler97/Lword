# historyDesign · 历史设计归档

> 归档日期：2026-12-28。收录已被取代、已执行、已实现并部署或已过期的早期设计、实施与交付记录。
> **这里只用于追溯，不代表当前状态，也不作为实现或评审依据。** 现行口径先看 [工程文档索引](../README.md)、[进度看板](../core/05-progress.md)，接口字段以 [API 契约](../core/02-api-contract.md) 和各服务 `README.md` / `API.md` 为准。原文中的当时状态和结论予以保留。

## 已被取代或已过期的设计

| 文档 | 归档原因 |
|---|---|
| [08-srs-决策与接口增补.md](08-srs-决策与接口增补.md) | SRS v1 时期的决策与接口增补，已随 v2 重写退役 |
| [10-记单词代码导读.md](10-记单词代码导读.md) | v1 Python 实现的代码导读；对应实现已删除 |
| [15-v2-跨库改造.md](15-v2-跨库改造.md) | v2 初期的跨库改造方案，已由后续 user-service v2 落地取代 |
| [20-学习流程设计稿.md](20-学习流程设计稿.md) | 学习流程 v2 设计稿，已被 [统一学习流程 v3](../design/26-统一学习流程设计稿.md) 取代；同目录保留 [HTML 流程骨架](20-学习流程骨架/index.html) 与 [流程总览 SVG](img/20-study-flow.svg) |
| [22-v2学习流程-后端落地设计稿.md](22-v2学习流程-后端落地设计稿.md) | v2 后端落地设计，流程已改为 [统一学习流程 v3](../design/26-统一学习流程设计稿.md) |
| [22-阅读画布与语法拆分实施设计稿.md](22-阅读画布与语法拆分实施设计稿.md) | 只做过本地评审、未进入主线的早期阅读画布草案；后续主线见 [阅读页重设计](../design/29-阅读页重设计-单图拆句与点词即查.md) |
| [25-秒了-设计稿.md](25-秒了-设计稿.md) | 新词「秒了」的独立交互设计，已被 v3 统一流程取代 |
| [技术栈选定.md](技术栈选定.md) | 2026-12-15 的总体架构与技术选型报告；服务实现与进度已有变化，仅保留选型背景，现状以 [进度看板](../core/05-progress.md) 与服务 README 为准 |

## 已执行的实施记录

| 文档 | 归档原因 |
|---|---|
| [14-数据库设计v2.md](14-数据库设计v2.md) | v2 数据层设计已实施；现行表定义见 [docs/03](../core/03-db-schema.md) |
| [14-附录-100词样本.md](14-附录-100词样本.md) | 数据层 v2 的样本附录，随主文档归档 |
| [16-数据装载决策.md](16-数据装载决策.md) | 已执行的数据装载决策 |
| [17-WordNet数据装载.md](17-WordNet数据装载.md) | WordNet 数据装载记录，已执行 |
| [18-Tatoeba例句补充.md](18-Tatoeba例句补充.md) | Tatoeba 例句补充记录，已执行 |
| [19-词根数据装载.md](19-词根数据装载.md) | 词根数据装载记录，已执行 |
| [23-后端上线变更审批单-74-76.md](23-后端上线变更审批单-74-76.md) | PR 74–76 的后端上线审批单，当次变更已执行 |
| [24-后端审查1-10-12号修复设计稿.md](24-后端审查1-10-12号修复设计稿.md) | 1/10/12 号审查问题的修复设计，已实现并随 PR #90 合并 |

## 已实现的历史服务设计

这些是服务早期的重写或设计记录；当前实现边界、接口和状态以对应服务文档为准。

| 文档 | 现行入口 |
|---|---|
| [独立鉴权服务详细设计](services/auth-service/design/独立鉴权服务详细设计.md) | [auth-service README](../../services/auth-service/README.md) |
| [阅读服务-后端设计稿](services/read-service/design/阅读服务-后端设计稿.md) | [read-service README](../../services/read-service/README.md) |
| [语法解析-Qwen适配设计稿](services/read-service/design/语法解析-Qwen适配设计稿.md) | [read-service README](../../services/read-service/README.md)（已上线并完成真实千问验收） |
| [srs-notebook-设计稿](services/srs-service/design/srs-notebook-设计稿.md) | [srs-service README](../../services/srs-service/README.md) |
| [srs-service-v2重写设计稿](services/srs-service/design/srs-service-v2重写设计稿.md) | [srs-service README](../../services/srs-service/README.md) |
| [stats-service-设计稿](services/stats-service/design/stats-service-设计稿.md) | [stats-service README](../../services/stats-service/README.md) |
| [user-service-v2重写设计稿](services/user-service/design/user-service-v2重写设计稿.md) | [user-service README](../../services/user-service/README.md) |
| [词汇服务-后端设计稿](services/word-service/design/词汇服务-后端设计稿.md) | [word-service README](../../services/word-service/README.md)（早期草案，未作为现行口径） |

## 使用提示

- 查当前进度、阻塞和上线证据看 [docs/core/05-progress.md](../core/05-progress.md)；接口字段只认 [docs/core/02-api-contract.md](../core/02-api-contract.md)。
- 本目录内的相对链接已随移动更新；旧 commit 或外部链接若仍指向原路径，可按同名文件在这里找到。
- 归档不是删除。仍有现行约束或尚未实现的设计留在原位置，不在此目录。
