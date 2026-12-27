# db · 数据库基线

7 个服务 = 7 个独立库，一服务一角色，**无跨库访问**。`svc_auth`（账号/会话/service client）已于 2026-12-15 建库/建表并补齐 `baseline/07-svc_auth.sql`（表设计见 [docs/core/03-db-schema.md](../docs/core/03-db-schema.md) §1）。

## 目录

```
db/
├── baseline/                    # 基线快照 = 当前表结构的权威副本
│   ├── 00-roles-and-databases.sql   # 7 个角色 + 7 个库 + 连接权限
│   ├── 01-svc_user.sql
│   ├── 02-svc_word.sql
│   ├── 03-svc_srs.sql
│   ├── 04-svc_train.sql
│   ├── 05-svc_read.sql
│   ├── 06-svc_stats.sql
│   └── 07-svc_auth.sql
└── migrations/                  # 增量 DDL（按需创建）
```

`baseline` 是 **当前状态的完整快照**，由 `pg_dump --schema-only` 导出，不是手写的。
`migrations` 是**基线之后**的增量。新环境重建 = 先跑 `00`，再按编号跑 `01`~`07`，最后跑 migrations。

## 种子数据

预置数据（不是表结构）放在仓库根的 [`seeds/`](../seeds/)：

| 文件 | 目标库 | 内容 |
|---|---|---|
| [`01_fsrs_params_universal.sql`](../seeds/01_fsrs_params_universal.sql) | svc_train | FSRS-6 通用冷参数，21 个权重，`version = 1` |
| [`02_word_freq_band.sql`](../seeds/02_word_freq_band.sql) | svc_word | 6000 词的 `freq_band` 按真实词频重切 50/35/15（3000/2100/900），幂等；由 [`build_word_bands.py`](../seeds/build_word_bands.py) 生成 |
| [`load_read_articles.sql`](../seeds/load_read_articles.sql) | svc_read | 55 篇 Project Gutenberg 公版阅读文章（4 个级别），含 `author` / `source_url` / `license`；由 [`build_read_articles.py`](../seeds/build_read_articles.py) 生成，按 `article_uid` upsert |

分档口径见 [PRD 3.2](../docs/core/00-PRD.md)：高频前 50%、中频 50–85%、低频 85–100%。
排名取自 ECDICT 的 `bnc` 字段（MIT 协议），生成器可重跑，SQL 只改 `freq_band` 一列，
不动词集，因此 `word_uid`、`word_inflections`、学习记录都不受影响。

按 5:3:2 抽、每天 20 个新词（10/6/4）估算，三档分别约 **300 / 350 / 225 天**抽空，
不会再出现「高频档 200 天见底、配额被迫顺延到低频」的失衡。

原则：

- 每个种子脚本**幂等**，可以反复执行
- 用对应服务的角色执行（`psql -U svc_train -d svc_train -f ...`），顺便验证权限链路
- 版本化的配置（如 FSRS 参数）**新增行**而不是覆盖：`version + 1`，靠 `enabled_at` 保留生效历史

## 现状（历史快照；2026-12-16 仅更新 svc_user 行）

> 下表除 `svc_user` 外的表数/数据为早期快照，尚未逐项重盘，不代表当前状态。`svc_user` 已按 2026-12-16 清理结果更新。

| 库 | 表数 | 角色 | 数据 |
|---|---|---|---|
| svc_user | 1 | `svc_user` | 空（只余 `user_settings`；2026-12-16 已删旧 `users` / `current_book_id` / 外键） |
| svc_word | 4 | `svc_word` | words 6000 / word_inflections 19098 |
| svc_srs | 10 | `svc_srs` | 空 |
| svc_train | 3 | `svc_train` | 空 |
| svc_read | 4 | `svc_read` | 空 |
| svc_stats | 1 | `svc_stats` | 空 |
| svc_auth | 3 | `svc_auth` | 空（2026-12-15 建库/建表） |

已验证：7 个角色均能登录自己的库并拥有全部 DML 权限；任意角色连别人的库会直接被
`FATAL: permission denied for database` 拒绝。口令算法 `SCRAM-SHA-256`。

## 连接

```
# 服务端（B 机本机进程）
postgresql://svc_word:<口令>@127.0.0.1:5432/svc_word

# 容器内（docker bridge 网段，pg_hba 已放行 172.16.0.0/12）
postgresql://svc_word:<口令>@172.17.0.1:5432/svc_word
```

- 口令**只在** `.local/db-credentials.tsv`（已 gitignore），不要写进代码、`.env` 样板、issue 或聊天。
- `pg_hba.conf`：`local` 走 peer；`127.0.0.1/32` 和 `172.16.0.0/12` 走 `scram-sha-256`。
- **禁止用 `postgres` 超级用户跑业务服务**——那会让"一服务一角色"的隔离形同虚设。

## 改 DDL 的流程

1. 本地写好变更 SQL，放到 `db/migrations/`，命名 `YYYYMMDDHHMM__<service>__<简短描述>.sql`，
   例：`202612121030__srs__add_notebook_source_index.sql`
2. 同一个 PR 里改对应的服务代码
3. **不要**只改库不同步文件（`CONTRIBUTING.md` 的硬规定）
4. 每两周 squash 一次：重新 `pg_dump` 覆盖 `baseline/NN-svc_xxx.sql`，把已上线的 migration 删掉，
   让 baseline 始终等于"新环境跑完就能用"的完整状态

## 重新导出基线

```bash
# 在 B 机上
for db in svc_user svc_word svc_srs svc_train svc_read svc_stats svc_auth; do
  sudo -u postgres pg_dump --schema-only --no-comments "$db" > "/tmp/$db.sql"
done
```

导出文件里的 `\restrict` / `\unrestrict` 两行是 pg_dump 的会话保护 token，
每次都不一样，**写进仓库前删掉**，否则每次 diff 都是噪音。

## 尚未解决

- `word_inflections.idx_form` 是普通索引，`saw`/`left`/`wound` 这类形式会命中多个词元，
  而契约 `/words/internal/normalize` 只返回一个——消歧规则待定。
- 时间列是 `timestamp without time zone`，UTC 约定靠应用层保证，库里不做校验。
