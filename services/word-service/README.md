# word-service

词条内容、词关系、例句、词元归一。整个产品的内容基石。

## 技术栈

**TypeScript + Node.js**（已定，2026-12-15）：Fastify + zod + Kysely；数据库迁移 node-pg-migrate。

- 选型理由：词条内容是嵌套 JSON（义项/词形/例句/关系），类型与接口契约能直接对应；与 read-service 同栈，降低 B 线维护成本。

## 职责
- 单词详情（拼写、音标、中英释义、词形变化、例句）
- 词关系网络（近义 / 反义 / 形近 / 派生 + 差异辨析）
- 词元归一：`running / runs / ran` → `run`（阅读算生词率的基础）
- 批量取词、搜索

## 不做
- 不决定学什么、不决定何时复习
- 不存任何用户级学习数据
- 不反向依赖 srs / read

## 目录索引（当前状态）

本服务尚未进入功能开发，仓库里目前只有本 README。落地时按下面的结构建目录，并**在这里逐项写清每个文件的职责**（模板可参考 `services/srs-service/README.md` 的「目录索引」）：

| 路径 | 职责（规划） |
|---|---|
| `app/main.py` | 应用入口：lifespan、异常→统一信封、`/healthz`·`/readyz` |
| `app/api.py` | 路由：入参校验、调 service（含 `internal/by-lemma`、`internal/normalize`、`internal/batch`） |
| `app/service.py` | 词条查询、词关系、词元归一（规则集中在这里） |
| `app/repo.py` | 参数化 SQL（`words`、`word_inflections`、`word_relations`、`word_examples`） |
| `app/domain/` | 纯函数：词形归一规则、关系排序 |
| `tests/` | 词形回环、归一、批量取词的单测 + 真库集成 |

灌词脚本与预置数据见仓库根 `seeds/`；入库口径以 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 2 节为准。

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 3 节。前缀 `/words`。

## 自有库
`svc_word`：`words`、`word_inflections`、`word_relations`、`word_examples`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 第 2 节。

**核心索引**：`word_inflections.idx_form` —— 词形反查词元，O(1)。

## P0 交付
- 灌 2000 高频词 + 词形变化 + 关系 + 例句（预置数据）
- `/{id}` 详情
- `internal/by-lemma`、`internal/normalize` 词元归一
- `internal/relations`、`internal/batch`
