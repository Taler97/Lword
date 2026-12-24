# 进度看板

> 最后更新：2026-12-24 09:31 CST ｜ 维护：A / B 两人共同
>
> **唯一事实来源。** 这里只保留当前状态与仍开放的阻塞；已完成事项的结论和历史证据放在 §6，详细接口以 [02-api-contract.md](02-api-contract.md) 为准。

## 0. 图例与“完成”的判定标准

`✅ 完成 ｜ 🚧 部分完成 ｜ 🟡 有方案待确认 ｜ ⬜ 未开始 ｜ ⛔ 阻塞`

| 列 | 标 ✅ 的条件 |
|---|---|
| 设计 | 接口在 [02-api-contract.md](02-api-contract.md) 有字段级定义 |
| 库/DDL | 表结构已进 [db/baseline/](../db/baseline/) 快照 |
| 种子数据 | 服务运行所需预置数据已入库 |
| 代码 | 能本地起服务，关键单测通过 |
| P0 接口 | 契约里该服务的 P0 接口全部返回真数据（非 mock） |
| 部署 | 在 B 机以 `svc_xxx` 身份跑起来 |

## 1. 当前服务进度

7 个后端服务与开发期网关已部署 B 机；Reader SPA 的源码只在独立仓库 `retain-the-word-frontend` 的 `reader/`，不在本仓库。

| 服务 | 线 | 当前状态（2026-12-24） | 详见 |
|---|---|---|---|
| auth-service | A | ✅ 已上线（127.0.0.1:8001）。Go 核心：注册/登录/refresh/logout/改密/me/service-token/JWKS/authctl，单测/HTTP/真库 store 用例通过；sqlc/goose 尚未接入。 | §1.8–§1.9 |
| user-service | A | ✅ 已上线（8002），Go v2；`svc_user` 只有 `user_settings` 1 表；设置/内部接口真实读写，P2 模型状态占位。 | §1.7–§1.8 |
| word-service | B | ✅ 已上线（3002）；`svc_word` 4 表，17,178 词 / 8 词书；搜索、详情和内部接口已接；学习入口频段轻量读取已合并 #94/#95，未见部署记录。 | §1.4、§1.9、§1.25 |
| srs-service | A | ✅ 已上线（8003）；统一学习流程 v3 在线，`svc_srs` 10 表；三选一、answer→detail→next、秒杀名单、compute-batch 同批结算与午夜 sweeper。 | §1.23–§1.24 |
| train-service | A | ✅ 已上线（8005，仅回环）；FSRS-6、compute/params/compute-batch；写入接口生产关闭。 | §1.9、§1.24 |
| read-service | B | ✅ 已上线（3003）；`svc_read` 5 表、55 篇文章、8 个 P0 + 3 条 L2 语法接口；线上语法解析为 grammar-v2/Qwen；grammar-v3 后端已合并且未部署。 | §1.16、§1.29、§1.31 |
| stats-service | A | ✅ P0 已上线（8004）：today、learning curve；P1 forecast 未实现，reading/model effect 仍受 B-16 阻塞。 | §1.10、§1.24 |
| monitor-service | A | 🟡 v2 设计已合并（#108）；`svc_monitor`、管理后台和 DDL 尚未批准或实现。 | §1.34 |

**待评审的 PR（截至 2026-12-24，均未合入 main，不计入上表）**

| PR | 内容 | 状态 |
|---|---|---|
| #109 | 换书后同日重置今日计划（设计） | OPEN，待评审 |
| #110 | 手机端纯阅读与查词/拆句手势（docs/29 §2.7） | OPEN，待评审 |
| #111 | 选书后的词汇清单：勾选已认识的词跳过，可逐词恢复 | OPEN，待评审 |
| 前端 #2 | Reader SPA 迁入独立前端仓库 `reader/` | OPEN，待评审 |

## 2. 交汇接口（改动必须双方确认）

| 编号 | 方向 | 接口 | 现状 | 待定 |
|---|---|---|---|---|
| X1 | srs → word | 取词详情 / 批量简版 | 契约已写 | 无 |
| X2 | read → srs | 批量查学习状态（判定生词） | 已按 `POST /srs/internal/states/batch` 实现并经真实阅读请求联通；旧 GET 端点 deprecated | 无 |
| X3 | trainer → srs | 导出复习记录（P2 训练入口） | ✅ 参数与字段白名单已定义（[02](02-api-contract.md) §4.1） | 无 |
| X4 | read → srs | 生词本内部写入（`POST /srs/internal/notebook/add`，`srs:notebook:write`） | ✅ 已实现并经网关验收（§1.13） | 无（D2/D6：不写学习记录、不进入复习队列） |

## 3. 阻塞项

只列仍需处理的项。已解除的旧编号（B-1、B-2、B-4、B-5、B-7、B-8、B-10–B-15、B-19、B-22、B-23）见 §6 或 Git 历史。

| 编号 | 阻塞项 | 卡住谁 | 需要谁 / 下一步 | 状态 |
|---|---|---|---|---|
| B-3 | 生词率推荐区间冲突：PRD 4.1 说 2–5% 优先，4.3 又说 ≤3% 是“轻松” | read 排序 | 产品拍板 | ⛔ 未决 |
| B-6 | 一个词形可命中多个词（`saw`/`left`/`wound`）；设计给 normalize 的 `best` + `matched[]` 消歧，契约未改 | read 生词率 / word 归一 | B 线：评审后改 [02](02-api-contract.md) §3 | 🚧 待评审 |
| B-9 | `user_fsrs_models` 缺 `training_task_id` / `algorithm_version`，模型与训练任务无法追溯 | P2 模型追溯 | A 线：先审批一次 migration | ⛔ |
| B-16 | stats 旧快照无时区键；read 不写 `reading_logs`、SRS 无 `degraded`，`/stats/reading`、`/stats/model/effect` 无可信数据源；P1 forecast 仅冻字段 | stats P1/P2 | A 线 + 上游补数后立契约 | 🟡 P0 已上线，P1/P2 未交付 |
| B-17 | user-service 设置响应的 `updated_at` 曾把 Asia/Shanghai 墙钟标成 UTC（2026-12-16 发现） | 前端显示/比较时间 | A 线：确认修复并补验证 | ⛔ 未关闭 |
| B-18 | 首评偶发 `degraded:true`（`w_00000892`，S/D=null）；v2 已删空 S/D 降级路径并改 fail-closed，2026-12-18 后未复现 | srs 首评质量 | A 线：保留观察，有复现再查 | 🟡 保留观察 |
| B-20 | 开发期网关只有 HTTP `:80`，无 CORS 响应头/OPTIONS，异源浏览器不能直连 | 正式上线 / 远程联调 | owner：域名、HTTPS、CORS 白名单 | ⛔ 未决 |
| B-21 | 网关 `client_max_body_size` 已调到 256k 并 reload；没有专门测 413 信封 | 大画布保存 | A 线网关 | 🟡 待补 413 实测 |
| B-24 | monitor 设计 v2 已合并（#108）：`svc_monitor` 6 表、`svc_auth.login_events`、访问日志与公网 `/admin/`；DDL 尚未按数据层流程获批 | 运营监控实现排期 | owner 另行明确同意 DDL | 🚧 已设计，未实现 |

## 4. 基础设施

| 项 | 状态 | 证据 / 说明 |
|---|---|---|
| 库 + 服务角色 | ✅ | 7 库 7 角色已建（`svc_auth` 2026-12-15 建库/建表）；已分别验证跨库连接被拒；口令在 `.local/db-credentials.tsv`（gitignore） |
| 表结构版本化 | ✅ | [db/baseline/](../db/baseline/) 7 份快照 + 角色创建脚本；B 机现有 `svc_auth` 3 / `svc_user` 1 / `svc_word` 4 / `svc_srs` 10 / `svc_read` 5 / `svc_train` 3 / `svc_stats` 1 表。修改流程见 [db/README.md](../db/README.md) |
| FSRS 冷参数 | ✅ | `svc_train` 以自己角色执行 [seeds/01](../seeds/01_fsrs_params_universal.sql)，重复执行仍为 1 行 |
| 词表分档 | ✅ | 17,178 词按 `freq_rank` 分档（≤3000 / ≤5000 / 其余），见 [16](16-数据装载决策.md) §1.5；旧 6000 词重切 SQL（[seeds/02](../seeds/02_word_freq_band.sql)）仅作历史 |
| 技术栈（按服务定） | ✅ | Python：train / trainer / stats；Go：auth / user / srs / monitor；TypeScript：word / read。详见 §4.1 |
| 训练部署形态 | ⬜ | 计划：离线 trainer 跑 GPU 机，P2 落地；B 机不跑训练（内存不足） |
| B 机容器 | ⬜ | `docker ps` 为空 |
| 代码部署 | ✅ | auth 8001 / user 8002 / srs 8003 / word 3002 / read 3003 / train 8005（仅回环）/ stats 8004，均由 systemd 运行；开发期网关 `:80` 转发 `/auth/*`、`/users/*`、`/srs/*`、`/words/*`、`/read/*`、`/stats/*`；内部路径由网关拒绝，train 不经网关；还有 `/app`、`/reader` 静态站 |
| 迁移工具 | 🟡 | 已定 Python→Alembic、Go→goose、TypeScript→node-pg-migrate；当前仍以手写 SQL + 定期 squash 为主，流程见 [db/README.md](../db/README.md) |

### 4.1 各服务技术栈

| 范围 | 技术栈 |
|---|---|
| train-service / trainer | Python（FastAPI）/ Python（PyTorch，离线 GPU 机） |
| auth-service / user-service / srs-service / monitor-service | Go（chi + pgx；auth 另有 sqlc 待接） |
| word-service / read-service | TypeScript（Node.js 22 + Fastify + zod + Kysely） |
| stats-service | Python 3.12（FastAPI + asyncpg） |

全部选型已定稿，理由见 [技术栈选定.md](../技术栈选定.md) 和各服务 README。**不要求全栈统一**：跨服务只走 HTTP，字段以 [02](02-api-contract.md) 为准；只有 `train-service` 与离线 `trainer` 共享 FSRS 公式，所以同用 Python。

## 5. 更新规则

1. **一个 PR 只改自己负责的服务那几行**，避免两人改同一处冲突
2. ⬜ → ✅ 必须附证据：PR 链接、单测名，或能贴出来的接口返回
3. 新发现的阻塞当场加进第 3 节，别只放在脑子里
4. 每周五对一次：✅ 补齐、阻塞清点、下周各自做什么
5. 看板只写当前状态；实现细节和过程放设计稿/README/PR。旧进展压缩进 §6 保留原编号与关键链接，不继续在上方追加流水账

## 6. 历史记录（按原编号，仅保留结论）

以下为 2026-12-24 压缩归档；详细过程见 Git 历史和各链接文档。原编号标题保留原文以便旧链接不失效，标题里的状态是当时记录，当前状态以上方 §1–§3 为准。

### 1.1 本轮已落盘（srs 线，PR #19）

FSRS-6（25 个黄金用例）、train HTTP 与 srs 编排落地；旧 Python srs 已删除，现行接口见各服务 README 与 docs/02。

### 1.2 PR #19 评审整改（进行中）

`word_id` 契约化、降级语义、参数状态机等评审项已完成并进入已退役的初代实现。

### 1.3 用户服务（A 线，历史 Python 过渡实现，PR #22；已由 v2 Go 替代）

旧用户服务曾用 Python 实现 8 个接口；已由 v2 Go 服务替代，源文件与旧 schema 均已删除。

### 1.4 v2 词库与数据装载（2026-12-14，PR #29–#35）

v2 词库 4 表；B 机装载 17,178 词、30,327 义项、8 本书、71,434 例句、21,723 关系、3,713 个词素。数据决策见 [16](16-数据装载决策.md)。

### 1.5 进行中

见上方「1. 当前服务进度」。

### 1.6 阅读文章种子（2026-12-15）

55 篇公版文章入库（4 级 14/14/14/13，47,530 词，97.3% token 可映射词库）；`articles` 已加 `author`/`source_url`/`license` 三列。

### 1.7 user-service v2 对齐与旧结构清理（2026-12-16）

切换 Go v2（EdDSA/JWKS、设置读写、模型状态占位）；`svc_user` 只剩 `user_settings` 1 表，旧 `users`、`current_book_id` 和外键已删。

### 1.8 user-service / srs-service v2 部署与上线验证（2026-12-16）

Go v2 的 user（8002）、srs（8003）在 B 机以 systemd 部署；经网关的设置与选书冒烟通过。

### 1.9 word/read/train 上线与四服务真实链路验收（2026-12-16）

word（3002）、read（3003，替换旧 8010）、train（8005，仅回环）上线；auth/user/srs/word/read/train/gateway 7 个 unit 在线。四服务真实链路通过；当时生词本仍 501（§1.13 已解），其余缺陷见 B-17/B-18。

### 1.10 stats-service P0 实现、上线与真实数据验收（2026-12-16）

stats P0 上线（8004）：`GET /stats/today`、`GET /stats/learning/curve`；P1 forecast 未实现，`/stats/reading`、`/stats/model/effect` 缺可信数据源（B-16）。

### 1.11 全链路联调验收（2026-12-16）

8 个 unit 经网关真实联调，110 条断言符合预期；这不等于产品 P0 全通过。发现 B-17 的 `updated_at` 时区问题和 B-18 的首评偶发 degraded。

### 1.12 srs-service 生词本 501 设计稿（已批准并实现，见 §1.13）

原 4 条生词本路由返回 501；设计通过后建成 1 表 + 2 索引并上线 4 路由（69/69）。D2/D6：不写学习记录、不进复习队列。

### 1.13 srs-service 生词本实现、上线与真实数据验收（2026-12-16）

`notebook_entries` 一用户一词、软删可重加；4 条路由含 read 的 internal add，经真实数据验收。新增 `srs:notebook:write` service scope，接口字段见 docs/02。

### 1.14 文档对齐现行后端与前端接入索引（2026-12-16，仅文档）

旧 09 重写为现行前端接入索引，旧 v1 文档归档，网关与机器可读规格补齐；登记 B-20/B-21。

### 1.15 学习流程设计稿 v2（2026-12-17，仅文档，待评审）

三队列学习流程稿（新词学习、队尾首次回忆、当天计划固定）；仅设计历史，由统一 v3 取代（§1.22）。

### 1.16 阅读画布与 L2 语法拆分实现（2026-12-17；2026-12-18 已上线）

阅读画布与 L2 语法上线：grammar 两表、3 条 L2 接口（连 P0 共 11 条路由）、20s 上游超时 / 25s 路由上限。后演进为 grammar-v2（§1.28）与 grammar-v3（§1.31）。

### 1.17 v2 学习流程后端落地设计稿（2026-12-17，仅文档，已合并 PR #74）

给出固定日计划、计划项状态机和 `study_attempts` 幂等账本；后被统一 v3 设计取代。

### 1.18 srs v2 学习流程实现（2026-12-17 本地实现；2026-12-18 已上线，见 §1.19）

按 v2 设计新增 `study_plans` / `study_plan_items` / `study_attempts`，实现 today/enter/learn/answer/detail/next；后由统一 v3 取代（§1.24）。

### 1.19 PR #74 / #75 / #76 上线与验收（2026-12-18，已部署）

三份 migration、stats scope、4 个后端（user/srs/stats/read）、Reader 与网关上线；真实 E2E 通过。LLM key 当时未配置，语法 parse 尚未上线。

### 1.20 「秒了」新词快捷动作实现（2026-12-18，feat/srs-quick-known，PR #89，已合并 62f7394；已由 v3 取代，见 §1.24）

旧功能只允许当日队首新词，写 `user_words.skipped_at` 与 `study_attempts`，跳过并占 N 名额；现在所有词都走 v3 的 `instant` 旁路。

### 1.21 后端审查 1–10、12 号修复实现（2026-12-18，整合 PR #90，已合并 e173086；随统一 v3 于 2026-12-19 上线）

修复 auth 时间/会话、按请求时区取今日计划、train 权重校验、word/read 并发信号量与错误映射、Reader 保存串行等；随统一 v3 于 2026-12-19 上线。

### 1.22 统一学习流程设计稿 v3（2026-12-19，PR #91 已合并 f37bc6b；实现见 §1.23）

所有词同一三选一流程：`instant` 永久退出且不调 compute，`unknown`/`known` 按用时映射 again/easy/good/hard；pending attempt 在 `study/next` 同批 compute-batch 结算，午夜 sweeper。取代旧 v2 与 §1.20 的仅新词限制。

### 1.23 统一学习流程 v3 实现（2026-12-19，feat/srs-unified-study-flow，PR #92 已合并 47b0233；2026-12-19 已上线，见 §1.24）

统一状态 `waiting_answer → showing_detail → done`；`study/answer` 三选一、`study/next` 确认、`GET /srs/quick-known` 只读名单；按设计落 migration 与 `idx_sa_pending`，旧接口退役。

### 1.24 统一学习流程 v3 上线与验收（2026-12-19，已部署）

2026-12-19 上线（train 13:10、stats 13:11、srs 13:12 CST 起），`svc_srs` 10 表；生产 E2E 通过。上线时缺 #89 的 `study_attempts_stage_check` 已热修；回补 migration `202612191330__srs__quick_known_stage_check.sql` 已合并 main（commit 41ee606），原「待补 PR」状态作废。

### 1.25 学习入口频段轻量读取（2026-12-20，方案 A 已通过隔离验收、未部署）

word 新增 `POST /words/internal/freq-bands`，只返回 `word_uid`+`freq_band`（1–4,096）；SRS `bandsFor` 切换。设计 PR #94（e22d0e1）与实现 PR #95（0b19fc4，2026-12-20 15:41 +0800）均已合并；隔离验收/E2E 通过。**无部署记录，不视为已上线**。

### 1.26 阅读语法 parse 的 LLM 调用链 mock 验证（2026-12-20，实现 PR 待评审，未部署）

本机 OpenAI 兼容 mock 经真实 Fastify→GrammarService→PostgreSQL 验证 parse 的缓存、严格校验、错误与超时；修 Fastify `request.signal` 误中止并补 2 条生命周期回归。未调用真实 DeepSeek；后由 §1.28 的 Qwen 实现取代。

### 1.27 语法解析切换 Qwen3.8-Flash 设计（2026-12-21，仅文档，已合并 PR #99）

设计词边界提示、关闭 thinking、最多一次输出纠错、总计 20s deadline、`parser_version` 升 grammar-v2；只改文档。

### 1.28 阅读语法 parse 适配千问 Qwen3.8-Flash（2026-12-21，已上线，见 §1.29）

`grammar-v2 / prompt-v2 / schema-v1 / qwen3.8-flash`；附原文、UTF-16 词元下标与可用边界；`enable_thinking:false`、`temperature:0`、`response_format:json_object`。仅输出未过校验才纠错一次，合计 ≤2 次且共享 20s；不改 API 形状或 DDL。

### 1.29 阅读语法 parse Qwen3.8-Flash 上线与真实千问验收（2026-12-21，已部署）

PR #99/#100 已合并上线（main 6f0627a）；密钥仍只在 `/etc/read-service/read-service.env`。真实网关 9 段文本第一轮 9/9 成功（2 条经一次纠错），第二轮 9/9 命中缓存。

### 1.30 阅读页重设计、单图拆句与点词即查设计稿（2026-12-22，设计 PR #102 已合并）

[29 · 阅读页重设计：单图拆句与点词即查](29-阅读页重设计-单图拆句与点词即查.md) 定案：显式 `structure`（trunk/predicates/modifiers.attach_to）、同一张图四阶段、点词即查；**不采用 PR #97 的区间包含树**。手机端手势修订在待评审 #110（docs/29 §2.7），尚未合入。

### 1.31 read-service 语法结构 grammar-v3 后端（2026-12-22，实现 PR #103 已合并，未部署）

`grammar-v3 / prompt-v3 / schema-v2`，严格 `{translation_zh, structure}`，`structure` 含 trunk、predicates、带 `attach_to` 的 modifiers；真库 157 passed。**已合并 main，但未部署**；线上仍是 grammar-v2。

### 1.32 阅读页点词查词前端（2026-12-23，实现 PR #105 已合并并上线；前端位置归属有误，见 §1.33）

单点词或触屏长按约 520ms 打开查词窗：`POST /read/articles/:uid/lookup`，词形/音标/释义/多义候选，`GET /srs/notebook` 确认成员，加入生词本。PR #105 已在错误位置 `apps/reader` 合并并部署；正确源码在独立前端仓库 `reader/`。

### 1.33 仓库归属更正：Reader 前端迁到独立前端仓库（2026-12-23，后端 #107 已合并，前端 PR #2 待评审）

Reader SPA 是独立 `retain-the-word-frontend` 的 `reader/`，原放在本仓库 `apps/reader` 的 57 个文件已迁走；后端删除该目录并修正文档、路径与 AGENTS §9。后端清理 PR #107 已合（03753f2）；前端迁移 PR #2 仍待评审。接口、数据库、网关与 `/opt/reader/` 部署路径不变。

### 1.34 上线后运营监控 monitor-service（2026-12-23，v2 设计稿待评审）

[monitor-service 设计稿](../services/monitor-service/design/monitor-service-设计稿.md) v2 随 PR #108 于 2026-12-23 合并：Go `monitor-service`、`svc_monitor`（4 指标表 + 2 管理员表）、`svc_auth.login_events`、网关访问日志、公网 `/admin/` 与独立管理员。**未写代码/DDL/部署**；DDL 须另行明确同意。
