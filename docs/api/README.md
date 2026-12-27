# docs/api · 机器可读规格说明

> 契约权威是 [docs/core/02-api-contract.md](../core/02-api-contract.md)；这里只是 OpenAPI 快照的索引。**2026-12-16 对齐检查**：以下文件覆盖不完整，缺的部分不要从历史快照或举例推导。

| 文件 | 状态 | 范围 |
|---|---|---|
| [user-service.openapi.json](user-service.openapi.json) | 现行（v2） | 用户设置、P2 模型状态占位等 user-service 对外接口 |
| [stats-service.openapi.json](stats-service.openapi.json) | 现行（P0） | `GET /stats/today`、`GET /stats/learning/curve`；P1 forecast 未实现，不含 reading/model effect |
| [train-service.openapi.json](train-service.openapi.json) | 现行（仅服务内用） | train-service 的计算/参数/模型接口；不经网关、不供浏览器调用 |
| [archive/srs-service-v1.openapi.json](archive/srs-service-v1.openapi.json) | **已归档，作废，仅历史** | 迁移前 srs-service v1 的 21 条 path/7 个 schema，包含旧 `session_id` 语义、旧字段，**不能拿来生成前端 v2 客户端** |

## 当前没有 OpenAPI 的接口面

- **srs-service v2**：当前由 Go 实现，路由在 `services/srs-service/internal/httpapi/httpapi.go`，没有自动 `/openapi.json`；现行字段看 [02 §4](../core/02-api-contract.md) 与 [srs API 文档](../../services/srs-service/API.md)。
- **auth-service / word-service / read-service**：仓内没有对应的现行 OpenAPI 快照；契约见 [docs/core/02](../core/02-api-contract.md) 和各自 README/API。
- **生词本**：四条路由已实现并部署，公开字段见 [02 §4.2](../core/02-api-contract.md)；旧 SRS spec 里没有当前语义。

## 关于旧生成方式

`scripts/dump_openapi.py` 是 v1 FastAPI 服务的 `/openapi.json` 导出脚本，不适用于当前 Go 的 srs/user。不要再把它当作更新规格的流程；如以后要补 SRS v2 的机器可读规格，需要另行评审和添加可复现生成方式。
