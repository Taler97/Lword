# 05 · 进度看板

> **唯一事实来源。** 每次 PR 顺手改自己那一行，review 时进度自动同步，不用开会问"你做到哪了"。
> 最后更新：2026-12-16 10:25 CST（user-service / srs-service v2 部署与上线冒烟；见 §1.8）｜维护：两人共同

## 0. 图例与"完成"的判定标准

`✅ 完成 ｜ 🚧 部分完成 ｜ 🟡 有方案待确认 ｜ ⬜ 未开始 ｜ ⛔ 阻塞`

| 列 | 标 ✅ 的条件 |
|---|---|
| 设计 | 该服务的接口在 [02-api-contract.md](02-api-contract.md) 里有字段级定义 |
| 库/DDL | 表结构已进 [db/baseline/](../db/baseline/) 快照 |
| 种子数据 | 服务跑起来所需的预置数据已入库 |
| 代码 | 能本地起服务，且关键单测通过 |
| P0 接口 | 契约里该服务 P0 清单的接口全部返回真数据（不是 mock） |
| 部署 | 在 B 机以 `svc_xxx` 身份跑起来 |

## 1. 服务进度

| 服务 | 线 | 设计 | 库/DDL | 种子数据 | 代码 | P0 接口 | 部署 | 负责人 |
|---|---|---|---|---|---|---|---|---|
| auth-service | A | ✅ | ✅ 3 表（`svc_auth` 于 2026-12-15 建库/建表，baseline 07 已导出） | — | 🚧 Go 核心（register/login/refresh/logout/改密/me/service-token/JWKS/authctl）+ 单测/HTTP/真库 store 用例通过；sqlc/goose 待接 | 🚧 核心接口已实现，资源服务未切 | ✅ B 机 systemd（127.0.0.1:8001）+ 开发期网关 `:80` `/auth/*` | A |
| user-service | A | ✅ v2 Go 重写设计已合并（PR #59） | ✅ 只余 1 表 `user_settings`（已清空；旧 `users`/`current_book_id`/FK 已删除） | — 无真实数据（`u_local` 占位设置已按 owner 决定清除） | ✅ Go v2（chi+pgx）：EdDSA/JWKS、设置读写、模型状态占位；单测与真 PG/auth 集成用例通过 | ✅ 设置/内部接口真实读写，SRS 选书联调通过；模型状态为 P2 占位；旧认证路由已退役 | ✅ B 机 systemd（`user-service.service`，127.0.0.1:8002，网关 `/users/*`；见 §1.8） | A |
| word-service | B | ✅ | ✅ 4 表（v2 重建） | ✅ 17,178 词 / 8 词书 / 71,434 例句 / 21,723 关系 / 3,713 词素 | 🚧 TS/Fastify/Kysely 已落地：详情/搜索/4 个内部接口 + 鉴权 + 统一信封，67 用例（含 8 例真库）；未接迁移与部署 | ⬜ | ⬜ | B |
| srs-service | A | ✅ | ✅ 4 表（v2：books/user_words/review_records/daily_draws） | ✅ 8 本书（v2 装载） | ✅ v2 Go 已合并 PR #58：只读写 4 张 v2 表，领域/仓储测试与真实 PostgreSQL 用例通过；旧 Python 已删除 | 🚧 用户/内部路由已上线；user-service 已对齐并部署；word/train 未部署，四服务完整验收未完成；生词本表未获批、降级样本标识待决策 | ✅ B 机 systemd（`srs-service.service`，127.0.0.1:8003，网关 `/srs/*`；见 §1.8） | A |
| train-service | A | ✅ | ✅ 3 表 | ✅ `fsrs_params_universal` v1（FSRS-6 / 21 权重） | 🚧 FSRS-6 + compute/params、switch/import，45 用例（无库 41 passed / 4 skipped） | 🚧 同上 | ⬜ | A |
| read-service | B | ✅ | ✅ 4 表（`articles` 加 `author`/`source_url`/`license`） | ✅ 55 篇公版文章（4 级） | 🚧 TS/Fastify/Kysely 已落地：8 接口 + 鉴权/信封/降级，73 用例（无真库，等本机库属主修复） | 🚧 8 条 P0 已实现，待 word/srs 联调 | ⬜ | B |
| stats-service | A | ✅ | ✅ 1 表 | — | ⬜ | ⬜ | ⬜ | A |

> 负责人按 [04-dev-handbook.md](04-dev-handbook.md) 第 1 节填的 A/B 代号，**请两位确认后替换成名字**。

### 1.1 本轮已落盘（srs 线，PR #19）

| 交付物 | 位置 | 证据 |
|---|---|---|
| FSRS-6 公式（唯一实现点） | [train/app/fsrs.py](../services/train-service/app/fsrs.py) | 25 个黄金用例，逐条对 [06](06-fsrs.md) §12 |
| train HTTP（compute / curve / params / import / switch） | [train/app/main.py](../services/train-service/app/main.py) | 16 接口用例 + 4 真库用例 |
| srs 编排（抽词 / 会话 / 提交 / 生词本 / 打卡 / 内部导出） | 原 `srs/app/`（已删除，历史 Python 实现） | 17 HTTP + 8 下游 + 5 真库 + 4 联调开关用例 |
| 接口冻结 | [09-前端接口冻结清单.md](09-前端接口冻结清单.md) | 路径/字段/示例/错误码/鉴权，逐条标注 |
| 决策冻结 | [08-srs-决策与接口增补.md](08-srs-决策与接口增补.md) | D-1..D-14（含时区、降级、事务、进度口径、word_id 契约化、参数状态机） |
| 本地拉起 | [scripts/dev-up.ps1](../scripts/dev-up.ps1) | 一条命令起 PG + 两服务 + 冒烟 |

### 1.2 PR #19 评审整改（进行中）

| 评审项 | 状态 | 落点 |
|---|---|---|
| 2.4 契约补 curve/params 增补 | ✅ | [08](08-srs-决策与接口增补.md) D-9 |
| 2.5 降级语义不一致（increment==0 却记 success） | ✅ | 08 D-9 + 05 |
| 2.6 口头结论未进 ADR | ✅ | 08 D-7/D-8/D-9 |
| **#1 对外 `word_id` 契约化（`w_xxxxxxxx`）** | ✅ | 08 D-12、原 `srs/app/schemas.py:word_ref`（已删除）、docs/09 示例 |
| **#2 降级 `model_kind` 记用户生效模型** | ✅ | 08 D-13、`service.submit_review` 降级分支 |
| #3 `PUT /train/params` 缺 `is_active` 状态机 | ✅ | 08 D-14、`train/app/store.py:put/switch`（候选 `is_active=false` + 同事务 `training_tasks`） |
| #4 缺「模型/切换」独立入口（确认制 P2） | ✅ | 08 D-14、`POST /train/fsrs/model/switch`（02 §5.3 增补） |

**未做**：docker 部署、word-service 联调（B 线词面未出）、前端、离线 trainer。

### 1.3 用户服务（A 线，历史 Python 过渡实现，PR #22；已由 v2 Go 替代）

> 本节的 Python 文件已在 v2 切换验收后删除，仅保留为历史记录；当前接口与运行方式见 [services/user-service/README.md](../services/user-service/README.md) 与 §1.7。

| 交付物 | 位置 | 证据 |
|---|---|---|
| 8 个接口（注册/登录/资料/设置/模型状态/内部验签/内部设置） | 原 `services/user-service/app/api.py`（已删除） | 15 个接口用例（内存仓库）+ 1 个真库用例 |
| token 签发/校验（stdlib HS256） | 原 `services/user-service/app/security.py`（已删除） | 5 个安全用例；`sub` 用数字 id，与 srs 对齐（[08](08-srs-决策与接口增补.md) D-15） |
| 口令哈希（stdlib scrypt） | 同上 | 哈希/校验/盐随机用例 |
| 真库用例 | 原 `services/user-service/tests/test_integration_pg.py`（已删除） | `svc_user` 真库，注册→登录→改设置→事务清理 |
| 联调实测 | 8002 起服务；srs 8003 关掉直通后，用 user-service 的 token 访问 `/srs/books` 从 401 变 200；改 `daily_new_words=30` 后 `/srs/today` 的 `new_words_effective` 由 20 变 30 | 本机实测（2026-12-13） |

### 1.4 v2 词库与数据装载（2026-12-14，PR #29–#35）

| 交付物 | 位置 | 证据 |
|---|---|---|
| 数据库设计 v2 + 跨库改造 | [14](14-数据库设计v2.md)、[15](15-v2-跨库改造.md) | PR #29/#30；`svc_word` 4 表 + `svc_srs` 4 表同名重建，`svc_user` 加 `current_book_uid`，`svc_train`/`svc_read`/`svc_stats` 不动表 |
| baseline + 重建脚本 | [db/baseline](../db/baseline/)、[db/rebuild](../db/rebuild/) | PR #31 |
| ECDICT 词库装载 | [16](16-数据装载决策.md)、[build_v2_from_ecdict.py](../seeds/build_v2_from_ecdict.py) | PR #32；B 机 2026-12-14 执行：17,178 词、30,327 义项、8 本书、本地用户 1 |
| WordNet / Tatoeba 例句与关系 | [17](17-WordNet数据装载.md)、[18](18-Tatoeba例句补充.md) | PR #33/#34；71,434 例句（覆盖 16,417 词）、21,723 关系 |
| BAWF 词根 | [19](19-词根数据装载.md) | PR #35；3,713 词素、9,323 词有主词根 |

> （2026-12-14 当时状态）服务代码尚未跟上 v2；2026-12-16 已由 srs-service PR #58 和 user-service v2 Go 重写关闭，user/srs 已在 B 机部署（见 §1.8），四服务完整验收仍未完成。

### 1.5 进行中

- 独立鉴权与资源服务切换：`auth-service`（Go、独立库 `svc_auth`）已实现并部署；`user-service` 只保留设置/模型状态，`srs-service`/`user-service` v2 Go 已按 EdDSA/JWKS 与 service token 对齐并部署到 B 机（2026-12-16，见 §1.8），其余资源服务切换仍在进行；见 [services/auth-service/README.md](../services/auth-service/README.md)。

### 1.6 阅读文章种子（2026-12-15）

| 交付物 | 位置 | 证据 |
|---|---|---|
| `articles` 署名/出处/许可三列 | [db/migrations/202612150930__read__add_article_attribution.sql](../db/migrations/202612150930__read__add_article_attribution.sql)、[db/baseline/05-svc_read.sql](../db/baseline/05-svc_read.sql) | old baseline + migration、new baseline 均在临时库回放通过；B 机 `svc_read` 已应用，列 `author`/`source_url`/`license` 就位 |
| 55 篇公版文章 | [seeds/load_read_articles.sql](../seeds/load_read_articles.sql)（生成器 [build_read_articles.py](../seeds/build_read_articles.py)） | Fifty Famous Stories Retold 50 篇（James Baldwin，PG #18442）+ The Happy Prince and Other Tales 5 篇（Oscar Wilde，PG #902）；总词数 47,530；4 级 14/14/14/13；B 机 `svc_read.articles` 55 行，`author`/`source_url`/`license` 无空值 |
| 词库映射 | 生成脚本 | 47,530 个词 token 中 46,237 个（97.3%）匹配到 `svc_word.words.word_uid`（OOV 保留 lemma 文本，`word_uid=null`） |

### 1.7 user-service v2 对齐与旧结构清理（2026-12-16）

- **设计/决定**：[user-service v2 重写设计稿](../services/user-service/design/user-service-v2重写设计稿.md) 已合并（PR #59）。owner 确认当前没有真实用户：直接切换到 Go v2，不迁移 `u_local` 占位身份或设置，不做双读，也不保留 `current_book_id`。
- **迁移**：[202612160930__user__drop_v1_legacy.sql](../db/migrations/202612160930__user__drop_v1_legacy.sql) 与 [01-svc_user.sql](../db/baseline/01-svc_user.sql)。迁移前只读审计为 `users=1`、`user_settings=1`、`svc_auth.accounts=0`、`current_book_id` 全 NULL、`current_book_uid=b_cet4`、`needs_remap=0`；临时库回放通过后在 B 机应用，`svc_user` 只剩空的 `user_settings`，旧 `users` / `current_book_id` / 外键均已删除。
- **实现/验证**：Go v2（chi+pgx）已实现 EdDSA/JWKS 用户验签、service token scope、严格 PUT、懒建设置行和 P2 模型状态占位；单测、真 PostgreSQL 集成用例、真实 auth-service token 下的设置读写与 SRS 选书冒烟通过（临时资源已清理）。2026-12-16 已完成 B 机 systemd 部署与网关冒烟，见 §1.8。
- **旧实现**：user-service 的 Python `app/`、`tests/`、`pyproject.toml` 已删除。当前字段与错误码以 [docs/02 §2.2](02-api-contract.md#22-user-service)、[OpenAPI](api/user-service.openapi.json) 和 [服务 README](../services/user-service/README.md) 为准。
### 1.8 user-service / srs-service v2 部署与上线验证（2026-12-16）

- **部署**：从合并后 `origin/main`（`0c4177e`）静态编译 Linux amd64 Go 二进制，安装 `/opt/user-service/userd`、`/opt/srs-service/srsd`；systemd `user-service.service` / `srs-service.service` 以专用 `user-service` / `srs-service` 账户运行，EnvironmentFile 分别为 `/etc/user-service/user-service.env` / `/etc/srs-service/srs-service.env`（root:root 0600，模板与 unit 在各自 `deploy/`）。两者只监听回环 `127.0.0.1:8002`、`:8003`；auth-service 仍在 `127.0.0.1:8001`。
- **网关与配置**：[nginx.conf](../deploy/gateway/nginx.conf) 增加 `/users/*` → 8002、`/srs/*` → 8003，先于 `/` 静态站；`/users/internal/*` 与 `/srs/internal/*` 在网关返回 403/30001（服务自身仍按用户 token 或 service token scope 鉴权）。`retain-gateway.service` 的 After/Wants 接入 user/srs；已 reload，`nginx -t` 通过。SRS 的 auth service client `srs` 按最低权限配三项 scope（users:settings:read、word:internal:read、train:compute），secret 只在受保护 env 文件。
- **真实冒烟**：经网关注册一次性测试用户 → 首次 `GET /users/me/settings` 返回默认并懒建行 → `GET /srs/books` → `POST /srs/books/b_cet4/join` → 设置回读 `current_book_uid=b_cet4` 且内部 service token 读回一致 → `GET /users/me/fsrs-model-status` 为 P2 占位；旧 `current_book_id` PUT 被 400/10001 拒；无 token 的 `/users/me/settings`、`/srs/books` 为 401/20001。测试账号、会话、设置行已清理；结束后 `svc_auth.accounts`/`auth_sessions` 为 0（`service_clients` 1），`svc_user.user_settings` 为 0，`svc_srs` 为 8 本书且无学习数据。四个 systemd unit 均 active、`NRestarts=0`。
- **清理与未完成**：旧 srs-service Python `app/`、`tests/`、`pyproject.toml` 已删除，Go 是唯一实现；user-service 旧 Python 已在 PR #60 删除。word-service / train-service 尚未部署，四服务完整验收未完成；srs 生词本（501）与降级样本标识、user-service 模型状态 P2 占位仍未决。

## 2. 交汇接口（改动必须双方确认）

| 编号 | 方向 | 接口 | 现状 | 待定 |
|---|---|---|---|---|
| X1 | srs → word | 取词详情 / 批量简版 | 契约已写 | 无 |
| X2 | read → srs | 批量查学习状态（判定生词） | 契约写法有歧义：`GET /internal/states/{user_id}` 装不下词表 | 建议改 `POST /srs/internal/states/batch`，body `{user_id, word_ids}` |
| X3 | trainer → srs | 导出复习记录（P2 训练入口） | ✅ 参数与字段白名单已定义（[02](02-api-contract.md) §4.1） | 无 |

## 3. 阻塞项

| 编号 | 阻塞项 | 卡住谁 | 需要谁拍板 | 状态 |
|---|---|---|---|---|
| B-1 | **分层口径冲突**：库里 `freq_band` 是 2000/2000/2000 三等分，PRD 定义是前 50% / 50–85% / 85–100%（即 50/35/15） | srs 抽词、word 灌数 | B 线 | ✅ 已按真实词频重切 **3000 / 2100 / 900**（[seeds/02](../seeds/02_word_freq_band.sql)，生成器 [build_word_bands.py](../seeds/build_word_bands.py)）。2026-12-11 在 B 机执行：1952 行改档，重复执行为 0 行变更；v2 重建后在装载时按 `freq_rank` 重新分档（[16](16-数据装载决策.md) §1.5） |
| B-2 | 新词首评要不要调 `train.compute`（首评时还没有 stability/interval） | srs submit、train 入参 | A 线 | 🟡 方案已给（[06-fsrs.md](06-fsrs.md) §7）：compute 只算 S0/D0，"次日起"由 srs 入队规则保证 |
| B-3 | 生词率推荐区间：PRD 4.1 说 2–5% 优先，4.3 分级又说 ≤3% 是"轻松" | read 排序 | 产品 | ⛔ 未决 |
| B-4 | `word_relations`、`word_examples` 全空，单词详情页 P0 不完整 | word 详情 | B 线 | ✅ 已补：关系 21,723（同义 20,805 + 反义 918）、例句 71,434（覆盖 16,417/17,178 词）；仍 761 词无例句、6,073 词无关系（[16](16-数据装载决策.md) / [18](18-Tatoeba例句补充.md)） |
| B-5 | `fsrs_params_universal` 空，`compute` 无参数可用 | srs 主流程 | A 线 | ✅ 已灌 v1（[seeds/01](../seeds/01_fsrs_params_universal.sql)，FSRS-6 / 21 权重），公式与黄金用例见 [06-fsrs.md](06-fsrs.md) |
| B-6 | 一个词形可命中多个词（`saw`/`left`/`wound`）；v2 `words.form_index` 用 GIN 索引，设计上「由上层消歧」，但契约 `/words/internal/normalize` 只返回一个 | read 生词率 / word 归一 | B 线 | 🚧 设计稿给出方案：`normalize` 保留单值 `best` + 追加 `matched[]`（[词汇服务-后端设计稿](../services/word-service/design/词汇服务-后端设计稿.md) §2.6），待评审后改 [02](02-api-contract.md) §3 |
| B-7 | DDL 无版本管理 | 联调互等 | 双方 | ✅ 已建 [db/baseline/](../db/baseline/)，流程见 [db/README.md](../db/README.md) |
| B-8 | compute 不可用时 srs 怎么办（原文档要求"本地兜底"，等于公式两份） | srs 主流程 | A 线 | ✅ 定为**降级不兜底**（[07](07-fsrs-architecture.md) §7），04 手册 §4 已同步 |
| B-9 | `user_fsrs_models` 缺 `training_task_id` / `algorithm_version`，模型与训练任务只能靠时间猜 | P2 模型追溯 | A 线 | ⛔ 需一次 migration |
| B-10 | `srs-service` 代码仍按 v1 表（`user_books`/`learning_states`/`sessions`/`daily_draw_words`/`notebook_entries` 等）查询，v2 库已重建为 4 张表（books/user_words/review_records/daily_draws） | srs 联调/运行 | A 线 | ✅ v2 Go 已合并 PR #58，只读写 4 张 v2 表，真实 PostgreSQL 仓储用例通过；旧 Python 已删除；2026-12-16 已部署 B 机并做真实冒烟（§1.8） |
| B-11 | `user-service` 设置接口仍读写 `current_book_id`；v2 已加 `current_book_uid`，[15](15-v2-跨库改造.md) 要求双读并优先新列 | user 设置 / srs 选书 | A 线 | ✅ owner 2026-12-16 确认无真实用户后直接切 Go：只读审计 `current_book_id` 全 NULL、`current_book_uid=b_cet4`、`needs_remap=0`；清理 migration 已应用，旧列/占位设置已删，v2 设置接口只用 `current_book_uid` |
| B-12 | `user-service` / `srs-service` 技术栈定稿为 Go，现有 Python 实现（16 / 187 单测）需按 Go 重写；srs 重写时一并适配 v2 的 4 张表（B-10） | 两个服务的交付 | A 线 | ✅ srs Go 已合并 PR #58并部署，user-service Go v2 已实现并部署（[设计稿](../services/user-service/design/user-service-v2重写设计稿.md)）；旧 user/srs Python 已删除；word/train 未部署，四服务完整验收见 §1.8 |
| B-13 | `svc_read.articles` 缺署名/出处/许可字段，外部阅读素材无法合规记录 | 阅读文章导入 | 双方（已同意） | ✅ 2026-12-15 加 `author`/`source_url`/`license` 三列（migration + baseline），并灌入 55 篇公版文章，见 §1.6 |
| B-14 | 独立鉴权服务 `auth-service` 需要自有库/角色/表（`accounts`/`auth_sessions`/`service_clients`），当前 `svc_auth` 尚未建立，账号仍在 `svc_user.users` | `auth-service` 实现与切换 | A 线（2026-12-15 聊天中已明确同意建库/建表） | ✅ 2026-12-15 B 机建 `svc_auth` 库/角色，迁 migration（3 表/9 索引/2 触发器），baseline 07 由 pg_dump 导出；真库 store 用例通过；owner 2026-12-16 确认无真实用户，不迁移 `svc_user.users`，随 user-service 切换清理 |
| B-15 | `user_settings.user_id` 仍外键引用旧 `svc_user.users(id)`，auth-service 新账号没有旧 users 行，首次懒建设置行会失败 | user-service 重写切换 | A 线 | ✅ owner 2026-12-16 确认直接切换并清理；[migration](../db/migrations/202612160930__user__drop_v1_legacy.sql) + [baseline](../db/baseline/01-svc_user.sql) 已落盘并临时库回放，B 机已应用，旧 FK/users 已删除，空 `user_settings` 可用；上线后真实用户首次读设置已跑通 |

## 4. 基础设施

| 项 | 状态 | 证据 |
|---|---|---|
| 库 + 服务角色 | ✅ | 7 库 7 角色已建（`svc_auth` 于 2026-12-15 建库/建表）；已分别验证跨库连接被拒；口令在 `.local/db-credentials.tsv`（gitignore） |
| 表结构版本化 | ✅ | [db/baseline/](../db/baseline/) 7 份快照 + 角色创建脚本（含 `07-svc_auth.sql`，2026-12-15 B 机建库）；`svc_word` 4 表 / `svc_srs` 4 表；`svc_user` 于 2026-12-16 清理为仅 `user_settings` 1 张空表，旧 `users`/`current_book_id`/FK 已删除 |
| FSRS 冷参数 | ✅ | `svc_train` 以自己角色执行 [seeds/01](../seeds/01_fsrs_params_universal.sql)，重复执行仍为 1 行 |
| 词表分档 | ✅ | v2 装载 17,178 词，`freq_band` 按 `freq_rank` 分档（rank≤3000 / ≤5000 / 其余），见 [16](16-数据装载决策.md) §1.5；旧 6000 词重切 SQL（[seeds/02](../seeds/02_word_freq_band.sql)）保留为历史 |
| 技术栈（**按服务定**） | ✅ | 全部定稿：Python（train / trainer / stats）、Go（auth / user / srs）、TypeScript（word / read）；见 [技术栈选定.md](../技术栈选定.md) 与 §4.1 |
| 训练部署形态 | ⬜ | 计划：离线 trainer 跑 GPU 机，P2 落地；B 机不跑训练（内存不够） |
| B 机容器 | ⬜ | `docker ps` 为空 |
| 代码部署 | 🚧 | auth-service、user-service、srs-service 已部署 B 机（systemd + 回环 `8001`/`8002`/`8003`，见 §1.8）；开发期网关 `retain-gateway` 已上线（`:80`，`/auth/*` → 8001，`/users/*` → 8002，`/srs/*` → 8003，内部路由 403，其余 → gift-web 回环 8090）；word/train/read/stats 未部署 |
| 迁移工具 | 🟡 | 已随技术栈定：Python→Alembic、Go→goose、TypeScript→node-pg-migrate；当前仍手写 SQL + 定期 squash，流程见 [db/README.md](../db/README.md) |

### 4.1 各服务技术栈

看板只记**状态**；选型理由与实现细节见 [技术栈选定.md](../技术栈选定.md) 与各服务 README（分层规则见 [AGENTS.md](../AGENTS.md) §3.1 的例外条）。
2026-12-15 定稿，按职责分三栈：**Python**（模型/统计）、**Go**（核心业务/身份）、**TypeScript**（内容/阅读）。

| 服务 | 技术栈 | 状态 |
|---|---|---|
| train-service（compute） | Python（FastAPI） | ✅ 已定 |
| trainer（离线，GPU 机） | Python（PyTorch） | ✅ 已定 |
| user-service | Go（chi + pgx） | ✅ v2 已部署 B 机（旧 Python 已删；见 §1.8） |
| word-service | TypeScript（Node.js + Fastify + zod + Kysely） | ✅ P0 已落地（未部署） |
| srs-service | Go（chi + pgx） | ✅ v2 Go 已部署 B 机（旧 Python 已删；四服务验收未完成） |
| read-service | TypeScript（Node.js 22 + Fastify + zod + Kysely） | ✅ 已落地（PR 待评审） |
| stats-service | Python（FastAPI + asyncpg） | ✅ 已定（未开工） |
| auth-service | Go（chi + pgx/sqlc） | ✅ 已定（Go 核心已实现，sqlc/goose 待接） |

**不要求全栈统一**：跨服务只走 HTTP，语言不一致不影响协作，但字段格式必须严格按 [02-api-contract.md](02-api-contract.md)。
只有模型相关的 `train-service` 与离线 `trainer` 被绑在一起——它们共享同一份 FSRS 公式（[07](07-fsrs-architecture.md) §1），换语言等于公式写两遍；stats-service 用 Python 是数据分析场景的选择。
独立鉴权方案已定并纳入 `auth-service`（Go）；`/auth/*` 契约、`svc_auth` DDL 已落 docs/02、docs/03、baseline；user/srs v2 Go 已接入，其余资源服务统一验签切换仍待完成。

## 5. 更新规则

1. **一个 PR 只改自己负责的服务那几行**，避免两个人改同一处冲突
2. ⬜ → ✅ 必须附证据：PR 链接、单测名，或能贴出来的接口返回
3. 新发现的阻塞当场加进第 3 节，别只放在脑子里
4. 每周五对一次：✅ 补齐、阻塞清点、下周各自做什么
