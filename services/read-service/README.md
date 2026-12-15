# read-service

文章库、阅读前分析、画布标注、生词率计算。

## 技术栈

**TypeScript + Node.js**（已定，2026-12-15）：Fastify + zod + Kysely；数据库迁移 node-pg-migrate。

- 选型理由：文章 body、画布标注与视图状态是整块 JSON 文档，配合乐观锁并编排 word/srs 调用；TypeScript 对 JSON 形状与下游接口的表达最自然，也便于与前端共享类型。
- **鉴权**：作为资源服务统一验证 `auth-service` 签发的 access token；调用 word / srs 的内部接口使用带 scope 的 service token。

## 职责
- 文章库（内置分级 + P1 用户导入）
- 阅读前报告：总词数、生词率徽章、生词预览、一键加生词本
- 生词率计算（词元去重口径）：调 word 归一 + 调 srs 查学习状态
- 画布阅读器：标注工具集（高亮/下划线/圈选/便签/连线/画笔）、缩放平移、自动保存、隐藏标注
- 划词查询
- P1：句子/短语翻译；P2：LLM 单句语法拆分

## 不做
- 不生产或修改词条（复用 word-service）
- 不影响复习调度、不存 FSRS 数据
- **绝对不能**直接写 srs 的表——加生词本走 `srs-service` 公开接口

## 目录索引（当前状态）

本服务尚未进入功能开发，仓库里目前只有本 README。落地时按下面的结构建目录，并**在这里逐项写清每个文件的职责**（模板可参考 `services/srs-service/README.md` 的「目录索引」）：

| 路径 | 职责（规划） |
|---|---|
| `app/main.py` | 应用入口：lifespan、异常→统一信封、`/healthz`·`/readyz` |
| `app/api.py` | 路由：文章列表/详情、阅读前报告、画布 GET/PUT、划词查询 |
| `app/service.py` | 生词率编排（调 word 归一 + 调 srs 批量状态）、画布乐观锁与自动保存 |
| `app/repo.py` | 参数化 SQL（`articles`、`user_article_canvases`） |
| `app/clients.py` | 下游：word-service（归一/批量取词）、srs-service（`internal/states/batch` 判生词） |
| `app/domain/` | 纯函数：生词率计算（词元去重口径）、标注 range 校验 |
| `tests/` | 生词率口径、画布乐观锁、隐藏标注的单测 + 真库集成 |

**约束**：加生词本只能调 srs 公开接口，绝不能直写 `learning_states`。接口见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 6 节。

## 接口
见 [docs/02-api-contract.md](../../docs/02-api-contract.md) 第 6 节。前缀 `/read`。

## 自有库
`svc_read`：`articles`、`user_article_canvases`、`reading_logs`、`sentence_parse_cache`。详见 [docs/03-db-schema.md](../../docs/03-db-schema.md) 与 [docs/15-v2-跨库改造.md](../../docs/15-v2-跨库改造.md)。

**关键设计**：`articles.body_json` 预切好段落→句子→词 token，画布标注的 `range` 引用 `para_idx + char_start/end`，不存像素坐标，跨设备缩放仍能定位原文。`user_article_canvases` 整列 JSON 覆盖写，用 `canvas_version` 乐观锁。

## 预置数据（2026-12-15）

- `svc_read.articles` 已灌入 **55 篇** Project Gutenberg 公版文章：Fifty Famous Stories Retold（50 篇，James Baldwin，PG #18442）+ The Happy Prince and Other Tales（5 篇，Oscar Wilde，PG #902）；4 级分布 14/14/14/13。
- `author` / `source_url` / `license` 三列记录署名、出处与许可（`public-domain-us`）；迁移见 `db/migrations/202612150930__read__add_article_attribution.sql`。
- `body_json` v1：`{version:1, paragraphs:[{sentences:[{text, tokens:[{text,start,end,lemma,word_uid}]}]}]}`，token 的 `start`/`end` 是句子内字符偏移（左闭右开）；`lemma_index` 以 `word_uid` 为键记录 `positions` 与 `count`（OOV 词不进入索引）。
- 生成：`seeds/build_read_articles.py` → `seeds/load_read_articles.sql`。

## P0 交付
- 文章库 + 详情
- 阅读前报告（生词率）
- 画布 GET/PUT（完整工具集、乐观锁、自动保存、隐藏标注）
- 划词查询
- 小屏浏览器降级为单页阅读 + 侧边批注
