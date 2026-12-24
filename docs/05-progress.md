> 最后更新：2026-12-24 19:16 CST（§1.38 手机端 Reader 纯阅读布局与手势设计稿（docs/29 §2.7）待评审：去正文常驻「拆开看」按钮，单点查词 / 长按句内单词拆整句，工具收进顶栏 `⋯` 的 bottom sheet；仅文档、未实现；§1.37 新用户词汇清单测试设计稿（含秒杀清单恢复修订）待评审：先选书，再从所选词书抽词，勾认识的简单词沿用 skipped_at 跳过；秒杀名单每项可逐词恢复，恢复只删当前 user_words skipped 行，不恢复旧 FSRS，不评分、不定级、不推荐书；§1.36 离线 FSRS trainer 首次实现与开发机合成验证，实现 PR #115 待评审；§1.35 邮箱验证码注册实现（PR #116 已合并，未部署）；§1.34 监控设计稿 v2 待评审：口径与 Go 已确认，新增公网 /admin/ 管理后台、独立管理员账户与 MVP 图表；§1.33 更正 §1.32 的仓库归属：Reader 前端从本仓库 apps/reader 移到独立前端仓库 retain-the-word-frontend/reader/，删除本仓库 apps/reader 并补 AGENTS §9（后端 PR #107 已合并，前端迁移 PR #2 待评审）；§1.32 阅读页点词查词已合并 PR #105 并上线（前端位置有误，见 §1.33），真实网关登录 / 桌面点击 / 手机长按查词通过；§1.31 grammar-v3 后端实现 PR #103 已合并、未部署；§1.30 阅读页重设计、单图拆句与点词即查设计稿 PR #102 已合并；§1.29 read-service 语法解析 Qwen3.8-Flash（grammar-v2）已合并上线并通过真实千问验收：9/9 样本成功（其中 2 条经纠错）、9/9 再次请求命中缓存，临时用户已清理；§1.28 为上线前实现记录；§1.27 语法解析切 Qwen3.8-Flash 设计；§1.26 read-service 语法 parse 的 LLM 调用链已用 mock 返回 + 临时真库 + 真浏览器渲染验证通过，顺带修复 Fastify `request.signal` 误中止正常请求并补 2 条 HTTP 生命周期回归测试；未调用真实 DeepSeek，实现 PR 待评审；§1.25 学习入口频段轻量读取方案 A 已实现并通过隔离性能验收与真实 E2E，未部署、实现 PR 待评审合入；§1.24 统一学习流程 v3 已上线并完成真实 E2E；PR #92 合 47b0233、前端 PR #1 合 fe8c18f；上线瞬态缺 #89 的 stage CHECK 已 13:21 热修，仓库前向 migration 待补 PR；§1.23 为上线前实现验证；§1.22 设计 PR #91 合 f37bc6b；§1.21 #90 已随 v3 上线；§1.20 #89 的旧新词秒了已由 v3 取代；§1.19 srs v2 历史）｜维护：两人共同


> **唯一事实来源。** 每次 PR 顺手改自己那一行，review 时进度自动同步，不用开会问"你做到哪了"。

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
| word-service | B | ✅ | ✅ 4 表（v2 重建） | ✅ 17,178 词 / 8 词书 / 71,434 例句 / 21,723 关系 / 3,713 词素 | ✅ TS/Fastify/Kysely：详情/搜索/内部接口 + EdDSA/JWKS + service scope + 统一信封；59 passed / 8 skipped（67 用例） | ✅ 已部署并与 srs 真实抽词/查词联通；网关 `/words/*` | ✅ B 机 systemd（`word-service.service`，127.0.0.1:3002，网关 `/words/*`；见 §1.9） | B |
| srs-service | A | ✅ | ✅ baseline 10 表（v3：8 业务 + 2 回滚快照；2026-12-19 已应用 202612190800，B 机 10 表；stage CHECK 已热修，回补 migration 待 PR） | ✅ 8 本书（v2 装载） | ✅ 统一学习流程 v3 已上线（2026-12-19）：三选一/计时、answer→detail→next、永久退出 + GET 秒杀名单、compute-batch 同批结算与午夜 sweeper；生产 E2E 见 §1.24 | ✅ v3 线上可用（§1.24）；旧 learn-complete/grade/quick-known POST 已退役 | ✅ B 机 systemd（srs-service.service，127.0.0.1:8003，网关 /srs/*；见 §1.8/§1.9/§1.13、§1.19）；2026-12-18 v2、2026-12-19 13:12 CST v3 已上线（§1.24） | A |
| train-service | A | ✅ | ✅ 3 表 | ✅ `fsrs_params_universal` v1（FSRS-6 / 21 权重） | ✅ FSRS-6 + compute/params + compute-batch、switch/import + EdDSA 服务鉴权；156 passed / 7 skipped（无库），compute-batch 严格参数快照 fail-closed；2026-12-19 已随 v3 上线（§1.24） | ✅ compute-batch 已随 v3 上线（§1.24）；真实复习提交触发 compute 并推进间隔；写入接口生产已关闭（403/40005） | ✅ B 机 systemd（`train-service.service`，127.0.0.1:8005；仅回环，不经网关；见 §1.9） | A |
| read-service | B | ✅ | ✅ 5 表（`articles` 加 `author`/`source_url`/`license`；新增 `grammar_parse_cache`、`user_article_grammar_items`，baseline/migration 已回放） | ✅ 55 篇公版文章（4 级） | ✅ TS/Fastify/Kysely：8 P0 接口 + 3 条 L2 语法接口 + EdDSA/JWKS + service token + 统一信封/降级；139 passed / 12 skipped（无真库 151 用例；设 READ_TEST_DATABASE_URL 后 151 passed），typecheck/build 通过；语法 parse 已适配 Qwen3.8-Flash（grammar-v2，§1.28），mock 调用链已验（§1.26）；阅读画布与语法前端在独立前端仓库 `retain-the-word-frontend` 的 `reader/`；grammar-v3 后端已实现（145 passed / 12 skipped；真库 157 passed，§1.31），待评审、未部署 | ✅ 8/8 接口真实可用；生词本改走 srs internal add 并经网关验收（69/69，§1.13；D2/D6 不进入复习队列，原始 P0 第2条仍不称全通过）。语法拆分与阅读画布 2026-12-18 已上线并做浏览器验收；语法 parse 于 2026-12-21 已适配并上线千问 Qwen3.8-Flash（grammar-v2，§1.28–§1.29），完成真实解析验收；grammar-v3 后端已实现，待评审、未部署（§1.31）；此前 mock LLM 调用链已验（§1.26） | ✅ B 机 systemd（`read-service.service`，127.0.0.1:3003，网关 `/read/*`；旧 8010 实例已替换；见 §1.9/§1.13；§1.16 新版本 2026-12-18 已上线（§1.19）） | B |
| stats-service | A | ✅ P0 设计已合并（[设计稿](../services/stats-service/design/stats-service-设计稿.md)；docs/02 §7 字段级定义） | ✅ 1 表（P0 不读不写，见 docs/03 §6） | — | ✅ Python 3.12 / FastAPI + asyncpg：日指标/streak 改读 SRS v2 `study_attempts` 导出，121 passed（含 v3 first_recall easy、缺当前状态口径），已随统一 v3 上线（§1.24） | ✅ v3 统计口径已生效（§1.24）；stats client 已改为 `srs:attempts:export`（1 行 UPDATE，2026-12-18） | ✅ B 机 systemd（`stats-service.service`，127.0.0.1:8004，网关 `/stats/*`；见 §1.10）；2026-12-18 v2、2026-12-19 v3 已上线（§1.24） | A |
| monitor-service | A | 🟡 v2 设计稿待评审（[设计稿](../services/monitor-service/design/monitor-service-设计稿.md)；口径与 Go 已确认，公网 `/admin/` 后台/独立管理员账户待评审） | ⬜ 拟新建 `svc_monitor`（4 指标表 + 2 管理员表），DDL 待批准 | — | ⬜ | ⬜ | ⬜ | A |

> 负责人按 [04-dev-handbook.md](04-dev-handbook.md) 第 1 节填的 A/B 代号，**请两位确认后替换成名字**。

### 1.1 本轮已落盘（srs 线，PR #19）

| 交付物 | 位置 | 证据 |
|---|---|---|
| FSRS-6 公式（唯一实现点） | [train/app/fsrs.py](../services/train-service/app/fsrs.py) | 25 个黄金用例，逐条对 [06](06-fsrs.md) §12 |
| train HTTP（compute / curve / params / import / switch） | [train/app/main.py](../services/train-service/app/main.py) | 16 接口用例 + 4 真库用例 |
| srs 编排（抽词 / 会话 / 提交 / 生词本 / 打卡 / 内部导出） | 原 `srs/app/`（已删除，历史 Python 实现） | 17 HTTP + 8 下游 + 5 真库 + 4 联调开关用例 |
| 接口冻结（v1 历史） | [09-前端接口冻结清单.md](09-前端接口冻结清单.md) | v1 路径/字段/示例已废弃；该文件已于 2026-12-16 重写为现行接入索引，见 §1.14 |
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

> （2026-12-14 当时状态）服务代码后已补齐：srs/user/word/read/train 均已上线。2026-12-16 四服务主链路见 §1.9；生词本仍阻塞。该时点 stats 未开工，随后 P0 已于 §1.10 上线；生词本 501 后续已在 §1.13 解除。

### 1.5 进行中

- 独立鉴权与资源服务切换：`auth-service`（Go、独立库 `svc_auth`）已实现并部署；`user`/`srs`/`word`/`read`/`train`/`stats` 已接入 EdDSA/JWKS 与 service token（2026-12-16 全部上线，见 §1.8/§1.9/§1.10）；stats 的 P0 已上线，P1/P2 未交付。见 [services/auth-service/README.md](../services/auth-service/README.md)。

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
- **清理与该时点未完成项**：旧 srs-service Python `app/`、`tests/`、`pyproject.toml` 已删除，Go 是唯一实现；user-service 旧 Python 已在 PR #60 删除。该时点 word-service / train-service 尚未部署（后续已由 §1.9 补齐）；四服务完整验收到 §1.9 才进行，其中生词本因 srs 501 仍未通过。srs 降级样本标识、user-service 模型状态 P2 占位仍未决。

### 1.9 word/read/train 上线与四服务真实链路验收（2026-12-16）

- **部署**：word-service（Node 22）与 read-service 从本分支构建的 `dist/` 部署为 `word-service.service`（127.0.0.1:3002）与 `read-service.service`（127.0.0.1:3003，替换旧 8010 实例）；旧 read 的 partial 环境变量与旧 dist 已替换。train-service 以 Python 3.11 + 独立目录安装依赖并由 `train-service.service` 运行在 127.0.0.1:8005。真实 env 放 `/etc/{word,read,train}-service/*.env`（root:root 0600），unit 与示例在各自 `deploy/`；三个服务使用专用账户、回环监听。连同 auth 8001、user 8002、srs 8003、gateway 80，七个 unit 均 active 且 `NRestarts=0`（验收时）。
- **网关/鉴权**：`/words/*`→3002、`/read/*`→3003；`^/(users|srs|words|read)/internal(/|$)` 及 `/words/(healthz|readyz)` 由网关直接 403/30001。train 不暴露公网/网关路径，只接受本机回环。word/read/train 都校验 auth-service 的 EdDSA JWKS（iss=auth-service、aud=retain-the-word）；read 要求正数数值用户 `sub`，word 的 user token 只要求非空 `sub`（未按数值口径收紧），train 只接受 `svc:` 前缀的 service token；内部 scope 分别为 `word:internal:read`、`srs:states:read`、`train:compute`。read-service 用受保护的 client 凭证向 auth-service 换 service token（client `read-service`，scope word:internal:read、srs:states:read），不再接受 `SERVICE_TOKEN`/`SRS_INTERNAL_TOKEN`；train 生产 env 设 `TRAIN_PARAM_WRITE_ENABLED=false`。word/read 的 JWT 默认值已修为 auth-service / retain-the-word。
- **测试**：word `npm test` 59 passed / 8 skipped（67），read `npm test` 85 passed / 6 skipped（91），read typecheck/build 通过；train `pytest` 54 passed / 4 skipped。新增 read 的 token-provider/HTTP clients 单测，及 train/word 的 JWT 验签测试；user/srs Go 回归保持通过。
- **真实端到端（经网关注册临时用户 u_000008，全部调用真实服务/PG；结束后已按 user_id 清理）**：
  1. 设置默认 `daily_new_words=20`，选 `b_zk` 后设置回读 `current_book_uid=b_zk`；`draw` 产出恰好 20 个新词（10/6/4 三档），`session/new` 逐个提交 20 词（known/known/vague/known/unknown→good/good/hard/good/again），全部 `degraded:false` 且排队到 2026-12-16T16:00:00.000Z；只因不能等待，将一次性 user8 的 `next_review_at` 改到当前 UTC 之前来模拟次日到期。复习队列出现该词，提交 good 返回 `interval_after:2`、`next_review_at` 2026-12-17T16:00:00Z、`stability:2.3065`、`degraded:false`，证明经训练服务计算并推进间隔。
  2. 隔离：停 word-service 后 `/words/search` 为网关 502，但 srs 复习队列仍返回到期词并提交 easy 成功（`degraded:false`，隔日）；重启 word 后搜索恢复 200。停 train-service 后提交 again 返回 HTTP 200、`degraded:true`、`interval_before:0`/`interval_after:0`、`next_review_at` 2026-12-17T03:54:49.100Z、稳定性/难度保持不变、`model_kind:universal`，之后 train 已重启。
  3. 阅读：列表 55 篇；`a_000037`（Socrates and his House）详情 4 段/5 句/131 token（130 带 word_uid）；report `new_word_count:86`、`new_word_rate:1`、预览 24 条均未降级；画布 PUT base_version0 得到 version1 的高亮+便签，GET 读回 2 条，旧版本再写返回 409/40901；lookup `once` 返回 found/词条简版。新词率调真实 word/srs 且 `degraded:false`（该临时用户所学未与本文词汇重叠，所以数值仍为 1）。
  4. **未通过的 P0 项**：`POST /read/articles/a_000037/notebook` 返回 HTTP 200、`added:[]`、`failed:[{word_id:"w_00000545",code:90003,message:"srs-service responded 501"}]`、`succeeded:0`。原因是 srs `notebook_entries` 扩展表未获批、全部生词本接口当前 501；read 的逐条失败语义正确，但「加入生词本→次日复习」尚不能验收。
- **清理与仍开放**：清理 `user_id=8` 的 auth 账号/会话、user 设置、srs 复习记录 23 / user_words 20 / daily_draws 1、read 画布 1 后，复核 `svc_auth` accounts=0、auth_sessions=0、service_clients=2（srs、read-service）；`svc_user.user_settings=0`；`svc_srs` books=8 其余 3 表=0；`svc_read.articles=55`、canvas=0。stats-service 随后已实现 P0 并上线（§1.10）；生词本 501、降级样本导出标识、user/train 的 P2 模型占位仍是未决/后续项。

### 1.10 stats-service P0 实现、上线与真实数据验收（2026-12-16）

- **实现依据**：[stats-service 设计稿](../services/stats-service/design/stats-service-设计稿.md) 已合并（PR #63）。分支 `feat/stats-service-v2` 按设计实现 P0 只读服务：`GET /stats/today`、`GET /stats/learning/curve?days=`；验证 auth-service EdDSA/JWKS 用户 token 正十进制数值 `sub`（`token_use=user`），`X-User-TZ` 按 IANA 时区切本地日界并回落 `STATS_DEFAULT_TZ`。P1 `/stats/review/forecast` 仍未实现；`/stats/reading`、`/stats/model/effect` 仍阻塞、不注册路由（404）。
- **数据边界**：只调 SRS 的 `GET /srs/internal/reviews/export`（`srs:reviews:export`）与 `POST /srs/internal/states/batch`（`srs:states:read`），使用 auth service client `stats-service` 换 service token；不跨库、不使用已 deprecated 的 states 单用户 GET。P0 不读写 `svc_stats.daily_snapshots`，无 DDL/migration/baseline 变更；自有库只用于 `/readyz` 的 `SELECT 1`。export 的 `until` 固定为响应 `computed_at`（原设计文字误写为次日零点，已校正）。SRS 不可用/坏数据返回 502/90003，不退回 0 或旧数据。
- **部署**：`stats-service.service` 以专用 `stats-service` 账户运行，`WorkingDirectory=/opt/stats-service`，`EnvironmentFile=/etc/stats-service/stats-service.env`（root:root 0600），解释器 `/opt/python312/bin/python3.12`（3.12.13）和 `/opt/stats-service/site-packages`，仅监听 `127.0.0.1:8004`。网关增加 `/stats/*`→8004，内部路径规则纳入 `stats`；网关 unit 的 After/Wants 增加 stats-service。部署快照 hash：`/opt/stats-service/app/main.py` `28803eb11d6eba5c856bfa2b2d527977c23b6237ebf66e9940bb1e61e5b282a8`；env `f93ad18b4895e86b1415fe3deaa27361ea7750a0410a855f77a6027106f5181b5`；unit `bf088a70e5a39bddb252b656c0232d581e2595fb5706fd3c072fa17e3b4b3c07`。实际 env 与 unit 模板见 `services/stats-service/deploy/`。
- **测试与探活**：`python -m pytest -q` → **109 passed**（配置、鉴权/JWKS、时区/指标、SRS 客户端的错误/分页、路由与上游故障）。直接 `/healthz` 为 `{"code":0,"message":"ok","data":{"service":"stats-service","status":"ok"}}`，`/readyz` 含 DB `SELECT 1` 为 `{"code":0,"message":"ok","data":{"status":"ready","db":"up"}}`；无 token 的 stats 路径 401/20001，无 query 的 today 拒绝 `date=`/未知 query 等为 400/10001，`days` 仅接受 1–365 的整数。
- **真实端到端**（网关注册一次性用户 u_000009，真实 PG/服务；结束已清理）：空数据 today=`new_learned:0, reviewed_count:0, correct_rate:null, streak_days:0, mastered_count:0`，curve 3 天为连续零点。选 `b_zk` 并抽 20 词，仅提交前 4 个首次自评（known/vague/unknown/known→good/hard/again/good，全部 degraded:false）后 today=`4/0/null/1/0`，curve 最后一天 `4/0/null`，`mastery_distribution={learning:4,familiar:0,mastered:0,unknown:0,total:4}`。只对一次性用户 `next_review_at`（后期也调 `last_review_at`）改时间模拟到期后，真实提交 4 次复习 again/easy/good/hard 得 today=`4/4/0.75/1/0`，继续经真实 review submit 做额外 easy 并模拟经过 1 日后得到 `new_learned:4, reviewed_count:18, correct_rate:0.9444, streak_days:1, mastered_count:1`（17/18）、curve 30 天末点一致且 `mastery_distribution={learning:3,familiar:0,mastered:1,unknown:0,total:4}`；DB `review_records` 聚合（4 个首次学习、18 条非首次复习、17 条 rating 为 hard/good/easy）与 SRS states 的 3 learning / 1 mastered 一致。`daily_snapshots` 始终 0 行、无新表。
- **时区与故障**：同一最终快照用 `X-User-TZ: America/Los_Angeles` 得本地日期 2026-12-15（值 4/18/.9444），无效时区回落 `Asia/Shanghai`，日期边界与 DST 由单测覆盖；30 天 curve 点数=30、连续升序、无记录日 0/0/null。临时停 srs-service 后 today/curve 均为 502/90003（`srs-service 暂不可用`），启动后恢复 200；service token 直调 stats 为 403/30001（必须用户 token）。临时用户清理后复核：`svc_auth` accounts=0、auth_sessions=0、service_clients=3（srs/read-service/stats-service），`svc_user.user_settings=0`，`svc_srs` books=8 其余学习表=0，`svc_read` canvas=0，`svc_stats.daily_snapshots=0`；八个 unit（auth/user/srs/word/read/train/stats/gateway）active、`NRestarts=0`。

### 1.11 全链路联调验收（2026-12-16）

- **范围与判定**：06:06–06:23Z 对本轮已上线 8 个 unit（auth/user/srs/word/read/train/stats/gateway）经网关 `:80` 做一次性用户 `u_000010`（数值 user_id=10）的真实 PostgreSQL/服务联调；110 条断言全部符合预期（脱敏逐条结果与请求摘录保存在本地 ignored `.local/fullchain-acceptance-evidence.json`，sha256 `9e11837e470aac7a4b1cd2647612f3cbd79ffe8008792cb0dbdd16b423173098`，不入库）。**“110/110 符合预期”不是“产品 P0 全部通过”**：read 生词本仍被 srs 501 阻塞，stats 的 P1/P2 仍未实现/阻塞，user 模型状态仍是 P2 占位；此外发现 2 个待修缺陷（见下）。
- **鉴权与暴露面**：注册→me→登录/refresh 轮换→旧 refresh 重用触发 family 撤销→logout/撤销后拒绝；错密码、重复注册、篡改 token、无 token 均为契约错误码。网关对 users/srs/words/read/stats 的 `/internal/*`、`/auth/introspect`、`/auth/service-token`、`/auth/healthz`、`/words/healthz|readyz` 均返回 403/30001；`/train/*` 不经网关（404，仅 127.0.0.1:8005）；stats 的 `/stats/review/forecast`、`/stats/reading`、`/stats/model/effect` 为 404/40401。监听地址复核：仅 gateway `0.0.0.0:80`，其余 7 个服务端口均 `127.0.0.1`；8 unit active/running，`NRestarts=0`，健康探活 200（word/train 是测试中主动重启，PID 随之变化）。
- **主链路与统计**：设置默认值和类型/枚举校验通过；选 `b_zk` 后 user 设置回读 `current_book_uid=b_zk`。当日计划抽 20 个新词（档位 10/6/4，`shortage=0`），重复 draw 保持同一计划。首评 20 个中 **19 个 `degraded:false`**；第一个 `w_00000892` known 返回 HTTP 200 `degraded:true`、stability/difficulty=null（BUG-F2）。全量首评后 stats today=`new_learned:20, reviewed_count:0, correct_rate:null, streak_days:1, mastered_count:0`，curve30 点末点一致，mastery=`{learning:20, total:20}`。只对一次性用户的 `next_review_at` 做 SQL 到点模拟（原值为 2026-12-16T16:00Z）：20 条到期复习全部 200/`degraded:false`，最终有效评级 good3/easy4/hard8/again5（其中8条带提示档），interval_after 为 1 或 2。`/stats/today`→`reviewed_count:20, correct_rate:0.75`，curve 末点同；mastery distribution `learning:15, familiar:5, mastered:0, unknown:0, total:20`，与 `review_records` 40 行（首评20+复习20，正确15）及 `user_words` 状态逐一相符；`/srs/streak` 与统计 streak 一致。
- **时区/参数**：同一最终快照（加入故障两组后 reviewed_count=23、correct_rate=0.7391=17/23）用 `X-User-TZ: America/Los_Angeles` 得 2026-12-15，curve2 点滚动一致；无效时区回落 `Asia/Shanghai`。`/stats/today` 拒绝 `date=` 或额外 query，`days=0/366/abc/重复/未知 user_id` 均 400/10001；伪造 `X-User-Id:10` 无 Bearer 仍 401/20001。
- **故障隔离**：停 word 后 `/words/search` 经网关 502；report 仍 200 并 `preview_degraded:true, preview:[]`（新词数从 86 到 85 因已学词重叠），SRS 复习队列/提交仍成功（good、interval 0→1、`degraded:false`）；重启 word 后搜索恢复 200。停 train 后 review 提交 200、`degraded:true`，`interval_before/after=0/0`、next_review 24h 后 2026-12-17T06:16:21.942Z、stability/difficulty 保持 2.3065/4.752859、`fsrs_state:relearning`、lapses/review_count 增加；DB 最后复习记录同步。重启 train 后第一次另词复习 `degraded:false`、interval 0→2，恢复正常。含降级提交的 43 条 review 汇总与 stats（new20/reviewed23/0.7391）及 DB 聚合同口径。
- **新发现缺陷（未在本次验收修复）**：**BUG-F1（user-service）** `GET/PUT /users/me/settings` 的 `updated_at` 把 `svc_user.user_settings.updated_at`（timestamp without time zone，Asia/Shanghai 本地墙钟）标成 `Z`；示例 API `2026-12-16T14:07:14.925Z`，同时 DB 真 UTC 为 06:07:14Z（+8h）。**BUG-F2（srs→train）** 上述首个新词首评 `degraded:true` 且 stability/difficulty=null；随后健康探活/手动 compute 200；再提交另一新词 `w_00005540` 返回 `degraded:false`、stability2.3065/difficulty2.118104；train 日志只有 14:11:00.965 JWKS GET 200、无 compute 完成，默认 timeout 300ms；重启后首条复习没有再复现，根因未确认，已入 §3 B-17/B-18。
- **清理**：删除本次一次性用户的 auth accounts1/auth_sessions5、user_settings1、srs review_records43/user_words20/daily_draws1、read canvas1，stats 无行（daily_snapshots 始终 0）；复核 `svc_auth` accounts=0/auth_sessions=0/service_clients=3，`svc_user.user_settings=0`，`svc_srs` books=8 其余表 0，`svc_read` articles=55 画布/阅读日志=0，`svc_stats.daily_snapshots=0`；远程临时文件已删，保留 root-only 部署备份。

### 1.12 srs-service 生词本 501 设计稿（已批准并实现，见 §1.13）

> 以下为设计 PR 时点记录。owner 随后已批准并通过 [已批准设计稿](../services/srs-service/design/srs-notebook-设计稿.md) 实施，当前状态与验收见 §1.13。

- **要解的阻塞**：全链路验收中 `POST /read/articles/a_000037/notebook` 返回 HTTP 200 包络但 `added:[]`、`failed:[{word_id:"w_00000545",code:90003,message:"srs-service responded 501"}]`，`GET /srs/notebook` 直接 501/90001。`notebook_entries` 未获批，四个路由 handler 全部是占位；v2 设计只剩「一用户+词一行、软删、可重加」建议，没字段/约束/索引/回滚；`docs/03` §3.7 还是 v1 bigint 字段；v1 docs09 的 40004 与 v2 不兼容；read 现状仍用用户 token 调公开 add。
- **只出设计，尚未写实现**：新增 [srs-notebook-设计稿](../services/srs-service/design/srs-notebook-设计稿.md)（状态待评审），冻结 D1–D9：只加 `svc_srs.public.notebook_entries`，一 `(user_id, word_uid)` 一行，`removed_at` 软删，再 add 复用；每次 add 覆盖最近 `source` 并刷新 `added_at`（持续 active 重加也刷新）；公开 source=`srs|reading|manual`，内部只接受 `reading`；删除对不存在/已删也 200 `removed:true`（v1 40004 作废）；不创建 `user_words`/`review_records`/`daily_draws`、不调 train、不查 word-service/无跨库 FK。
- **目标表与接口**：设计目标 DDL 见 [docs/03 §3.7](03-db-schema.md#37-notebook_entriesv2-生词本扩展表已建表并部署) 与设计稿 §2.2：`user_id bigint`、`word_uid varchar(32)`、`source varchar(16) CHECK`、`added_at/removed_at timestamp without time zone`，UTC 表达式 `now() AT TIME ZONE 'UTC'`，唯一 `(user_id,word_uid)`，两个 active 部分索引，属主 `svc_srs`。目标契约见 [docs/02 §4.2](02-api-contract.md#42-生词本已实现并部署)：用户 `GET /srs/notebook?source=&page=&page_size=`（active、`added_at DESC, word_uid DESC`、含 total）、`POST /srs/notebook/add`（原子 upsert，返回 word_id/source/added_at）、`DELETE /srs/notebook/{word_id}`（幂等软删）；内部 `POST /srs/internal/notebook/add` 仅 service token `srs:notebook:write`，body `{user_id:<number>,word_id,source:"reading"}`。read 实现时改用 `ServiceTokenProvider` 调 internal，不再透传用户 Authorization，响应形状不变。
- **审批与验收（设计时点记录；后续见 §1.13）**：设计稿 Q1–Q3 请 owner 明确批准 D1–D9、新表/DDL、给 read-service 的 service client 增 `srs:notebook:write` 并改走 internal；批准并合并设计 PR 后，才另开实现 PR 同交 migration + baseline、临时库回放、srs/read 测试、真实网关联调与清理（A1–A9）。本 PR 只改文档，**无代码、无 migration/baseline、无部署、没有可宣称通过的实现验收**；批准前 4 条路由仍 501，实施阻断登记 B-19。

### 1.13 srs-service 生词本实现、上线与真实数据验收（2026-12-16）

- **依据与批准**：owner 于 2026-12-16 明确批准 [srs-notebook 设计稿](../services/srs-service/design/srs-notebook-设计稿.md) 的 D1–D9/Q1–Q3（并同意不必等待设计 PR 合并先实现）；设计 PR #66 已合并到 `b1368db`。实现分支 `feat/srs-notebook` 把 4 条既有路由从 501 占位替换为真实读写：`GET /srs/notebook`、`POST /srs/notebook/add`、`DELETE /srs/notebook/{word_id}` 与内部 `POST /srs/internal/notebook/add`；路径不变，未加自动收集/批量加入复习/历史事件。
- **数据层**：新增 `svc_srs.public.notebook_entries`（owner `svc_srs`；`id` identity、`(user_id,word_uid)` 唯一、`source` CHECK、`added_at` UTC 默认、`removed_at` 软删；两个 active partial index），[migration](../db/migrations/202612161540__srs__add_notebook_entries.sql) 与 [03-svc_srs baseline](../db/baseline/03-svc_srs.sql) 同步（4→5 表）。用空临时库分别回放 old baseline→migration 与 new baseline，均得同构 5 表；临时库已删。B 机迁移前有 `pg_dump` schema 快照，未手改其他库/表。
- **语义**：一用户一词一行；重复 add（包括仍 active）覆盖最近 `source`、刷新 `added_at`、清 `removed_at`；DELETE 只软删 active，重复/不存在均 200 `{word_id,removed:true}`（v1 40004 作废）。公开可写 source=`srs|reading|manual`，内部只接受 `reading`；身份只取已验签 token 数值 `sub`，公开 body 的 user_id 被忽略。**按已批准 D2/D6，生词本不创建 `user_words`/`review_records`/`daily_draws`、不调 train，也不因此进入复习队列；原 P0 第 2 条「加入生词本→次日复习」仍未实现/未通过，需另行设计验收。**
- **鉴权与 read 改造**：read 的 `SrsPort.addNotebook` 不再透传用户 Authorization，改用自身 `ServiceTokenProvider` 的 service token 调内部 add；auth 的 read-service client 仅新增 `srs:notebook:write`，其他服务没有该 scope。网关对 `/srs/internal/*` 仍是 403/30001；read 用户响应仍 `{added,failed,total,succeeded}`，部分失败不丢整包。负例：用户 token 打 internal、service token 打 public、缺 scope 的 service token 均 403/30001；无 token 401/20001；非法 page/source/word/user_id、内部 source 非 reading 为 400/10001。
- **测试与部署**：srs `go test -count=1 ./...` 本地 **31 passed / 1 skipped**（需 `SRS_TEST_DATABASE_URL` 的真库集成用例，真实库由 A1–A9 验收覆盖），0 fail；read `npm test` **86 passed / 6 skipped（92）**，typecheck/build 通过。B 机更新 `/opt/srs-service/srsd`（sha256 `2c5160a59e9c6c6283ce08932e328a82461132701b952b753b4915176aef5419`）与 read dist 并重启；生词本 migration 已应用，8 unit active/running、`NRestarts=0`，仅 gateway `0.0.0.0:80`，服务端口仍全回环。
- **真实网关验收（08:34–08:45Z，一次性用户 u_000012 与 u_000013）**：**69/69 断言通过**，脱敏证据在 ignored `.local/notebook-acceptance-evidence.json`（sha256 `31ea16850d00c19510614aac82827adb343c3fc97ae8b93fb7c89298ea616abd`，不入库）。覆盖 A1 schema/migration；A2 空列表、排序、分页、过滤及非法 query；A3 add/重加（一行、source/added_at 刷新、UTC 时间，学习三表仍 0）；A4 软删幂等、重加复用同 id；A5 两用户隔离与鉴权/scope/gateway 负例；A6 经网关 `POST /read/articles/a_000037/notebook` 加 `w_00000545` 得 `added:[w_00000545], failed:[], total:1, succeeded:1`，`GET /srs/notebook?source=reading` 与 DB 可读、无 501；A7 internal 非法参数 400；A8 8 并发 add 得单一 active 行且 UTC 不随 X-User-TZ；并发/DB session 非 UTC 下时间仍正确。
- **清理/收尾**：删除两个一次性用户的 auth accounts/sessions、user_settings、srs 全部测试数据与 read 残余后，复核 accounts=0/auth_sessions=0/service_clients=3，user_settings=0，`svc_srs` books=8 / user_words=0 / review_records=0 / daily_draws=0 / notebook_entries=0，read articles=55 / canvas=0 / logs=0，stats.daily_snapshots=0；8 服务 active，监听与基线与验收前一致。远程 staging/临时文件已删，仅留 root-only 部署备份。该 69/69 是生词本范围，不代表原始四服务 P0 全绿。
### 1.14 文档对齐现行后端与前端接入索引（2026-12-16，仅文档）

- **触发/范围**：前端开工前对照现行实现、契约和真实验收审计文档。本轮只改文档，**不改代码、配置、DDL 或部署**；字段仍以 [docs/02](02-api-contract.md) 为唯一权威。
- **现行前端入口**：[09-前端接口冻结清单.md](09-前端接口冻结清单.md) 原 v1 冻结清单（`session_id`、`expires_at`、数字 `book_id`、旧字段及生词本 40004 等）已整体重写为《前端接入索引（当前后端）》；保留原路径、无旧 anchor 依赖。写明已上线/未交付项、鉴权与时区、生词本不进入复习队列（D2/D6）、`degraded` 处理和依赖。根 [README](../README.md) 的旧 `dev-up.ps1`/`smoke_srs.py` 快速开始与过时索引同步更新。
- **历史与现状分层**：[docs/14](14-数据库设计v2.md)、[docs/08](08-srs-决策与接口增补.md)、[docs/10](10-记单词代码导读.md) 加历史文档横幅（原文保留，不当现行契约）；[docs/03](03-db-schema.md) 抬头与全局约定改为以实际 baseline/migration 为准，不再把通用约定写成每张表逐列事实。[网关 README](../deploy/gateway/README.md) 路由表补齐 words/read/stats 与拒绝规则。
- **机器可读规格**：旧 srs v1 OpenAPI 移至 [docs/api/archive/srs-service-v1.openapi.json](api/archive/srs-service-v1.openapi.json)（内容原样归档，校验 sha256 不变）；新增 [docs/api/README.md](api/README.md) 说明 user/stats 为现行快照、train 仅内部，**当前无可信的 srs/auth/word/read OpenAPI**；`scripts/dump_openapi.py` 是旧 FastAPI 导出法，不适用于当前 Go 服务。
- **新登记阻塞，均未修**：**B-20** 开发期网关 HTTP `:80` 且无 CORS 响应头/OPTIONS，浏览器跨域不能直接联调（本地同源代理，正式上线需域名/HTTPS/CORS）；**B-21** 网关 `client_max_body_size 64k` 与 read 画布序列化上限 256KB（docs/02 §6.5）冲突，大画布经网关可能被 nginx 413，尚未实测 413、需评审配置并回归。事实来自 tracked [nginx.conf](../deploy/gateway/nginx.conf)，本轮不改配置。

### 1.15 学习流程设计稿 v2（2026-12-17，仅文档，待评审）

- **触发/范围**：主链路 UX 讨论定稿「一条学习流程、三条队列、用户只设一个数 N」；v2 把新词学习与队尾首次回忆纳入。更新 [20-学习流程设计稿 v2](20-学习流程设计稿.md)、配图 [SVG](img/20-study-flow.svg)，新增 [可点击 HTML 骨架](20-学习流程骨架/index.html)；只改文档，**不改代码、契约、DDL、seed 或部署**。阅读链路不在本稿。
- **定稿要点（v2）**：待复习队列 / 新词队列 → 今日任务队列（当地自然日首次进入时构建、当天固定，总量 ≤ N）；顺序 复习段 → 新词学习段 → 队尾回看段。新词学习只学，学完入队尾「待首次回忆」，不占新名额、不写 FSRS；队尾首次回忆三档（没想起 → again / 想得费劲 → hard / 直接想起 → good），这是 `state_before=null` 的首次评分，得到 S0/D0，`next_review_at`=当地次日 00:00；Again 也写，不计「记住」、当天不重测、次日到期。复习评「忘记」仍回队尾，离开时用最后一次评分送 FSRS；当天没做完的 N 不滚存。
- **待评审**：评审通过后再同步 [00-PRD](00-PRD.md)、[06-fsrs](06-fsrs.md)、[02-api-contract](02-api-contract.md)、[09 前端接入索引](09-前端接口冻结清单.md) 与实现；本轮不改现行契约。§3 无新增阻塞。

### 1.16 阅读画布与 L2 语法拆分实现（2026-12-17；2026-12-18 已上线）

- **范围与依据**：按 [22-阅读画布与语法拆分实施设计稿](22-阅读画布与语法拆分实施设计稿.md) 实现阅读器前端与 read-service L2；不改 FSRS/SRS 调度，不新增 L3、自动收集或第三方标注插件。
- **数据层**：新增 `svc_read.grammar_parse_cache`（共享 `(text_hash,parser_version)` 结果缓存）与 `user_article_grammar_items`（用户×文章 L2，`item_id`、anchor/hash、版本、结果 JSON）；migration [202612172010__read__grammar_layers.sql](../db/migrations/202612172010__read__grammar_layers.sql) 与 [05-svc_read baseline](../db/baseline/05-svc_read.sql) 同步。临时 PostgreSQL 回放了空库 baseline、旧 baseline + migration，结构与对象数一致；未动 B 机真库。
- **后端**：`read-service` 现有 8 条 P0 + 3 条 L2（GET 整层、POST 按选区拆分、DELETE 幂等）；LLM 走 OpenAI 兼容 Chat Completions，固定 `deepseek-chat`、`response_format:{"type":"json_object"}`、单次调用无自动重试，20s 上游超时 / 25s 路由上限；缓存、严格 JSON schema 校验、旧项相交替换与正文变更淘汰均在服务端。API/字段/错误码见 [docs/02 §6.8](02-api-contract.md#68-语法拆分l2get--post--delete)，表结构见 [docs/03 §5.4–§5.5](03-db-schema.md)。
- **前端**：[Reader 前端（独立前端仓库 reader/）](https://github.com/Taler97/retain-the-word-frontend/tree/main/reader)（React+TypeScript+Vite，base `/reader/`）提供文章列表、阅读页、真实 DOM 正文 + 同坐标系 SVG 层、L0/L1/L2 图层开关、画布工具、自动保存/409 冲突、选区整句/整段扩展与显式语法解析（30s 客户端中止），异常不吞 L1 数据。交互编辑范围为文本高亮，其他既有标注类型只读渲染并原样保留。
- **验证**：read-service `vitest` **113 passed / 6 skipped（119）**，`typecheck`、`build` 通过；新增语法领域 11、LLM 客户端 2、HTTP 契约 14 用例。`reader/` Vitest **63 passed（8 文件）**，`typecheck`、`build` 通过；Playwright 用本机 Edge 与模拟同源接口跑 **5 passed**（登录/原 History、选区与单飞/重开、失败保留旧层/重试、overlay 几何对齐、409 两动作）。以上为 2026-12-17 本地验证；2026-12-18 上线与浏览器验收见 §1.19（仍未调用真实 LLM）。
- **配置/上线状态**：新增 `GRAMMAR_LLM_BASE_URL`、`GRAMMAR_LLM_API_KEY`、`GRAMMAR_LLM_TIMEOUT_MS` 已进 [env 示例](../services/read-service/deploy/read-service.env.example)；2026-12-18 已部署 `/reader/` 静态站；受保护 env 仍未配置真实 key，POST parse 维持 502/90004 的预期降级（§1.19）。
### 1.17 v2 学习流程后端落地设计稿（2026-12-17，仅文档，已合并 PR #74）

- **触发/范围**：回答「按 v2 做，后端影响面多大、具体怎么改」。[22 · v2 学习流程后端落地设计稿](22-v2学习流程-后端落地设计稿.md) 给出固定计划快照、计划项状态机、study_attempts 幂等账本，以及 user 的 N 设置和 stats 指标口径。**只新增设计文档**，不改代码、配置、契约、DDL 或部署。
- **结论**：主改 srs-service（日计划、会话、评分、降级语义重做），连带 user-service（daily_new_words → daily_remember_limit）与 stats-service（日指标不再从 review_records 推，改看 study_attempts）；不改 FSRS 算法，不新增服务。待评审：compute 不可用 fail-closed、统计与 streak 口径、skip 下线、设置字段命名；三张新表只为结构提案，数据层另走审批。

## 2. 交汇接口（改动必须双方确认）

| 编号 | 方向 | 接口 | 现状 | 待定 |
|---|---|---|---|---|
| X1 | srs → word | 取词详情 / 批量简版 | 契约已写 | 无 |
| X2 | read → srs | 批量查学习状态（判定生词） | 契约已写，已按 `POST /srs/internal/states/batch` 实现并经真实阅读请求联通；旧 GET 端点 deprecated | 无 |
| X3 | trainer → srs | 导出复习记录（P2 训练入口） | ✅ 参数与字段白名单已定义（[02](02-api-contract.md) §4.1） | 无 |
| X4 | read → srs | 生词本内部写入（`POST /srs/internal/notebook/add`，`srs:notebook:write`） | ✅ 2026-12-16 已实现并经网关验收（§1.13）：read 改自身 service token，不再透传用户 token | 无（D2/D6：不写学习记录、不进入复习队列） |

## 3. 阻塞项

| 编号 | 阻塞项 | 卡住谁 | 需要谁拍板 | 状态 |
|---|---|---|---|---|
| B-1 | **分层口径冲突**：库里 `freq_band` 是 2000/2000/2000 三等分，PRD 定义是前 50% / 50–85% / 85–100%（即 50/35/15） | srs 抽词、word 灌数 | B 线 | ✅ 已按真实词频重切 **3000 / 2100 / 900**（[seeds/02](../seeds/02_word_freq_band.sql)，生成器 [build_word_bands.py](../seeds/build_word_bands.py)）。2026-12-11 在 B 机执行：1952 行改档，重复执行为 0 行变更；v2 重建后在装载时按 `freq_rank` 重新分档（[16](16-数据装载决策.md) §1.5） |
| B-2 | 新词首评要不要调 `train.compute`（首评时还没有 stability/interval） | srs submit、train 入参 | A 线 | ✅ 方案已定并实现于本分支（[22](22-v2学习流程-后端落地设计稿.md)、[06](06-fsrs.md) §7）：首评三档调 compute 只算 S0/D0，`next_review_at` 由 srs 固定为下一当地日 00:00；compute 不可用 fail-closed；2026-12-18 已上线并通过 E2E（§1.19） |
| B-3 | 生词率推荐区间：PRD 4.1 说 2–5% 优先，4.3 分级又说 ≤3% 是"轻松" | read 排序 | 产品 | ⛔ 未决 |
| B-4 | `word_relations`、`word_examples` 全空，单词详情页 P0 不完整 | word 详情 | B 线 | ✅ 已补：关系 21,723（同义 20,805 + 反义 918）、例句 71,434（覆盖 16,417/17,178 词）；仍 761 词无例句、6,073 词无关系（[16](16-数据装载决策.md) / [18](18-Tatoeba例句补充.md)） |
| B-5 | `fsrs_params_universal` 空，`compute` 无参数可用 | srs 主流程 | A 线 | ✅ 已灌 v1（[seeds/01](../seeds/01_fsrs_params_universal.sql)，FSRS-6 / 21 权重），公式与黄金用例见 [06-fsrs.md](06-fsrs.md) |
| B-6 | 一个词形可命中多个词（`saw`/`left`/`wound`）；v2 `words.form_index` 用 GIN 索引，设计上「由上层消歧」，但契约 `/words/internal/normalize` 只返回一个 | read 生词率 / word 归一 | B 线 | 🚧 设计稿给出方案：`normalize` 保留单值 `best` + 追加 `matched[]`（[词汇服务-后端设计稿](../services/word-service/design/词汇服务-后端设计稿.md) §2.6），待评审后改 [02](02-api-contract.md) §3 |
| B-7 | DDL 无版本管理 | 联调互等 | 双方 | ✅ 已建 [db/baseline/](../db/baseline/)，流程见 [db/README.md](../db/README.md) |
| B-8 | compute 不可用时 srs 怎么办（原文档要求"本地兜底"，等于公式两份） | srs 主流程 | A 线 | ✅ 定为**降级不兜底**（[07](07-fsrs-architecture.md) §7），04 手册 §4 已同步 |
| B-9 | `user_fsrs_models` 缺 `training_task_id` / `algorithm_version`，模型与训练任务只能靠时间猜 | P2 模型追溯 | A 线 | ⛔ 需一次 migration |
| B-10 | `srs-service` 代码仍按 v1 表（`user_books`/`learning_states`/`sessions`/`daily_draw_words`/`notebook_entries` 等）查询，v2 库已重建为 4 张表（books/user_words/review_records/daily_draws） | srs 联调/运行 | A 线 | ✅ v2 Go 已合并 PR #58，只读写 4 张 v2 表，真实 PostgreSQL 仓储用例通过；旧 Python 已删除；2026-12-16 已部署 B 机并做真实冒烟（§1.8） |
| B-11 | `user-service` 设置接口仍读写 `current_book_id`；v2 已加 `current_book_uid`，[15](15-v2-跨库改造.md) 要求双读并优先新列 | user 设置 / srs 选书 | A 线 | ✅ owner 2026-12-16 确认无真实用户后直接切 Go：只读审计 `current_book_id` 全 NULL、`current_book_uid=b_cet4`、`needs_remap=0`；清理 migration 已应用，旧列/占位设置已删，v2 设置接口只用 `current_book_uid` |
| B-12 | `user-service` / `srs-service` 技术栈定稿为 Go，现有 Python 实现（16 / 187 单测）需按 Go 重写；srs 重写时一并适配 v2 的 4 张表（B-10） | 两个服务的交付 | A 线 | ✅ srs Go 已合并 PR #58并部署，user-service Go v2 已实现并部署（[设计稿](../services/user-service/design/user-service-v2重写设计稿.md)）；旧 user/srs Python 已删除；word/read/train 已上线，四服务完整验收与生词本阻塞见 §1.9 |
| B-13 | `svc_read.articles` 缺署名/出处/许可字段，外部阅读素材无法合规记录 | 阅读文章导入 | 双方（已同意） | ✅ 2026-12-15 加 `author`/`source_url`/`license` 三列（migration + baseline），并灌入 55 篇公版文章，见 §1.6 |
| B-14 | 独立鉴权服务 `auth-service` 需要自有库/角色/表（`accounts`/`auth_sessions`/`service_clients`），当前 `svc_auth` 尚未建立，账号仍在 `svc_user.users` | `auth-service` 实现与切换 | A 线（2026-12-15 聊天中已明确同意建库/建表） | ✅ 2026-12-15 B 机建 `svc_auth` 库/角色，迁 migration（3 表/9 索引/2 触发器），baseline 07 由 pg_dump 导出；真库 store 用例通过；owner 2026-12-16 确认无真实用户，不迁移 `svc_user.users`，随 user-service 切换清理 |
| B-15 | `user_settings.user_id` 仍外键引用旧 `svc_user.users(id)`，auth-service 新账号没有旧 users 行，首次懒建设置行会失败 | user-service 重写切换 | A 线 | ✅ owner 2026-12-16 确认直接切换并清理；[migration](../db/migrations/202612160930__user__drop_v1_legacy.sql) + [baseline](../db/baseline/01-svc_user.sql) 已落盘并临时库回放，B 机已应用，旧 FK/users 已删除，空 `user_settings` 可用；上线后真实用户首次读设置已跑通 |
| B-16 | stats-service 旧快照没有时区键，`study_minutes`/`reading_count`/`avg_new_word_rate` 无可信数据源；read 不写 `reading_logs`，SRS 无 `degraded`；`/stats/reading`、`/stats/model/effect` 无法交付 | stats P0 设计 | A 线（设计 PR #63 已合并） | 🟡 P0 已实现并部署（2026-12-16，§1.10）：today/learning curve 实时聚合（[stats 设计稿](../services/stats-service/design/stats-service-设计稿.md)），`daily_snapshots` 不读不写、无 DDL；P1 forecast 仅冻字段未实现，reading/model effect 仍阻塞，另找上游补齐后再立契约 |
| B-17 | user-service 设置响应的 `updated_at` 把 Asia/Shanghai 本地墙钟标成 UTC（示例 API 2026-12-16T14:07:14.925Z = 真 UTC 06:07:14Z，快 8 小时） | 前端显示/比较用户设置时间 | A 线修复 | ⛔ 2026-12-16 全链路验收发现，详见 §1.11 |
| B-18 | 首评偶发 `degraded:true`：`w_00000892` 首评 200 但 stability/difficulty=null，随后同用户其他首评、手动 compute 与重启后首次复习均正常未复现；根因待查 | srs 首评质量/统计 | A 线排查 | 🟡 2026-12-16 全链路验收发现（§1.11）；本分支 v2 已删除降级写空 S/D 的路径，统一 fail-closed 503/90002；2026-12-18 已上线，本轮 E2E 未复现（§1.19） |
| B-19 | srs 生词本 4 条路由原为 501：`notebook_entries` 未建表；v1 40004 与 v2 冲突；read 仍用用户 token 调公开 add | srs/read P0 第 2 条验收 | A 线 owner（数据层 + service scope） | ✅ 2026-12-16 已解决：owner 批准 [srs-notebook-设计稿](../services/srs-service/design/srs-notebook-设计稿.md)；加 1 表 + 2 partial index、4 路由与 read internal service token 上线，69/69 真实验收（§1.13）。D2/D6 明确不创建学习记录/不进复习队列，原 P0「次日复习」另有缺口 |
| B-20 | 开发期网关只监听 HTTP `:80`，nginx 未配置 CORS 响应头/OPTIONS；不同源的浏览器前端不能直接联调 | 前端远程联调、正式上线 | owner（域名、HTTPS、CORS 白名单） | ⛔ 2026-12-16 文档对齐发现，详见 §1.14；开发期走同源代理，上线前补 |
| B-21 | 网关 `client_max_body_size 64k` 低于 read 画布契约 256KB 序列化上限，大画布经网关可能先被 nginx 413（非 JSON 信封） | 前端画布保存 | A 线网关配置 / owner | 🟡 2026-12-18 网关 client_max_body_size 已调至 256k 并 reload（§1.19）；尚未专门实测 413 |
| B-22 | 新词「秒了」快捷动作（#89 历史实现）：owner 已确认仅新词卡片右上角有按钮、正常占 N 名额、之后不再复习/不再抽到；owner 2026-12-18 说「开工」，按 Q3 请示视为批准 `skipped_at` + quick_known stage 的数据层与 stats 口径 | srs 新词体验 / 排期 | owner | ✅ PR #89 已合并（62f7394，§1.20），并随统一 v3 于 2026-12-19 上线（§1.24）；仅新词限制已被 [26 · 统一学习流程](26-统一学习流程设计稿.md)（§1.22，已合 #91）取代——v3 恢复永久退出并扩展到所有词，另加秒杀名单，实现见 §1.23/§1.24 |
| B-23 | **统一学习流程 v3 的数据层改动**：study_plan_items.state 5→3 并改 CHECK、删 kind 及其 CHECK；study_plans 删 initial_review_count / initial_new_count；study_attempts 新增可空 choice / elapsed_ms、choice+用时→rating 与 10s 特例的 CHECK、idx_sa_pending（排除 instant）并放宽 first_recall 允许 easy；stats 的 rating 白名单需允许 first_recall easy（无结构改）。另加 GET /srs/quick-known 秒杀名单与 plan 时区次日 00:00 的 sweeper。见 [26 §2.8](26-统一学习流程设计稿.md)。 | srs-service、stats-service、学习前端、实施排期 | owner 已授权实现 | ✅ owner 2026-12-19 说「开始实现吧已经合并了」= 批准按已合并设计开工；[migration](../db/migrations/202612190800__srs__unified_study_flow.sql) + [baseline](../db/baseline/03-svc_srs.sql) 已随 PR #92 合并并应用于 B 机（10 表，回放 + 生产 E2E 见 §1.24）。上线暴露直切遗漏 #89 的 stage_check，13:21 已生产热修；仓库前向回补 [202612191330__srs__quick_known_stage_check.sql](../db/migrations/202612191330__srs__quick_known_stage_check.sql) 待修复 PR 合并、不改 baseline |
| B-24 | **monitor-service 监控设计待评审**（v2）：新增 Go `monitor-service`、`svc_monitor`（4 指标表 + 2 管理员表）、`svc_auth.login_events`、`study_attempts(created_at,user_id)` 索引；网关新增不含 query 的 JSON 日志与 `/auth/internal` 403，并开公网 `/admin/` 与 `/admin/api/*` 后台。口径已确认（含 quick_known、注册不算登录、Asia/Shanghai、访客摘要留 30 天）；看板为独立管理员账户 + MVP 三组图表，待评审。见 [设计稿](../services/monitor-service/design/monitor-service-设计稿.md)。 | 上线后运营监控 / 实现排期 | owner（设计评审；DDL 须另行明确同意） | 🟡 设计稿 v2 待评审（2026-12-23，§1.34）；批准前不写实现、migration、baseline |
| B-25 | **邮箱验证码注册的数据层改动**：新增 svc_auth.auth_email_codes 一表（每个归一化邮箱一行，保存码哈希、过期、错误次数与发送窗口）；新注册成功时同事务写 accounts.email_verified_at，已有账号不回填。授权记录与方案见 [RFC](../services/auth-service/design/邮箱验证码注册设计.md) 与 §1.35。 | auth-service、注册接口与前端（另仓） | owner 已明确同意数据层（2026-12-24） | 🟡 实现与本地验证完成，PR 待评审（§1.35）；未部署 |
| B-26 | **trainer 公式镜像与 [07 §1](07-fsrs-architecture.md) 共享 core/ 的要求不一致**：当前无 core/ 且 B 机不能装 PyTorch；实现暂用 torch 镜像 + parity test 护栏（§1.36） | trainer 实现评审/后续公式维护 | owner | 🟡 待评审：接受护栏或先补共享 core |

### 1.18 srs v2 学习流程实现（2026-12-17 本地实现；2026-12-18 已上线，见 §1.19）

- **范围与依赖**：按 [PR #74](https://github.com/Taler97/retain-the-word/pull/74) 的 [22 设计稿](22-v2学习流程-后端落地设计稿.md) 在 `feat/srs-v2-study-flow` 实现 srs / user / stats 跨服务改造；本分支基于 [PR #75](https://github.com/Taler97/retain-the-word/pull/75) 的 `feat/read-grammar-canvas`（阅读画布 + L2，§1.16），并合并 main（含已合并的 #74）；PR base 指向 #75，合并顺序 **#75 → 本分支**。以上为 2026-12-17 实现时点；2026-12-18 上线见 §1.19。
- **数据层**：新增 [study_plans migration](../db/migrations/202612172230__srs__study_plans.sql) 与 [user daily_remember_limit migration](../db/migrations/202612172235__user__daily_remember_limit.sql)，同步 [03-svc_srs baseline](../db/baseline/03-svc_srs.sql)（8 表）、[01-svc_user baseline](../db/baseline/01-svc_user.sql)。临时 schema 回放：旧 baseline→migration 与新 baseline 均 8 表 / 90 列、列差异 0；回放后临时 schema 已删，本机 `svc_srs.public` 仍为旧 10 表。
- **srs 行为**：`GET /today` 只读；`POST /study/enter` 建/恢复当日固定计划（到期旧词优先，余量 5:3:2，N 来自 user 设置）；`learn-complete` 不写 FSRS，入队尾 `waiting_recall`；`grade` 按队首阶段处理，旧词 again 不调 compute 只回队尾，首评三档 compute 后下一当地日 00:00 到期；compute 不可用 fail-closed 503/90002；`operation_id` 幂等与冲突 409/10002；新增 `GET /internal/study-attempts/export`。旧 draw/session/skip 路由已退役，README/API 同步。
- **user / stats 联动**：user-service 字段/CHECK/接口/OpenAPI 全部改为 `daily_remember_limit`（5–50，默认 20）；stats-service 日指标与 streak 从 `study_attempts` 导出计算，只使用 review/first_recall 的 distinct 词；上线时已给 stats client 增加 `srs:attempts:export` 并保留 `srs:states:read`（§1.19）。
- **验证**：srs 无测试库全包通过（40 PASS / 4 SKIP / 0 FAIL）；指向迁移后的临时 schema 44 PASS / 0 SKIP / 0 FAIL；user-service 全包 `go test` 通过；stats `python -m pytest -q` 116 passed；read-service（#75 基线）113 passed / 6 skipped；全量相对链接检查（532 个）0 断链；3 份 OpenAPI JSON 解析通过。以上为 2026-12-17 本地验证；2026-12-18 上线与真实网关验收见 §1.19。
### 1.19 PR #74 / #75 / #76 上线与验收（2026-12-18，已部署）

- **授权与执行**：owner 批准 [23 上线变更审批单](23-后端上线变更审批单-74-76.md) 后，按 §3 顺序完成 3 份迁移、stats scope 单行更新、4 个后端服务发布、Reader 与新前端静态发布及网关更新；详细计数和时间线见 [23 §6](23-后端上线变更审批单-74-76.md)。
- **数据层**：`svc_read` 新建 grammar 两表并删空旧缓存；`svc_srs` 新建 study 三表，成为 8 表；`svc_user` 将 `daily_new_words` 改名为 `daily_remember_limit`。stats-service 的 scopes 改为 `srs:attempts:export` 与 `srs:states:read`（仅 1 行 UPDATE）。迁移前备份在 B 机 `/root/rtw-rollout-20261218/backup/`。
- **应用与网关**：user / srs / stats / read 新版本依次启动且 readyz 200；`/opt/app`（v2 前端）和 `/opt/reader`（Reader SPA）上线，`/app/`、`/reader/` 可访问。网关 `client_max_body_size` 调至 256k（B-21），未做其它业务改动。**未配置 LLM key**：语法 parse 的 502/90004 属预期降级，不是上线失败。
- **真实网关 E2E**：一次性账号验证注册/登录/刷新、无计划只读、enter → 5 次 learn-complete → first_recall（again/hard/good 边界）→ 完成、review again 回队尾、幂等重放与 409 冲突、503/90002 fail-closed 后同 operation 重试成功、today/streak/曲线/掌握分布，以及设置、词书、阅读列表和 Reader；浏览器 UI 验证 5 词完整学习、结果/完成页、Today/Progress 同步与空正确率「—」。
- **清理与残留**：验收后按 user_id 清除 2 个账号及全部测试数据（auth_sessions 3、user_settings 2、study_attempts 71、study_plan_items 45、study_plans 3、review_records 45、user_words 25、notebook_entries 1）；清理后 accounts 0、user_settings 0、SRS 用户表 0，books 8、articles 55、service_clients 3 不变。真实语法解析待配置 key 后验收；B-20 的正式域名 / HTTPS 仍待 owner。

### 1.20 「秒了」新词快捷动作实现（2026-12-18，feat/srs-quick-known，PR #89，已合并 62f7394；已由 v3 取代，见 §1.24）

- **触发/范围（owner 已确认）**：四六级词书常碰到初高中已会的词；只有新词卡片右上角有「秒了」按钮；永久退出，之后不再复习也不再抽到；仍然正常计算名额（今日已记住 +1、占 N，不补抽）。设计稿 [docs/25](25-秒了-设计稿.md) 已随设计 PR #80 合并（2026-12-18）；按 D1–D8 实现。
- **srs 行为**：新增 `POST /srs/study/quick-known {word_uid, operation_id}`，只接受当日队首 `kind=new`、`state=waiting_learn`。置 `done_remembered`、`queue_rank` 不变、`remembered_count` +1 并占 `planned_n` 名额；写 `user_words.skipped_at`（`fsrs_state`/`next_review_at` 为 null）使该词永久退出复习和新词候选；写一条 `study_attempts(stage=quick_known, rating=NULL, review_record_id=NULL)`。不调 compute、不写 FSRS/`review_records`，无 503 compute 分支；已有 `user_words` 行、非队首、状态不符、无计划/已结束/非当日及 `operation_id` 冲突为 409/10002，非法参数 400/10001；已接受 op 重放返回当日最新 StudyView，失败不占 op。不恢复旧 /skip，不做 easy/批量/撤回/补抽。
- **数据层**：新增 [202612182115__srs__quick_known.sql](../db/migrations/202612182115__srs__quick_known.sql) 放宽 `study_attempts_stage_check`（+quick_known）与 `study_attempts_stage_rating_check`（`quick_known AND rating IS NULL`），同步 [03-svc_srs baseline](../db/baseline/03-svc_srs.sql)。临时库：旧 baseline→migration 与更新 baseline 结构签名一致（182 行），约束探针接受 quick_known+NULL、拒绝 quick_known+good；未动 B 机真库。
- **stats 口径**：stats-service [srs.py](../services/stats-service/app/srs.py) 接受 `quick_known` 且只接受 rating null；它照常把当日算作活跃日/streak，不计 `new_learned`、`reviewed_count`、`correct_rate`、mastery，也没有单独「秒了次数」字段；states batch 仍只查 review/first_recall。
- **文档**：docs/02 §4 加接口、状态机与导出 stage；docs/03、09、srs API/README、stats README 同步。Q4 旧 skip 描述未改（未获单独确认）：[PRD §3.1](00-PRD.md) 与 [README](../README.md) 和 [20](20-学习流程设计稿.md)/[22](22-v2学习流程-后端落地设计稿.md) 的冲突仍待清理。
- **验证（2026-12-18，本地/临时库，未部署）**：srs 无测试库 40 PASS / 8 SKIP / 0 FAIL，临时迁移库 48 PASS / 0 SKIP / 0 FAIL（新增 4 个 quick-known 集成用例：永久退出与名额、守卫无写、并发单一接受、次日不重抽）；stats `python -m pytest -q` 120 passed（+4）。全部 Go 包与 Python 测试通过；相对链接检查 54 个文件、596 条链接、0 断链。尚未做合并后部署、真实网关 E2E 或上线验收。
- **回滚**：按 docs/25 §4，只需撤路由/入口并回退代码，保留宽 CHECK、stats 白名单与已落库 skipped/quick_known 数据；不得删数据或缩回 CHECK。没有已接受 quick_known 行时才可按设计稿给的 SQL 恢复旧 CHECK。

### 1.21 后端审查 1–10、12 号修复实现（2026-12-18，整合 PR #90，已合并 e173086；随统一 v3 于 2026-12-19 上线）

- **依据与拆分**：按已合并的 [24 设计稿](24-后端审查1-10-12号修复设计稿.md)（PR #81）分服务实现后，按 owner 要求整合为单个 PR #90（分支 `fix/backend-review-1-12`）。原 6 个实现 PR #87 auth（#1 #2）、#82 srs（#4）、#83 word（#3、#10/#12 word 侧）、#84 train（#5 #6）、#85 read（#10/#12 read 侧）、#86 reader/（#7 #8 #9）已关闭并各留指路评论。
- **范围**：auth 时间入参归一 UTC，会话吊销写路径按账号行串行；srs 按请求头时区当地日取今日计划；train 导入落真实 store 并按 FSRS-6 bounds 逐项校验 21 个权重；word 关系反查补齐对称关系、并发信号量 finally 归还、传输层解析错误映射；read 归还并发信号量并映射解析错误；reader 无画布时保留阅读壳、加载失败可重试、自动保存串行补发最新修订并在卸载前 flush。
- **合并最新 main**：#82 先合并了 PR #89（quick-known）并解决测试文件冲突，把 #4 的请求时区日判定同样用到 `SubmitStudyQuickKnown`；整合分支随后合并了最新 main（62f7394）与 6 个实现分支，并把 05 文档改动一并带入。
- **验证（整合分支）**：auth `go test ./...` 真库 27 PASS / 0 FAIL / 0 SKIP；srs `go test ./...` 真库 50 PASS / 0 FAIL / 0 SKIP；word 真库 11 文件 / 78 passed；read 真库 13 文件 / 136 passed；reader 9 文件 / 73 passed；train `pytest` 141 passed（另 1 个 `tests/test_auth.py::test_http_scope_boundary_and_user_token_rejected` 的 `state.auth_verifier` setup error 在 main 同样存在，本 PR 未改该文件；deselect 后 141 passed）；word/read tsc 两个配置与 build、reader `tsc --noEmit` 与 vite build 通过。无 DDL/migration/baseline 变更。

### 1.22 统一学习流程设计稿 v3（2026-12-19，PR #91 已合并 f37bc6b；实现见 §1.23）

- **设计稿**：新增 [26 · 统一学习流程设计稿](26-统一学习流程设计稿.md) 与 [SVG 流程图](img/26-unified-study-flow.svg)。按 owner 2026-12-19 的更正，所有词走同一条「三选一」流程：单词卡同时给 **「秒了 / 不认识 / 认识」** 三个选择，底部是 10 秒流动倒计时；任一选择都先进入单词详细页，再由底部「下一个」前进。**「秒了」是永久退出旁路**：不再学习、不再复习，进入可查询的「秒杀名单」，仍计当天任务完成一项，不调 compute。本稿取代 v2 的「秒了→easy」和旧批时机，也取代 [25 · 秒了](25-秒了-设计稿.md) 的仅新词限制及 [20](20-学习流程设计稿.md) / [22](22-v2学习流程-后端落地设计稿.md) 的新旧词分阶段规则；已随 PR #91 合并（f37bc6b），并进入实现（§1.23）。
- **选择、用时与 FSRS**：`elapsed_ms` 由前端单调时钟量得（0–10000）；认识 <2s→easy、2–<5s→good、≥5s→hard，不认识→again。10 秒到点不自动提交，三按钮仍可点；此后认识→easy、不认识→again、秒了仍走退出，不再记 good/hard。`first_recall` 新写允许 easy，review 的 again 也进 compute/写 record，不再回队尾。详见 [26 §2.3–§2.4](26-统一学习流程设计稿.md)。
- **批次 compute**：正常 answer 只写 pending attempt（choice=unknown/known），不调 compute；next 只确认详情→done，永不 compute。**全完成**：使 `answered_count == total_items` 的最后一条 answer，在同一事务内用本计划全部 pending 正常 attempts 一次 `POST /train/fsrs/compute-batch`（≤50 条）；成功才写 records/回填/user_words（随后 next 才 closed），失败 503/90002 整条 answer 回滚可同 op 重试。**部分完成**：计划时区次日 00:00 由 srs 内常驻 sweeper 提交已完成 pending 子批，enter 到期补结兜底；**0 完成 / 全秒了**不发空批；秒了（stage=quick_known）永不上 compute。旧 learn-complete / grade / quick-known POST 同版退役，新增 GET /srs/quick-known 秒杀名单。详见 [26 §2.4–§2.5](26-统一学习流程设计稿.md)。
- **数据层与影响面**：见 [26 §2.6](26-统一学习流程设计稿.md)（compute-batch 契约）、§2.8（数据层）与 §3–§5（影响面/回滚/验收）。数据层登记为 B-23：`study_plan_items.state` 5→3、删 `kind` / 初始计数，`study_attempts.choice/elapsed_ms` 按 choice 与用时阈值映射 rating 的 CHECK、待结部分索引（排除 instant）；`user_words` / `review_records` 结构不改，`first_recall` 白名单需接受 `easy`。还新增 `GET /srs/quick-known` 名单与当地次日 00:00 的 sweeper（非结构改）。owner 2026-12-19 已授权按该设计开工，数据层授权与实施见 §1.23。**设计 PR #91 无代码、migration、baseline 或 seed 改动**，不改变当时线上流程。
- **设计合入时线上状态**：§1.20 的 #89（62f7394）与 §1.21 的 #90（e173086）已合并、未部署，线上仍是 v2；实现分支见 §1.23，部署前不改线上。

### 1.23 统一学习流程 v3 实现（2026-12-19，feat/srs-unified-study-flow，PR #92 已合并 47b0233；2026-12-19 已上线，见 §1.24）

- **依据与范围**：按已合并的 [26 · 统一学习流程设计稿 v3](26-统一学习流程设计稿.md) 实现 srs / train / stats 改造；owner 2026-12-19 说「开始实现吧已经合并了」= 批准开工并授权 B-23 数据层。实现 PR #92 已合并（47b0233），并于 2026-12-19 上线、通过真实网关验收（§1.24）；以下保留合并前本地/临时库验证记录。
- **srs 学习流程**：所有词同一流程 `waiting_answer → showing_detail → done`。`StudyView` 改为 `timing`（10000 / 2000 / 5000 毫秒常量）+ `current_head.phase`，不再返回 `remembered_count` / 初始计数 / `stage` / `state` / `queue_rank`。`POST /srs/study/answer {word_uid,choice,elapsed_ms,operation_id}` 三选一：`instant` 永久退出、`unknown`→again、`known` <2s→easy、2–<5s→good、≥5s→hard；10 秒到点不自动提交，之后 `known`→easy、`unknown`→again；`POST /srs/study/next {word_uid}` 只把详情确认成 `done`，永不 compute。旧 `learn-complete` / `grade` / `quick-known` POST 同版退役。
- **秒了与秒杀名单**：`instant` 可对所有词使用，仍计当天完成一项。事务内写 `study_attempts(stage=quick_known, rating NULL, choice=instant, elapsed_ms, review_record_id NULL)`，清 `user_words` 的 FSRS 状态/计数并写 `skipped_at`（已有行保留原 `book_uid`），不写 `review_records`、不调 compute。新增 `GET /srs/quick-known` 分页名单（`skipped_at DESC, word_uid DESC`，经 word-service 批量补 `WordRef`，只读、不可移出）；word-service 不可达返回 503/90002。
- **批次 compute**：正常 `answer` 只写 pending attempt（`choice=unknown|known` 且 `review_record_id IS NULL`），`next` 不触发 compute。使 `answered_count == total_items` 的最后一条 answer 在同一事务内把本计划全部 pending attempts 一次 `POST /train/fsrs/compute-batch`（≤50 条），成功才写 `review_records`、回填 `review_record_id`、更新 `user_words`；失败 503/90002 整条 answer 回滚，可同 `operation_id` 重试。部分完成由常驻午夜 sweeper 在**计划时区**次日 00:00 交已完成子批，`enter` 到期补结兜底；0 完成 / 全秒了 / 只有 instant 不发空批。`reviewed_at` 取 attempt 的 UTC 创建时间，首评 `next_review_at` 取计划当地次日的 00:00。
- **train**：新增 `POST /train/fsrs/compute-batch`（1–50 项、同一 `user_id` 一次加载参数快照，逐项同一 FSRS 函数，结果保持 item 顺序，任一非法整批 400/10001；参数缺失或损坏 500/90001，不做硬编码兜底）；原单条 `/train/fsrs/compute` 保留兼容但新 srs 不再调用。审查补丁把参数、model_kind、params_version 收进一次 `store.snapshot()`，避免三读混快照。
- **stats**：`first_recall` rating 白名单加入 `easy`，更新会拒绝 easy 的旧测试并补回归；`states/batch` 缺少无当前 FSRS 状态的词（pending first_recall 尚无 `user_words`，或历史已学词后秒了清空状态）不再判 502/坏包——合法省略，仅不计 `mastery_distribution`；计分公式、`quick_known` 只计活跃/streak 不计已学与正确率的口径不变。
- **数据层（B-23）**：新增 [202612190800__srs__unified_study_flow.sql](../db/migrations/202612190800__srs__unified_study_flow.sql)，同步 [03-svc_srs.sql baseline](../db/baseline/03-svc_srs.sql)：`study_plan_items.state` 五值→三值、删 `kind` 及两个 CHECK；`study_plans` 删两个 initial 计数字段；`study_attempts` 加 `choice` / `elapsed_ms` 及映射 CHECK、放宽 `first_recall` 允许 `easy`、新增排除 instant 的 `idx_sa_pending`；`user_words` / `review_records` 结构不改。旧 `skipped_at` 沿用；临时库「旧 baseline→migration」与新 baseline 回放通过后删除临时库。
- **审查修正**：跨时区进入新当地日时，待结正常 attempt 的词被排除出复选/抽词候选，避免重复抽中 pending first_recall 导致后来永久 503；`StudyReviewCandidates` 与 `StudyUnavailableWordUIDs` 同步排除 pending。stats 缺状态误判与 train 参数快照另见上两条。
- **验证（2026-12-19 上线前，本地/临时库）**：srs 真库 `go test -json ./... -count=1` 全包通过：**54 个顶层测试 PASS / 0 SKIP / 0 FAIL**（含子测试 137 个 pass），config / domain / httpapi / repo / service 全绿（service 含学习集成用例与跨时区用例）；stats `121 passed`；train `156 passed / 7 skipped`（未设真库 DSN 时跳过 store 真库用例）；全量相对链接检查 55 文件 / 674 链接 / 0 断链；`git diff --check` 通过。
- **未做/下一道门槛**：实现 PR 评审合并；合并后再走部署审批与真实网关验收；不自动合并、不部署，不改 B 机。前端三选一与秒杀名单页尚未接入（另线）。

### 1.24 统一学习流程 v3 上线与验收（2026-12-19，已部署）

- **发布与数据层**：owner 批准后按 [26 §3](26-统一学习流程设计稿.md) 顺序发布 main 47b0233（后端，含 PR #92）与独立前端 fe8c18f（前端仓库 PR #1）：train 13:10:39 CST、stats 13:11:01 CST 先行，13:12:28–30 CST 切 srs /opt/srs-service/srsd 并同批替换 /opt/app；srs `/healthz` `/readyz` 200，8 个 systemd 单元 active。切换前备份在 B 机 `/root/rtw-rollout-20261219/backup/`（pg_dump + schema + 旧文件），临时库恢复校验通过；at-cutover 再备份。应用 [202612190800__srs__unified_study_flow.sql](../db/migrations/202612190800__srs__unified_study_flow.sql) 后 svc_srs 10 表：items130 从旧五态映射为 done52 / waiting_answer78，attempts160 的 choice/elapsed 均 NULL，review_records52、user_words52 不变，backup_items130 / backup_plans8，idx_sa_pending 存在。
- **上线瞬态缺陷与回补**：v2→v3 直切未单独应用 #89 的 [202612182115__srs__quick_known.sql](../db/migrations/202612182115__srs__quick_known.sql)，生产 `study_attempts_stage_check` 仍只允许 review/first_recall/learn；首条 instant answer 因此 500/90001（SQLSTATE 23514）。13:21:14 CST 只热修该 CHECK 为四值（不改数据），随后回归通过。仓库补前向 migration [202612191330__srs__quick_known_stage_check.sql](../db/migrations/202612191330__srs__quick_known_stage_check.sql)；临时库回放旧 v2 baseline → v3 migration 后复现 23514，应用该文件后接受 `quick_known`/instant 与 `first_recall`/easy（回滚探针行后 attempts=0），临时库已删；此回补待 PR 合并，baseline 已正确无需改。
- **真实网关 E2E · Plan A（20 词）**：新 plan（Asia/Shanghai，local_date 2026-12-19，planned_n=total=20）按 20 条答案覆盖三选一/边界：unknown/again 5、known/easy 5、known/good 4、known/hard 5、instant 1。最后一条 answer 触发一次 compute-batch（19 条，一次结算），得 attempts20、review_records19、user_words20、skipped1；record 19 条均 hint none、reviewed_at=attempt.created_at、state_before NULL；首评 next_review_at 全为计划次日当地 00:00（DB 2026-12-19 16:00:00 UTC）。instant 词 w_00002033（kingdom）清空 FSRS 且 skipped，GET /srs/quick-known 第 1 页 total1、越界空、page=0 400/10001；同 op 同载荷重放、异 choice 409/10002、末次 next closed/head null、之后重放返回最新 closed 视图均通过。
- **真实网关 E2E · Plan B（部分完成 + 午夜 sweeper）**：把测试 plan 的 local_date 回拨到昨日，建立 2 个到期 review + 3 个新词的 5 词计划，完成 3 条答案（review easy、first_recall easy、quick_known instant）且不就最后一词触发整批。到计划时区次日 00:00（测试时钟）后不调用 enter，常驻 sweeper 自动提交已完成 pending 子批：records=2（review/easy、first_recall/easy），3 项 done、未答的 2 项保持 waiting_answer，未伪造 done；reviewed_at 均取 attempt.created_at。随后 stats today 返回 new_learned20、reviewed_count1、correct_rate1.0、streak_days1、mastered0，curve mastery total19（learning14、familiar5），缺当前 FSRS 状态的历史词不再 502。
- **清理与结论**：一次性测试账号 uid28 及 SRS/SVC_USER/SVC_STATS/SVC_AUTH 测试行按归属清理，清理后全局计数恢复 plans8/items130/attempts160/review_records52/user_words52、orphan_plan_items0；8 单元 active，stats `/readyz` 200。真实生产 Plan C（0 完成不提交）未单独跑，由单元/集成测试覆盖。统一 v3 上线完成，后续回补 migration 走独立修复 PR（不自行合并）。

### 1.25 学习入口频段轻量读取（2026-12-20，方案 A 已通过隔离验收、未部署）

- **设计稿**：新增 [27 · 学习入口频段轻量读取设计稿](27-学习入口频段轻量读取设计稿.md)（PR #94）。推荐先做方案 A：word-service 新增只返回词频段的内部只读接口、SRS `bandsFor` 切换；带版本的进程内缓存待 A 复测后再议，Redis 仅在多实例/重启预热有实测需要时评审。
- **实现（实施分支，未部署）**：word-service 新增 `POST /words/internal/freq-bands` 与 `findWordBands`（只查活动词的 `word_uid`+`freq_band`，1–4,096 上限），SRS `clients.BatchWordBands` 与 `bandsFor` 切换；`/internal/batch` 与 `BatchWords` 保留给 quick-known 等 WordRef 调用。无进程内缓存、Redis、并行扇出，无 DDL/migration、新依赖或生产部署。
- **验证（本地 + rtw_lt_* 隔离测试库）**：SRS 真库 `go test ./... -count=1` 全绿（含 4,097 去重分块、NULL/missing、失败回滚集成用例）；word `npm test` 11 文件/85 用例全绿（含新增 contract/integration），`npm run typecheck`、`npm run build`、`go build ./...` 通过。
- **隔离验收（唯一部署切到 rtw_lt_*，测试后已恢复生产）**：按设计稿 §5.2 用同一 entry-only JMX 跑 1/5/10/20/40 线程、每点先恢复 7 库快照。1 线程 study_enter 平均 102.85 ms（基线 296.4，−65.3%，门槛 ≤207.5）通过；5 线程平均 QPS 14.870（基线 4.63，+221.2%，门槛 ≥5.10）通过。1,419/1,419 全部 HTTP 200、0 失败；真实入口 20 项→closed E2E 通过，同账号同日期旧版计划与新计划的 20 词顺序逐项相同。5 线程起吞吐平台约 15–16.5 QPS，40 线程 CPU 94.8% 且 SRS 成为主要 CPU（word 0.87→0.25 核），说明方案 A 只抬升入口、整体饱和尚未解决；后续首先剖析 SRS/PG，不默认 Redis。每点 n=1、基线非交错，仅为方向性门槛证据。


### 1.26 阅读语法 parse 的 LLM 调用链 mock 验证（2026-12-20，实现 PR 待评审，未部署）

- **范围**：不调用真实 DeepSeek（B 机仍无 `GRAMMAR_LLM_*` 配置）。新增 [grammar-llm-mock.test.ts](../services/read-service/test/integration/grammar-llm-mock.test.ts)：本机 `node:http` mock 一个 OpenAI 兼容 `/chat/completions`，串起真实 Fastify route → GrammarService → HttpGrammarGenerator → mock → 输出校验 → KyselyGrammarRepository → 临时 PostgreSQL（回放 baseline，结束即删）。
- **覆盖**：成功路径断言请求 URL、Bearer 鉴权、固定 model / messages / temperature / response_format，translation trim 与 labels 排序，cache 与 L2 两张表落库，GET 回读，二次 POST 缓存命中（LLM 次数仍为 1），DELETE 仅清 L2 后再 parse 仍不调模型。失败路径（非 JSON / 非法 tag / 空翻译 / 多余字段、上游 HTTP 500 且不泄漏上游正文、mock 延迟 3s 遇 400ms 超时、缺 API key 0 次请求）均 502/90004 且不写缓存或 L2。
- **浏览器端到端补验（2026-12-20，一次性本地 harness，不提交）**：用种子 `a_000051`《The Happy Prince》第 1 段第 1 句（248 字符），在真实阅读页选中整句并点「拆分语法」；路径为 mock Chat Completions → 真 Fastify / GrammarService / HttpGrammarGenerator → 临时 PostgreSQL → Vite → Chromium。断言 translation 与 24 个标签显示、L2 overlay 出现；点「宾语从句」后仅该标签的 rect 高亮；刷新后 grammar 回读保留且 LLM 请求仍为 1。截图与明细留在 `.local/grammar-e2e/rendered.png`、`evidence.json`（gitignore，不提交）。
- **端到端发现并修复**：Fastify 5.12.x 的 `request.signal` 会在正常请求体读完后随 IncomingMessage close 一起 abort，原先延迟的 parse 被误当客户端断开而 502/90004。`grammar/parse` 改用 `reply.raw` close + `writableFinished === false` 构造 disconnect signal，并保留路由内 25 秒 AbortController 超时；新增 2 条真实 HTTP 生命周期回归（正常延迟响应仍 200；真正客户端断开后 signal abort 且不写 cache / L2）。
- **证据**：`npm run typecheck` 通过；`READ_TEST_DATABASE_URL` 指向本地 SSH tunnel 的临时库时，`npx vitest run` **14 files / 143 passed**；不设该变量 **132 passed / 11 skipped**。测试自建并删除 `read_grammar_it_test`；结束时只读核对 `svc_read` 生产表的 cache/items 仍为 0/0、articles 55，与基线一致；未写入生产表。
- **边界**：验证的是 mock 返回下的调用链、真实持久化与前端渲染，不等于真实 DeepSeek 的质量/可用性验收；待实现 PR 评审合入，真实 LLM 验收仍需配置 key。

### 1.27 语法解析切换 Qwen3.8-Flash 设计（2026-12-21，仅文档，已合并 PR #99）

- **设计稿**：新增 [read-service 语法解析 Qwen 适配设计稿](../services/read-service/design/语法解析-Qwen适配设计稿.md)（已合并 PR #99）。推荐 `qwen3.8-flash` + 正文词边界提示 + 关闭 thinking + 最多一次输出纠错，`parserVersion` 升为 `grammar-v2`；模型调用最多 2 次，共享 20s 预算。**仅文档**：不改代码、契约、DDL 或部署；回滚与验收见设计稿 §4–§5。同日用户指示先实现，见 §1.28。

### 1.28 阅读语法 parse 适配千问 Qwen3.8-Flash（2026-12-21，已上线，见 §1.29）

- **依据**：[Qwen 适配设计稿](../services/read-service/design/语法解析-Qwen适配设计稿.md)（设计 PR #99 已合并；按用户 2026-12-21“先做吧”先实现）。实现时栈式 PR 的 base 为 `docs/read-grammar-qwen-adapter`，合并顺序 #99 → #100，二者均已合并。只改 read-service 的代码、测试、示例和文档，不新增依赖，不改 API 形状、前端或数据库。
- **实现**：`GRAMMAR_PARSER` 为 `grammar-v2 / prompt-v2 / schema-v1 / qwen3.8-flash`；`GRAMMAR_LLM_BASE_URL` 默认改为千问 AI 平台北京兼容地址，模型仍不走环境变量。首次 user 消息附原文、词元 UTF-16 下标表和可用边界整数；请求带 `enable_thinking:false`、`temperature:0`、强制 `response_format:json_object`。`GrammarGenerator` 接收 `GrammarMessage[]` 并返回 content 原文；service 只在 2xx 非空输出不是合法 JSON 或未通过校验时追加 assistant 首答 + user 校验错误再调一次，合计最多 2 次、共享 20s deadline；传输错误/超时/abort/无 content 不重试。日志加 `attempt_count`，不记正文和 key。
- **测试**：`typecheck` 通过、`build` 通过（dist 52 文件）；无真库 **139 passed / 12 skipped**；用本地一次性 PostgreSQL 19 临时库（回放 baseline，结束即删）全量 **14 files / 151 passed**。覆盖版本常量、词元/边界（弯引号、缩写、标点）、首次/纠错消息、JSON 与校验失败各一次纠错、共享 deadline、四类非法输出两次后 502 不写库、首次非法第二次合法只缓存最终结果。
- **边界**：本次实现不改数据库与契约形状；上线与真实千问验收见 §1.29，回滚见设计稿 §4–§5。

### 1.29 阅读语法 parse Qwen3.8-Flash 上线与真实千问验收（2026-12-21，已部署）

- **合并与部署**：PR #99、#100 均已合并，`main` 为 `6f0627a`；按合并后 `main` 重新构建 read-service（本地 Node 24 构建，B 机 Node 22.24 运行），备份旧 dist 后替换 `/opt/read-service/dist`，并在 root-only env 追加 `GRAMMAR_LLM_BASE_URL=https://cn-beijing.maas.qianwenaiapi.com/compatible-mode/v1`；重启后 `read-service` active、`/readyz` 200。密钥仍只在 `/etc/read-service/read-service.env`（root:root 0600），未写入仓库或日志。
- **真实网关验收**：一次性用户 `u_000034` 经网关真实调用 Qwen 9 段文本（`a_000037` 原句 + `a_000001` 6 句 + `a_000002` 2 句）。两轮均 HTTP 200、`parser_version=grammar-v2`，标签与下标全部有效；第一轮 9/9 成功，其中 2 条首次输出未过校验、纠错后成功（`attempt_count=2`）；第二轮 9/9 全部缓存命中、`attempt_count=0`、无模型调用。日志无 `grammar generation failed`，每个 text_hash 前缀 1 次未命中 + 1 次命中。
- **缓存与清理**：验收后新增 `grammar_parse_cache` 9 行（`grammar-v2`，按设计保留 TTL）；临时 user 的 auth/session/settings/grammar items 已清理，其余相关计数恢复到验收前；其他 SRS/stats 数据未变。脱敏证据在 ignored 的 `.local/tmp/qwen-grammar-acceptance-results.txt`。
- **边界**：9 段一次性样本文本验收通过，不等同于长期可用性或全量文章质量结论；回滚步骤与旧包、旧 dist、旧 env 的 root-only 备份见部署记录与设计稿 §4。

### 1.30 阅读页重设计、单图拆句与点词即查设计稿（2026-12-22，设计 PR #102 已合并）

- **设计稿**：新增 [29 · 阅读页重设计：正文内单图拆句与点词即查](29-阅读页重设计-单图拆句与点词即查.md)。把本轮讨论的决定整理成待评审提案：正文优先的三列 / 手机单列布局、严格区分拖选与点词、同一张图四阶段点亮、LLM 显式给出谓语 / 主干 / 修饰挂载 `structure`、点击 / 长按单词直接查词。
- **范围**：`reader/` + `read-service`；`word-service` 复用已有 lookup 合同。建议 `parser_version` 升为 `grammar-v3`，旧 v2 不迁移只计 stale；不加表 / 列，不改 lookup 接口。只改本稿与这条台账，不改业务代码 / SQL / seed。
- **原型证据**：本机 gitignored 的 `.local/grammar-split-demo/reader-v2.*` 已过四套 Playwright QA（桌面、手机、lookup、点击 / 长按）；不是已接真实 LLM 或词库的实现。
- **待拍板**：只做单句还是保留整段、旧 14 标签是否退役、译文 / 移除入口、嵌套挂载、ambiguous、token 边界等见设计稿 §7；设计通过前不实现。**已拍板：不采用 PR #97（区间包含树）的内容，已关闭 #97；本稿是唯一推进的方案。** 2026-12-22 用户指示先做后端，见 §1.31；点词查词前端见 §1.32；其余未决项未落地。

### 1.31 read-service 语法结构 grammar-v3 后端（2026-12-22，实现 PR #103 已合并，未部署）

- **依据**：[29 · 阅读页重设计](29-阅读页重设计-单图拆句与点词即查.md)（设计 PR #102 已合并），按用户 2026-12-22「可以先做后端」实现。只改 read-service 的 grammar-v3 domain / prompt / tests / README，并同步 docs/02 / 03；不改 reader/、lookup、DDL、seed 或部署。栈式实现 PR #103 的 base 为 `docs/read-grammar-split-redesign`，按 **#102 → #103** 合并（均已合并）；当前未部署。
- **实现**：`GRAMMAR_PARSER` 为 `grammar-v3 / prompt-v3 / schema-v2 / qwen3.8-flash`。模型根对象严格为 `{translation_zh, structure}`；`structure` 含按阅读顺序的 `trunk` / `predicates` / `modifiers[]`。modifier 为 `tag + attach_to`，状语从句可选 9 值 `logic`；`attach_to` 必须完全落在一个 trunk span 内（当前一层挂载、不可自指）。旧 labels 形状拒收；严格校验覆盖词元/UTF-16 边界、无首尾空白、互不重叠、谓语被主干或修饰块包含、所有英文词元被主干或修饰覆盖、总项 ≤200，并规范化排序。缓存键、GET 的 stale 计数、POST 相交替换、最多一次纠错与 20s / 25s / 30s 预算不变；旧 v2 行不迁移，无 DDL。`resolveAnchor` 仍接受同段整句或整段（设计 Q1 尚未拍板）。
- **测试**：`typecheck`、`build` 通过；`test/unit/grammar.test.ts` 20 passed、`test/contract/grammar.test.ts` 20 passed。`npm test` 无真库 **145 passed / 12 skipped**；连接本机 SSH tunnel 指向 PostgreSQL，用全权角色在内存中构造 DSN 建一次性 `read_grammar_it_test` / `read_it_test`（回放 baseline，结束 DROP），全量 **14 files / 157 passed**；覆盖真实 Fastify → mock Chat Completions → 缓存/L2 的 v3 成功、纠错、非法两次 502、超时不落库。未调用真实模型。
- **边界**：未部署、真实模型未验收；不改前端布局 / lookup / 数据库结构。设计稿 §7 的其余待拍板项（是否收紧为单句、是否退役旧 14 标签、嵌套、移除入口等）留给评审，未擅自定。

### 1.32 阅读页点词查词前端（2026-12-23，实现 PR #105 已合并并上线；前端位置归属有误，见 §1.33）

- **范围**：按 [29 · 阅读页重设计](29-阅读页重设计-单图拆句与点词即查.md) 的「点词即查」切片，只改 `reader/`（错误位置；正确归属见 §1.33）：点击 / 触屏按住约 520ms 词元打开贴着该词元的查词窗；空白、标点、拖动、滚动或形成选区不触发。以完整词元 `form` 发起 `POST /read/articles/:uid/lookup`，用请求序号 + AbortController 丢弃过期响应；查词失败只 toast、不离开正文，查无词条无加入按钮。
- **实现**：新增 `src/domain/wordLookup.ts`、`src/features/reader/WordLookup.tsx` 及测试。显示词元、lemma、词形、音标、词性 / 释义、歧义候选；用 `GET /srs/notebook` 分页确认真实成员状态；`POST /read/articles/:uid/notebook` 按 `added` / `succeeded` 判定成功，失败保留可重试。查词窗外点 / Esc 关闭并还原焦点；视口边界夹紧、上下自动摆放、滚动 / 缩放重新定位。`vite.config.ts` 补 `/srs/` 开发代理（`READER_DEV_SRS_TARGET`，默认 8003）；不改 LLM 拆分布局、grammar-v3 后端、接口或 DDL。
- **验证**：`npm run typecheck`、`npm run build` 通过；Vitest 11 files / 89 passed；Playwright lookup spec 4 passed（补手机选区为空断言后 phone 用例再次通过；全量 e2e 9 passed）。覆盖桌面 / 390px 手机点击与长按、无选区、查词窗几何、已收录 / 未收录 / 歧义词形、成员分页、加入失败重试、502 toast、过期响应中止及 Esc / 外点关闭。截图与几何 JSON 在本地 ignored `.local/word-lookup-qa/`（不入库）。真实网关 / 词库验收见下条上线记录。
- **上线（2026-12-23）**：PR #105 已合并（bdb5ff3）。只更新 B 机 `/opt/reader/` 的 3 个 dist 文件（`index.html`、`assets/index-CiqlVcii.js` 298178 B、`assets/index-BpXPv4YR.css` 21270 B），旧 assets 保留；备份在 `/root/rtw-rollout-20261223-reader/backup/`。`nginx -t` 通过，nginx 配置未改也未 reload，未重启 read-service / gateway。公网 `/reader/` 与文章深链 200 且 HTML 哈希一致，JS / CSS 200 且 immutable。真实网关登录后，桌面 1440×1000 点击 lived 只发 1 次 lookup（200，word_id w_00000265，lemma live，过去式、音标、释义），Esc 移除高亮 / 查词窗；手机 390×844 长按 520ms 查词成功，触发 / 结束均无文字选区，查词窗完整在视口且不挡底部栏。未点加入生词本，未改用户数据；无 console / page / request 失败。几何与文案证据：本地 ignored `.local/rollout-20261223-reader/prod-browser-evidence-20261223.json` 及两张截图。grammar-v3 后端仍未部署。


### 1.33 仓库归属更正：Reader 前端迁到独立前端仓库（2026-12-23，后端 #107 已合并，前端 PR #2 待评审）

- **事实**：Reader SPA 的源码属于独立前端仓库 `retain-the-word-frontend` 的 `reader/`，不在本后端仓库。2026-12-23 的 §1.32 点词查词前端被错放进本仓库 `apps/reader/`、合并 PR #105 并部署到 `/opt/reader/`；用户指出后核实，并撤回进度 PR #106。
- **更正**：57 个 tracked 文件迁到前端仓库 `reader/`，两仓 README 同步；本仓库 `git rm -r apps/reader`，并更正 docs 21 / 22 / 23 / 24 / 29、部署说明、nginx 注释和本台账中的路径；`AGENTS.md` §0 加仓库边界提醒、§9 写事故教训与以后必须。后端 API、数据库、网关规则、`/opt/reader/` 部署路径不变。后端清理 PR #107 已于 2026-12-23 合并（03753f2）；前端迁移 PR #2 仍待评审。
- **验证（迁移后前端 worktree）**：`npm ci`；`npm run typecheck`、`npm test`（11 files / 89 passed）、`npm run build` 通过；`npx playwright test` 对 preview **9 passed**。`index-BpXPv4YR.css`（7f877adfc7551a1278a900913fdb98abd5f959923917d84a04fb924cd0dfedd5）与 `index-CiqlVcii.js`（6e3438ba99ed1be4711175c38e0476b1ba826875f5dce046aea069637e5ae46a）的 SHA-256 与上线 manifest 一致；`index.html` 仅从 Windows 混有 CRLF 归一为 LF（494→481 B），引用的资产名与内容一致。除 `reader/README.md` 外，迁移的 Reader tracked 文件内容与迁移前 `7f90388:apps/reader` 完全一致；相对链接检查通过。

### 1.34 上线后运营监控 monitor-service（2026-12-23，v2 设计稿待评审）

- **设计稿**：[monitor-service 设计稿](../services/monitor-service/design/monitor-service-设计稿.md)（v2）。回答上线后访问 / 登录 / 今日学习人数；全站日计数，不做付费意愿推断，也不把 UV 或账号数当转化率。
- **已确认（owner）**：Go（chi + pgx）；Q1 学习含 quick_known；Q2 注册单列、不算登录；Q3 新开 `svc_monitor`；Q5 固定 `Asia/Shanghai` 日；Q6 访客摘要留 30 天；Q7 不从使用量推断付费意愿。
- **方案要点**：网关额外写不含 query 的 JSON 访问日志（IP 只存 HMAC 摘要）；auth 成功密码登录写 `login_events`；srs 提供 `study_attempts` 按上海日 distinct 的内部聚合。数据缺失保持 null/stale，不能当 0。
- **v2 新增（待评审）**：公网 `/admin/` 运营后台与 `/admin/api/*`，独立管理员账户/会话，独立于 auth-service 用户域；新增 `apps/admin` 与 2 张管理员表（`svc_monitor` 共 6 表），MVP 为三组图表（PV/UV、登录/注册、学习）。入口、会话、CSRF/HTTPS、图表见设计稿 §2.11。
- **状态与边界**：待评审，未写代码 / DDL / 部署；DDL 拟增 `svc_auth.login_events`、srs `(created_at,user_id)` 索引、`svc_monitor` 4 指标表 + 2 管理员表，须按 §3 + 本行登记后再取得 owner 明确同意，未写 migration/baseline。设计稿指出网关现有 403 规则没覆盖 `/auth/internal`，接入前必须补；公网后台依赖 B-20 的 HTTPS 解决。

### 1.35 邮箱验证码注册实现（2026-12-24，RFC PR #114 已合并）

- **依据与授权**：owner 确认按「注册前验证邮箱」范围实施、注册接口必填 `email_code`、无需灰度开关，并明确同意新增 `svc_auth.auth_email_codes` 数据层（2026-12-24）；[邮箱验证码注册 RFC](../services/auth-service/design/邮箱验证码注册设计.md) 经 PR #114 合并（7ae8178）。owner 随后确认「合并了，你可以开始实现了」。
- **数据层**：新增 [migration](../db/migrations/202612241630__auth__email_codes.sql) 与同步的 [07-svc_auth baseline](../db/baseline/07-svc_auth.sql)；新增 `svc_auth.auth_email_codes` 及更新触发器，不改 accounts 列、不回填。临时 PostgreSQL 回放：旧 baseline（3 表）→ migration 与新 baseline（4 表）归一化 schema 逐项一致（65 项签名），主键、CHECK、`set_updated_at` 触发器与探针通过；临时库已删。
- **接口与行为**：新增公开 `POST /auth/email/code`（Resend、6 位码，TTL 600s / 冷却 60s / 单码 5 次错 / 每邮箱 5 次每小时，静默限流防枚举）；`POST /auth/register` 增加必填 6 位 `email_code`，新增错误码 `400/20006`，正确码在新注册同事务写 `email_verified_at`，撞已注册邮箱仍 409/50001 并消费码。验证码只存带 pepper 的 HMAC；网关新增独立 IP 限流；前端改动另仓。
- **验证与状态**：`go test ./... -count=1` 通过（含真实临时 PostgreSQL 的 store 集成：冷却/小时额度/过期/错误次数/并发单次消费/失败计数/调用方取消后状态落盘），fake Resend 与 httptest 覆盖请求契约、错误信封和限流回退；证据 2026-12-24。实现未部署，真实用户收件与 Resend 控制台域名状态仍需 owner 确认（RFC §5）。

### 1.36 离线 FSRS trainer 首次实现与开发机合成验证（2026-12-24，实现 PR 待评审）

- **依据与范围**：[07 · FSRS 训练/compute 架构决策](07-fsrs-architecture.md) 已合并，按用户 2026-12-24「先落实训练服务，用开发机运行做验证」新增独立离线包 `services/trainer/`（`retain-fsrs-trainer`）。不改 train-service 路由、表或契约，不连数据库，不部署。实现包含 fetch 分页客户端、数据链整理、按事件时间切分、PyTorch 可微 FSRS-6 训练、`model.json` 原子落盘和可选 import 候选。
- **实现**：`torch_fsrs.py` 镜像 `train-service/app/fsrs.py` 的常量和逐条公式，`tests/test_torch_parity.py` 12 用例校验标量/可微结果一致；数据按词按时间重建从 `state_before=null` 开始的链，坏 `elapsed_days` 整段跳过并计数；末尾按事件时间留 holdout，只用 train loss 选 best，全批量 Adam + cosine + early stop，权重夹到 LOWER/UPPER 并固定 w19 默认（梯度为 0），输出前 `validate_weights`。fetch 完整翻页且检测 total 变化；train 的 stdout 只有一行摘要，`--quiet` 关闭常规 stderr 诊断，模型字段与 [07 §6](07-fsrs-architecture.md) 一致；可选 import 必须响应 `is_active=false`，不自动 switch。
- **测试**：`python -m pytest services/trainer -o addopts="" -q` → **30 passed in 7.64s**（Windows / Python 3.12 / torch 2.11.0+cu128 / RTX 4060 Laptop，`torch.cuda.is_available()=True`）。覆盖公式 parity、分页、HTTP 鉴权/错误、非法数据、holdout 改善、CLI 输出与不覆盖输入等。
- **合成 E2E（非真实数据）**：seed 20261224 生成 64 词 / 1004 条记录 / 940 个 loss 事件 / 1351 天 / 0 条跳过；本地 mock SRS 导出 `page_size=37` 分页 28 页逐条一致，GPU `cuda` 默认 200 epochs 用时 29.28 s，752 train 事件 / 188 holdout 事件，holdout RMSE 0.000634 vs baseline 0.008184，权重相对默认值已变化；本地 mock import 返回 `is_active=false` 且接收 payload 与 `model.json` 一致；stdout/stderr 不含 token。合成产物在 gitignored `.local/trainer-validation/`。
- **待评审的架构偏差**：docs/07 §1 写明“FSRS 公式只有一份实现（共享 `core/`）”，但仓库当前无 `core/`，train-service 不能装 PyTorch。本实现保留 train-service 标量公式作为运行时源，trainer 用 torch 可微镜像 + parity test 防漂移；这仍是两份公式，不是已批准的新架构，需 owner 决定接受此护栏或先补共享 core 后再合。真实 SRS/train-service 联调与部署未做；开发机合成数据不代表线上模型质量。

### 1.37 新用户词汇清单测试（2026-12-24，待评审）

- **设计稿**：[30 · 新用户词汇清单测试设计稿](30-新用户词汇清单测试设计稿.md)。目的不是定级：**先选书，再从所选词书抽一小份词表，勾出确定认识的简单词，只把这些词沿用现有 `user_words.skipped_at` 的跳过形态**；其余照常进入学习。不评分、不定级、不推荐第一本书，不自动 join 或建计划。**owner 同日追加：秒杀清单里留「恢复」按钮**，所有来源的已跳过词可逐词恢复。
- **方案要点**：学习首页在选书后、首次 `study/enter` 前邀请一次，可跳过；按全局 `freq_band` 三池各最多 10 个、总计最多 30 个。只从当前书的可学词取样，界面仅英文 lemma 与「认识」勾选。勾选词在一个事务里写 `vocab_checklist_states` 和 `user_words` 的 skipped 形态；未勾选零写入，不写 plan / attempt / review，不计 answered_count、不调 compute，不改 5:3:2、每日 N 或已建计划。`complete` 与 `study/enter` 需同一 per-user 锁串行。拟新增 srs 新表 `vocab_checklist_states` 与 `/srs/word-checklist`、`/complete`、`/skip` 三条路由（细节见设计稿 §2）。恢复拟新增 `POST /srs/quick-known/{word_id}/restore`：只 DELETE 当前用户该词 skipped 的 `user_words` 行，回未学候选；不恢复已清空 FSRS，不改历史、清单快照或今日计划；与 complete / skip / study-enter 同 per-user 锁（§2.6）。
- **状态**：待评审；只有本稿与台账，未实现、未写 DDL / migration / baseline。取样数量、一次性状态、并发与验收标准见设计稿；实现前须按 §3 登记并经 owner 同意。`word-service` 只读复用，不改 read / train / auth；前端入口属独立仓库 `retain-the-word-frontend`。恢复入口与验收见 §2.6 / §5 A12–A14。

### 1.38 手机端 Reader 纯阅读布局与手势设计稿（2026-12-24，待评审）

- **设计稿**：[29 · 阅读页重设计](29-阅读页重设计-单图拆句与点词即查.md) 新增 §2.7，并给旧手机口径（底部三键 dock、拖选整句、长按也查词、句子提示开关）标注「被 §2.7 取代」；桌面鼠标选区与同一张图不变。依据用户 2026-12-24「去掉拆开看按钮、保留手势」的决定：手机默认纯阅读，顶栏只留返回 / 标题 / `⋯`；单点 word token 查词，同一词按住 ≥520ms、位移 ≤8px 则用该词所属完整 sentence anchor 拆句；整句由程序吸附，不向 grammar 发半句；⋯ 工具 sheet 收标注 / 字号 / 手势说明，拆句 sheet 默认「主干」。
- **文档范围**：只改 29 和本台账。29 的验收标出桌面范围，改写 A12，新增 A14–A16（手势状态机、手机 sheet、可发现性与无障碍；键盘 / 辅助技术等价入口实现前必须补）；同轮更新 §6 证据边界与 §7 已拍板问题。不改 API / DB / prompt / 实现或部署。
- **证据**：2026-12-24 本地 gitignored `.local/grammar-split-demo/mobile-reader-layout.html`（自包含、无网络）及 QA 只证明手机去 chrome 后的阅读密度和底部 sheet 容器；它写于手势决定前，仍有「拆开看」按钮和句子提示开关，只有单点查词，**未验证长按拆句 / 新状态机，不能当作 A14–A16 证据**。原型使用本地 mock 数据，不是线上实现。

## 4. 基础设施

| 项 | 状态 | 证据 |
|---|---|---|
| 库 + 服务角色 | ✅ | 7 库 7 角色已建（`svc_auth` 于 2026-12-15 建库/建表）；已分别验证跨库连接被拒；口令在 `.local/db-credentials.tsv`（gitignore） |
| 表结构版本化 | ✅ | [db/baseline/](../db/baseline/) 7 份快照 + 角色创建脚本（含 `07-svc_auth.sql`，2026-12-15 B 机建库）；B 机 `svc_word` 4 表 / `svc_srs` 5 表（2026-12-16 加 `notebook_entries`：migration + baseline 同步）；2026-12-18 B 机已应用迁移，`svc_srs` 为 8 表（新增 study_plans/study_plan_items/study_attempts 的 migration 与 baseline）；`svc_user` 于 2026-12-16 清理为仅 `user_settings` 1 张空表，旧 `users`/`current_book_id`/FK 已删除；2026-12-19 统一 v3 migration 后 B 机 `svc_srs` 为 10 表（8 业务 + 2 回滚快照，见 §1.24） |
| FSRS 冷参数 | ✅ | `svc_train` 以自己角色执行 [seeds/01](../seeds/01_fsrs_params_universal.sql)，重复执行仍为 1 行 |
| 词表分档 | ✅ | v2 装载 17,178 词，`freq_band` 按 `freq_rank` 分档（rank≤3000 / ≤5000 / 其余），见 [16](16-数据装载决策.md) §1.5；旧 6000 词重切 SQL（[seeds/02](../seeds/02_word_freq_band.sql)）保留为历史 |
| 技术栈（**按服务定**） | ✅ | 全部定稿：Python（train / trainer / stats）、Go（auth / user / srs / monitor）、TypeScript（word / read）；见 [技术栈选定.md](../技术栈选定.md) 与 §4.1 |
| 训练部署形态 | ⬜ | 计划：离线 trainer 跑 GPU 机，P2 落地；B 机不跑训练（内存不够） |
| B 机容器 | ⬜ | `docker ps` 为空 |
| 代码部署 | ✅ | auth/user/srs/word/read/train/stats 七个服务已部署 B 机（systemd + 回环 `8001`/`8002`/`8003`/`3002`/`3003`/`8005`/`8004`）；开发期网关 `retain-gateway` 已上线（`:80`，`/auth/*`→8001、`/users/*`→8002、`/srs/*`→8003、`/words/*`→3002、`/read/*`→3003、`/stats/*`→8004；各 `/internal/*` 与 `/auth/healthz`、`/words/healthz|readyz` 为 403；train 仅回环不暴露；其余 → gift-web 8090）。stats P0 验收见 §1.10；2026-12-16 生词本 migration 与 srs/read 新版已上线，见 §1.13；2026-12-18 #74/#75/#76 上线，新增 /opt/app、/opt/reader、/app/*、/reader/*，见 §1.19；2026-12-19 统一学习流程 v3 与独立前端已上线（§1.24）。 |
| 迁移工具 | 🟡 | 已随技术栈定：Python→Alembic、Go→goose、TypeScript→node-pg-migrate；当前仍手写 SQL + 定期 squash，流程见 [db/README.md](../db/README.md) |

### 4.1 各服务技术栈

看板只记**状态**；选型理由与实现细节见 [技术栈选定.md](../技术栈选定.md) 与各服务 README（分层规则见 [AGENTS.md](../AGENTS.md) §3.1 的例外条）。
2026-12-15 定稿，按职责分三栈：**Python**（模型/统计）、**Go**（核心业务/身份/运营监控）、**TypeScript**（内容/阅读）；2026-12-23 monitor-service 选 Go（chi + pgx）。

| 服务 | 技术栈 | 状态 |
|---|---|---|
| train-service（compute） | Python（FastAPI） | ✅ 已部署 B 机（服务鉴权已接，写接口生产关闭；见 §1.9） |
| trainer（离线，GPU 机） | Python（PyTorch） | ✅ 已定 |
| user-service | Go（chi + pgx） | ✅ v2 已部署 B 机（旧 Python 已删；见 §1.8） |
| word-service | TypeScript（Node.js + Fastify + zod + Kysely） | ✅ 已部署 B 机（见 §1.9） |
| srs-service | Go（chi + pgx） | ✅ v2 Go 已部署 B 机（§1.13）；✅ 统一学习流程 v3 2026-12-19 已上线（§1.24） |
| read-service | TypeScript（Node.js 22 + Fastify + zod + Kysely） | ✅ 已部署 B 机；生词本已接 srs internal add（§1.13；D2/D6 不进入复习队列） |
| stats-service | Python（FastAPI + asyncpg） | ✅ P0 已实现并部署 B 机（127.0.0.1:8004，网关 `/stats/*`；109 passed；见 §1.10）；✅ v2 口径 116 passed、2026-12-18 已上线（§1.19）；✅ v3 口径 121 passed、2026-12-19 已上线（§1.24） |
| monitor-service | Go（chi + pgx） | 🟡 已定（owner 2026-12-23 同意）；v2 设计稿待评审，未实现（§1.34） |
| auth-service | Go（chi + pgx/sqlc） | ✅ 已定（Go 核心已实现，sqlc/goose 待接） |

**不要求全栈统一**：跨服务只走 HTTP，语言不一致不影响协作，但字段格式必须严格按 [02-api-contract.md](02-api-contract.md)。
只有模型相关的 `train-service` 与离线 `trainer` 被绑在一起——设计上共享同一份 FSRS 公式（[07](07-fsrs-architecture.md) §1）；当前 trainer 首次实现采用 torch 镜像 + parity test，差异待评审（§1.36 / B-26）。stats-service 用 Python 是数据分析场景的选择。
独立鉴权方案已定并纳入 `auth-service`（Go）；`/auth/*` 契约、`svc_auth` DDL 已落 docs/02、docs/03、baseline；user/srs/word/read/train/stats 已统一接入 EdDSA/JWKS 与 service token（2026-12-16）；stats 的 P0 已上线，P1/P2 未交付。

## 5. 更新规则

1. **一个 PR 只改自己负责的服务那几行**，避免两个人改同一处冲突
2. ⬜ → ✅ 必须附证据：PR 链接、单测名，或能贴出来的接口返回
3. 新发现的阻塞当场加进第 3 节，别只放在脑子里
4. 每周五对一次：✅ 补齐、阻塞清点、下周各自做什么
