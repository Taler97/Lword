# v2 重建 runbook（svc_word + svc_srs）

> 目标：同名重建 `svc_word` / `svc_srs`，只建 8 张空表，**不落数据**。
> 另外四个库保留；只有 `svc_user` 加一列，`svc_train` / `svc_read` / `svc_stats` 不动表。
> 执行前必须做 `pg_dump -Fc` 快照；`DROP DATABASE` 不可逆。

## 0. 前提

- 在 B 机上执行，使用 `sudo -u postgres`；
- 已确认 `svc_word` / `svc_srs` 无用户数据（按此前实测；执行前再查一次）；
- 当前没有服务在写这两个库（有则先停）。

## 1. 快照

```bash
STAMP=$(date +%Y%m%d%H%M)
mkdir -p /root/backup
for db in svc_user svc_word svc_srs svc_train svc_read svc_stats; do
  sudo -u postgres pg_dump -Fc "$db" -f "/root/backup/${db}_${STAMP}.dump"
done
ls -lh /root/backup/*_${STAMP}.dump
```

## 2. 同名重建空库

```bash
sudo -u postgres psql -d postgres -v ON_ERROR_STOP=1 <<'SQL'
SELECT pg_terminate_backend(pid)
FROM pg_stat_activity
WHERE datname IN ('svc_word', 'svc_srs')
  AND pid <> pg_backend_pid();

DROP DATABASE IF EXISTS svc_word;
DROP DATABASE IF EXISTS svc_srs;

CREATE DATABASE svc_word OWNER svc_word;
CREATE DATABASE svc_srs  OWNER svc_srs;
SQL
```

## 3. 建 v2 表

```bash
sudo -u postgres psql -d svc_word -v ON_ERROR_STOP=1 -f db/rebuild/word_v2.sql
sudo -u postgres psql -d svc_srs  -v ON_ERROR_STOP=1 -f db/rebuild/srs_v2.sql
```

## 4. 改 `svc_user`

```bash
sudo -u postgres psql -d svc_user -v ON_ERROR_STOP=1 -f db/rebuild/user_v2.sql
```

`svc_train` / `svc_read` / `svc_stats` 不动表；它们只切契约（参数仍在 train、词引用用 `word_uid`）。

## 5. 验收

```bash
# 8 张表：word 4 + srs 4
sudo -u postgres psql -d svc_word -tAc \
  "select count(*) from information_schema.tables
   where table_schema='public'
     and table_name in ('words','morphemes','word_examples','word_relations')"

sudo -u postgres psql -d svc_srs -tAc \
  "select count(*) from information_schema.tables
   where table_schema='public'
     and table_name in ('books','user_words','review_records','daily_draws')"

# srs 不应有 fsrs_params
sudo -u postgres psql -d svc_srs -tAc \
  "select count(*) from information_schema.tables where table_name='fsrs_params'"

# user_id 必须是 bigint
sudo -u postgres psql -d svc_srs -tAc \
  "select data_type from information_schema.columns
   where table_name='user_words' and column_name='user_id'"

# current_book_uid 已加
sudo -u postgres psql -d svc_user -tAc \
  "select column_name from information_schema.columns
   where table_name='user_settings' and column_name in ('current_book_id','current_book_uid')
   order by 1"
```

预期：4、4、0、`bigint`、两列都在（旧列先保留）。

## 6. 回滚

- 重建前快照在 `/root/backup/*_${STAMP}.dump`；
- 服务切回旧库 / 恢复快照：
  ```bash
  sudo -u postgres pg_restore --clean --if-exists -d svc_word /root/backup/svc_word_${STAMP}.dump
  sudo -u postgres pg_restore --clean --if-exists -d svc_srs  /root/backup/svc_srs_${STAMP}.dump
  ```
- `svc_user` 的新列可保留，不影响旧代码。
- 不 seed、不落数据；空库重建失败直接重跑 §2。
