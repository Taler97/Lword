-- ============================================================
-- 7 个服务账号 + 7 个库（一服务一角色一库）
-- 目标状态（2026-12-11 已在 B 机实施并验证前 6 个；svc_auth 于 2026-12-15 增加）：
--   · 每个 svc_xxx 角色：LOGIN / NOSUPERUSER / NOCREATEDB / NOCREATEROLE
--   · 每个 svc_xxx 库：owner = 同名角色，PUBLIC 无 CONNECT 权限
--   · 结果：角色只能连自己的库，跨库连接直接被
--     "permission denied for database" 拒绝（已验证）
-- 口令不进版本库：执行前替换下面的 __SVC_*_PASSWORD__ 占位符。
-- 实际口令见 .local/db-credentials.tsv（已被 .gitignore 忽略）。
-- ============================================================

SET password_encryption = 'scram-sha-256';

CREATE ROLE svc_user  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_USER_PASSWORD__';
CREATE ROLE svc_word  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_WORD_PASSWORD__';
CREATE ROLE svc_srs   LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_SRS_PASSWORD__';
CREATE ROLE svc_train LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_TRAIN_PASSWORD__';
CREATE ROLE svc_read  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_READ_PASSWORD__';
CREATE ROLE svc_stats LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_STATS_PASSWORD__';
CREATE ROLE svc_auth  LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD '__SVC_AUTH_PASSWORD__';

CREATE DATABASE svc_user  OWNER svc_user  ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_word  OWNER svc_word  ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_srs   OWNER svc_srs   ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_train OWNER svc_train ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_read  OWNER svc_read  ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_stats OWNER svc_stats ENCODING 'UTF8' TEMPLATE template0;
CREATE DATABASE svc_auth  OWNER svc_auth  ENCODING 'UTF8' TEMPLATE template0;

-- 关闭 PUBLIC 的默认连接权，只留各自角色
REVOKE ALL ON DATABASE svc_user  FROM PUBLIC;
REVOKE ALL ON DATABASE svc_word  FROM PUBLIC;
REVOKE ALL ON DATABASE svc_srs   FROM PUBLIC;
REVOKE ALL ON DATABASE svc_train FROM PUBLIC;
REVOKE ALL ON DATABASE svc_read  FROM PUBLIC;
REVOKE ALL ON DATABASE svc_stats FROM PUBLIC;
REVOKE ALL ON DATABASE svc_auth  FROM PUBLIC;

GRANT CONNECT, TEMP ON DATABASE svc_user  TO svc_user;
GRANT CONNECT, TEMP ON DATABASE svc_word  TO svc_word;
GRANT CONNECT, TEMP ON DATABASE svc_srs   TO svc_srs;
GRANT CONNECT, TEMP ON DATABASE svc_train TO svc_train;
GRANT CONNECT, TEMP ON DATABASE svc_read  TO svc_read;
GRANT CONNECT, TEMP ON DATABASE svc_stats TO svc_stats;
GRANT CONNECT, TEMP ON DATABASE svc_auth  TO svc_auth;

-- 说明：public schema 属主是 pg_database_owner，
-- 因此库属主（svc_xxx）自动拥有该 schema 的建表权，无需额外 GRANT。
-- 已存在对象的所有权由 01~06 的 baseline 脚本中的 ALTER ... OWNER TO 语句体现。
