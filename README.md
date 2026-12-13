# Retain the Word

> 英语单词记忆 App —— 以 **FSRS 记忆调度 + 词元归一生词率 + 画布式阅读** 为核心的单词学习工具。

用户不从 A 背到 Z：每天从词书里随机拿到该学的词，按记忆模型复习，再通过读真实文章把词用起来。

## 核心特性

- **分层随机抽词**：词书按词频分高/中/低频三层，按 5:3:2 层内随机抽取，避免冷僻词劝退
- **FSRS 记忆调度**：冷参数统一启动，数据积累后训练专属权重，复习量更优
- **词关系网络**：每个词自带近义 / 反义 / 形近 / 派生词，学习时即时辨析
- **词元归一生词率**：`running / runs / ran` 全部归为 `run`，阅读前给出「这篇文章适不适合你读」的判断
- **画布式阅读**：Figma 式无限画布，自由高亮 / 便签 / 连线；后期接入 LLM 单句语法拆分

## 服务划分

按域拆成 6 个独立服务，各自拥有数据，跨服务只走 HTTP 接口，**无跨库外键、无跨库 JOIN**。

| 服务 | 目录 | 职责 | 优先级 |
|---|---|---|---|
| 用户服务 | `services/user-service` | 账号、全局设置、FSRS 模型状态 | P0 |
| 单词服务 | `services/word-service` | 词条、词关系、例句、词元归一 | P0 |
| 学习复习服务 | `services/srs-service` | 词书、分层抽词、学习/复习会话、FSRS 调度、生词本 | P0 |
| 阅读服务 | `services/read-service` | 文章、生词率、画布标注 | P0 |
| 训练中心 | `services/train-service` | FSRS 冷参数 + 个性化权重训练（P2） | P2 |
| 统计服务 | `services/stats-service` | 聚合报表，只读 | P1 |

## 文档索引

| 文档 | 说明 |
|---|---|
| [docs/00-PRD.md](docs/00-PRD.md) | 产品需求文档（融合团队 PRD 的定稿版） |
| [docs/01-architecture.md](docs/01-architecture.md) | 服务划分、依赖拓扑、边界红线 |
| [docs/02-api-contract.md](docs/02-api-contract.md) | 跨服务 HTTP 接口契约 |
| [docs/03-db-schema.md](docs/03-db-schema.md) | 数据表设计（6 个库） |
| [docs/04-dev-handbook.md](docs/04-dev-handbook.md) | 后端开发手册（分工、联调顺序、规范） |
| [docs/05-progress.md](docs/05-progress.md) | **进度看板**：谁做到哪了、交汇接口状态、阻塞项 |
| [docs/06-fsrs.md](docs/06-fsrs.md) | FSRS 调度规格：参数集、公式、评分映射、黄金用例 |
| [docs/07-fsrs-architecture.md](docs/07-fsrs-architecture.md) | **FSRS 架构决策**：训练/ compute 分离、单一写者、降级策略 |
| [docs/08-srs-决策与接口增补.md](docs/08-srs-决策与接口增补.md) | srs 侧决策记录（D-1 ~ D-11：分层、次日、降级、批量状态…） |
| [docs/09-前端接口冻结清单.md](docs/09-前端接口冻结清单.md) | 前端可直接照抄的字段文档（示例取自真实调用） |
| [docs/10-记单词代码导读.md](docs/10-记单词代码导读.md) | srs / train 的文件地图与调用链 |
| [docs/12-数据资产与增量导入.md](docs/12-数据资产与增量导入.md) | **数据资产**：池/书/学三层、分层富化、增量管线、待决项 |
| [db/README.md](db/README.md) | 数据库基线、角色与迁移流程 |

## 快速开始

```bash
# 克隆
git clone https://github.com/Taler97/retain-the-word.git
cd retain-the-word

# 各服务独立实现，见 services/<service>/README.md
```

**本机一键起 srs + train（连真库，Windows）**：

```powershell
# 前置：PostgreSQL 已建 svc_srs / svc_train，灌过 db/baseline 与 seeds（步骤见 docs/08 本机落地实录）
powershell -ExecutionPolicy Bypass -File scripts/dev-up.ps1

# 跑一遍完整流程（抽词→学新词→次日到期→复习→记录），会自动建一个干净用户
python scripts/smoke_srs.py --base http://127.0.0.1:8003
```

## 协作

- 团队 2 人，按服务主线分工：见 [docs/04-dev-handbook.md](docs/04-dev-handbook.md) 第 4 节
- 提交规范、分支策略、联调顺序：见 [CONTRIBUTING.md](CONTRIBUTING.md)
