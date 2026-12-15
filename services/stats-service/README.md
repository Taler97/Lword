# stats-service

聚合各服务数据生成报表。只读，不写业务数据。

## 技术栈

**Python 3.12**（已定，2026-12-15）：FastAPI + asyncpg；数据库迁移 Alembic。

- 选型理由：只读聚合、报表以及后续负荷预测/模型效果对比属于数据分析场景，Python 的统计与数据处理生态合适，也与 train-service 同属模型数据侧。
- **鉴权**：作为资源服务验证 `auth-service` 签发的 access token；调用各服务内部接口使用带 scope 的 service token。

## 职责
- 今日概览（新学 / 复习 / 正确率 / 用时 / 连续天数 / 完成度）
- 长期学习曲线、掌握度分布、记忆保持率
- 复习负荷预测（未来 7 天到期量）
- 阅读数据（篇数、生词率趋势、查词次数、转化率）
- 模型效果对比（P2）

## 不做
- 不产生任何可写数据
- 不触发任何业务动作
- 不冗余存储原始记录（通过内部接口实时拉，只存聚合快照）

## 目录索引（当前状态）

本服务尚未进入功能开发，仓库里目前只有本 README。落地时按下面的结构建目录，并**在这里逐项写清每个文件的职责**（模板可参考 `services/srs-service/README.md` 的「目录索引」）：

| 路径 | 职责（规划） |
|---|---|
| `app/main.py` | 应用入口：lifespan、异常→统一信封、`/healthz`·`/readyz` |
| `app/api.py` | 路由：今日概览、长期曲线、掌握度分布、复习负荷、阅读统计 |
| `app/service.py` | 聚合编排：实时拉各服务内部接口，必要时落 `daily_snapshots` 快照 |
| `app/clients.py` | 下游：srs（`internal/reviews/export`、状态分页）、read（阅读记录） |
| `app/repo.py` | 参数化 SQL（只读聚合快照；不碰任何服务的业务表） |
| `tests/` | 聚合口径（跨时区日界、去重）的单测 + 真库集成 |

**约束**：只读，不产生可写业务数据、不触发业务动作。

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 7 节。前缀 `/stats`。

## 自有库
`svc_stats`：`daily_snapshots`（P0）、`review_forecast`（P1）、`model_effect_comparison`（P2）。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 6 节。

## P0 交付
- 今日概览（可实时查 srs/read，不必先存快照）
- 基础长期曲线
