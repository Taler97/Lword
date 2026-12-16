# stats-service

> 2026-12-16：**P0 设计待评审，尚未进入代码实现**。完整 API、指标口径、取数算法和库边界以 [stats-service 设计稿](design/stats-service-设计稿.md) 与 [API 契约 §7](../../docs/02-api-contract.md) 为准；本文件只索引职责和当前范围。

聚合学习数据生成报表。**只读派生视图**：不写业务数据、不触发业务动作；P0 只从 SRS 现有内部接口实时聚合，不存原始数据也不写自己的快照表。

## 技术栈

**Python 3.12**（已定，2026-12-15）：FastAPI + asyncpg；数据库迁移 Alembic。

- 选型理由：只读聚合、报表以及后续数据分析，Python 的统计与数据处理生态合适，也与 train-service 同属模型数据侧。
- **鉴权**：作为资源服务验证 `auth-service` 签发的 access token；用户 id 只取数字 `sub`，不接受 `X-User-Id`；调用 SRS 内部接口使用 `stats-service` 自己的 service token。

## P0 范围（设计待评审）

- `GET /stats/today`：`new_learned`、`reviewed_count`、`correct_rate`、`streak_days`、`mastered_count`。
- `GET /stats/learning/curve?days=30`：连续本地日的 `new_learned/reviewed_count/correct_rate` 曲线 + 当前 `mastery_distribution`。
- `X-User-TZ` 可选，缺失/非法回落 `STATS_DEFAULT_TZ`（默认 `Asia/Shanghai`）；本地日界按 IANA 时区换算 UTC。
- 数据源：`GET /srs/internal/reviews/export`（scope `srs:reviews:export`）和 `POST /srs/internal/states/batch`（scope `srs:states:read`）；无新增上游接口、不直连 `svc_srs`。
- 首次学习与复习分开：`reviewed_count` 不含首次自评；`correct_rate` 只对非首次复习、`hard/good/easy` 计对，空分母返回 `null`。

## 未交付 / 阻塞

- `/stats/review/forecast`：P1 字段已定，P0 不实现；后续从 SRS 当前 `next_review_at` 实时算 7 个本地日 bucket，不建表。
- `/stats/reading`：⛔ read 尚未写 `reading_logs` 且无内部聚合接口；不冻结字段、不注册路由，不用估算分钟数或 0 冒充。
- `/stats/model/effect`：⛔ P2；SRS export 无 `degraded` 标识、`fsrs_version` 恒 null、个性化模型未启用；等上下游补齐再设计。
- 不再提供 `study_minutes`、完成度、记忆保持率、阅读篇数/平均生词率字段：没有打点或公式，不以 0 填充。

## 不做什么

- 不写任何业务服务的库，不跨库直连；不触发复习、抽词、调度等业务动作。
- 不复制原始复习/词条/阅读记录；P0 不写 `daily_snapshots` 或任何自建报表快照。
- 不使用已 deprecated 的 `GET /srs/internal/states/{user_id}`，不把 mock 或旧快照当结果。

## 接口与自有库

- 接口：[docs/02-api-contract.md](../../docs/02-api-contract.md) §7（2026-12-16 字段级设计）。
- 库：[docs/03-db-schema.md](../../docs/03-db-schema.md) §6。现存 `svc_stats.daily_snapshots` 1 张空表**不读不写**；它没有时区键，且 `study_minutes`/`reading_count`/`avg_new_word_rate` 无来源。P0 无 DDL/migration；未来快照需单独数据层设计并获批。

## 当前目录

- `README.md`（本文件）与 [design/stats-service-设计稿.md](design/stats-service-设计稿.md)；尚无实现、测试、deploy 或 migration 文件。
