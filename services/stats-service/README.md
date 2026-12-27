# stats-service

> 状态：**P0 已实现并部署**（2026-12-16，B 机 `stats-service.service`，`127.0.0.1:8004`，网关 `/stats/*`）。2026-12-18 起线上使用 SRS v2 `study_attempts` 导出（[docs/core/05 §1.19](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#119-pr-74--75--76-上线与验收2026-12-18已部署)）。2026-12-19 已适配统一学习流程 v3 并随 v3 上线（[docs/core/05 §1.24](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#124-统一学习流程-v3-上线与验收2026-12-19已部署)）：线上已是 v3 统计口径，接受 `first_recall` 的 `easy`，并允许 `states/batch` 省略没有当前 FSRS 状态的词（pending first_recall / 已秒了历史词）；当时本地测试 121 passed。只交付 `GET /stats/today` 与 `GET /stats/learning/curve`；P1 `/review/forecast` 仅冻结字段但未实现，`/reading` 与 `/model/effect` 仍阻塞、未注册路由。契约以 [docs/core/02 §7](../../docs/core/02-api-contract.md#7-stats-service前缀-stats) 与 [docs/api/stats-service.openapi.json](../../docs/api/stats-service.openapi.json) 为准；实现依据为已合并的 [stats-service 设计稿](../../docs/historyDesign/services/stats-service/design/stats-service-设计稿.md)（PR #63）。

只读学习统计服务：P0 按请求从 SRS 的现有内部接口实时聚合，**不写业务数据、不落快照、不触发学习动作**。

## 技术栈

- **Python 3.12**：FastAPI + asyncpg + httpx；PyJWT[crypto] 验 EdDSA/JWKS。P0 没有 schema 变更，不跑 Alembic/migration。
- **鉴权**：验证 `auth-service` 签发的用户 access token（EdDSA JWKS、`iss=auth-service`、`aud=retain-the-word`、`token_use=user`）；只从正十进制数字 `sub` 得到 `user_id`，不接受 `X-User-Id`、query/body 的 `user_id`。无/非法 token 为 401/20001，过期 401/20002，service token 访问用户接口为 403/30001。
- 调用 SRS 内部接口用 auth service client `stats-service` 换 service token，scope 仅 `srs:attempts:export`、`srs:states:read`（部署时必须同步更新 auth-service 的 client scope；不再申请 `srs:reviews:export`）。

## P0 API（已上线，前缀 `/stats`）

所有业务响应统一信封 `{code,message,data}`。`Authorization: Bearer <user access token>` 必需（探活除外）；可选 `X-User-TZ` 为 IANA 时区，缺失/非法回落 `STATS_DEFAULT_TZ`（默认 `Asia/Shanghai`），响应 `timezone` 是实际解析结果。

| 端点 | 说明 |
|---|---|
| `GET /stats/today` | 今日概览：`date,timezone,new_learned,reviewed_count,correct_rate,streak_days,mastered_count,computed_at`；无 query。 |
| `GET /stats/learning/curve?days=` | `days` 默认 30、范围 1–365；`from,to,timezone,points,mastery_distribution,computed_at`，`points` 恰 `days` 天连续日期含零值，`mastery_distribution` 为全史当前掌握度。 |
| `GET /healthz` | 无鉴权，进程存活；返回 `data:{service:"stats-service",status:"ok"}`。 |
| `GET /readyz` | 无鉴权，做 `svc_stats` 的 `SELECT 1`；数据库不可用返回 503/90002。 |

- 其他 query、重复/未知 query 或非法 `days` → 400/10001；SRS 超时/非 2xx/不符合契约 → 502/90003，**不降级成 0 或旧数据**。响应时间统一 UTC RFC3339 毫秒；`date/from/to` 是 `computed_at` 对应时区的本地日期。
- `/stats/review/forecast`（P1）、`/stats/reading`（P1，阻塞）、`/stats/model/effect`（P2，阻塞）不在 P0；这些保留路径不注册，返回 404/40401，不返回 200 空壳。
- 指标固定（v3 沿用）：`new_learned` = 当地日 `stage=first_recall` 的已接受 attempt 覆盖的去重 `word_id`（含 again/hard/good/easy）；`reviewed_count` = 当地日 `stage=review` 的已接受 attempt 条数（含 again 与最终通过）；`correct_rate` 空分母为 `null`，否则 `review` attempt 中 `rating!="again"` 的占比，ROUND_HALF_UP 到 4 位；`streak_days` 按 `study_attempts.created_at` 的任一已接受动作当地日去重（含 learn、quick-known、pending answer、again），与 SRS `/srs/streak` 同口径；`mastered_count` = 当前 states 中 `mastery=="mastered"` 的已学词数。字段级定义、示例与边界见 docs/core/02 §7。 `quick_known` 仅算活跃日/streak，不进 `new_learned`、`reviewed_count`、`correct_rate` 或 `mastered_count`，也没有单独的公开指标。

## 取数链路与库边界

1. `GET /srs/internal/study-attempts/export`：`user_id` 数字、`since=1970-01-01T00:00:00Z`、`until=computed_at` 固定，`page_size=1000` 分页收齐全部已接受动作；按 `created_at` 与稳定顺序校验、去重。日指标和 streak 只从该账本计算（含 `learn`、`quick-known`、`review again`、`first_recall again`；`quick_known` 必须 `rating=null`；无效/失败不入账）。
2. 取 attempt 中 `stage ∈ {review, first_recall}` 的不同 `word_id`（只有这两类建立了可查询的 FSRS 状态；`quick_known` 只有带 `skipped_at` 的 `user_words` 且 `fsrs_state` 为 null，不查），`POST /srs/internal/states/batch` 每次 ≤2000 个、数字 `user_id`，取当前状态并合并；不使用已 deprecated 的 `GET /srs/internal/states/{user_id}`。 **缺失合法**：states 只返当前仍有 FSRS 状态的词；pending first_recall 尚 `user_words` 行或历史已学词后秒了清空状态会缺席，此时不得判 502/坏包，只是不贡献 `mastery_distribution`。
3. P0 不读不写 `svc_stats.daily_snapshots`（现存基线 1 张空表，B 机保持 0 行），无 DDL/migration/baseline 变更；服务自有库仅用于 `/readyz` 的 `SELECT 1`。不跨库直连任何其他服务，不新增上游接口。
4. 没有时间打点，所以不交付 `study_minutes`、完成度、记忆保持率等字段。`study_attempts` 是已接受动作全集，旧 `review_records`/`reviews/export` 里曾有 compute 降级写出的空 S/D 样本，不能作为 v2 统计来源。`study-attempts/export` 固定 `until`，states 是当前快照，二者不承诺跨服务事务。

## 配置

启动时从环境读取，实际文件 `/etc/stats-service/stats-service.env`（root:root 0600）；模板见 [deploy/stats-service.env.example](deploy/stats-service.env.example)。

| 变量 | 默认/必填 | 说明 |
|---|---|---|
| `STATS_DATABASE_URL` | 必填 | `svc_stats` 连接串（仅用于 readyz `SELECT 1`）。 |
| `STATS_AUTH_JWKS_URL` | 必填 | auth-service 的 JWKS URL；部署为 `http://127.0.0.1:8001/auth/.well-known/jwks.json`。 |
| `STATS_SERVICE_CLIENT_SECRET` | 必填 | `stats-service` client 的 secret，只在受保护 env 中。 |
| `STATS_SERVICE_CLIENT_ID` | `stats-service` | auth service token 的 client id。 |
| `STATS_AUTH_ISSUER` | `auth-service` | JWT issuer。 |
| `STATS_AUTH_AUDIENCE` | `retain-the-word` | JWT audience。 |
| `STATS_AUTH_SERVICE_URL` | `http://127.0.0.1:8001` | 换 service token 的 auth 地址。 |
| `STATS_SRS_SERVICE_URL` | `http://127.0.0.1:8003` | SRS 内部接口地址。 |
| `STATS_DEFAULT_TZ` | `Asia/Shanghai` | 缺失/非法 `X-User-TZ` 时的 IANA 回落。 |
| `STATS_HTTP_TIMEOUT_MS` | `5000` | 上游 HTTP 超时（正整数）。 |
| `STATS_DB_TIMEOUT_MS` | `2000` | readyz 数据库探活超时（正整数）。 |
| `STATS_LOG_LEVEL` | `INFO` | 日志级别。 |

## 测试与目录

```bash
# 在 services/stats-service 下；需要 Python 3.12 与 pyproject.toml 中依赖
python3.12 -m pytest -q   # 121 passed（2026-12-19 v3 口径，本分支）
```

- `app/config.py`：配置与校验；`app/auth.py`：EdDSA/JWKS 用户验签；`app/service_token.py`：service token 缓存；`app/srs.py`：SRS HTTP 客户端、严格响应校验与分页；`app/aggregate.py`：时区、日指标、streak、mastery；`app/main.py`：FastAPI 路由/错误信封/readyz；`app/errors.py`：ApiError 与信封。
- `tests/`：`test_config.py`、`test_auth.py`、`test_aggregate.py`、`test_service_token.py`、`test_srs_client.py`、`test_api.py`；`pyproject.toml`；`deploy/` 的 systemd unit 与 env 示例。早期设计稿：[stats-service-设计稿（已归档）](../../docs/historyDesign/services/stats-service/design/stats-service-设计稿.md)。
- OpenAPI：[docs/api/stats-service.openapi.json](../../docs/api/stats-service.openapi.json)。当前只有 P0 的 today/curve 与探活；未实现路径不写入为可调用接口。

## B 机部署（2026-12-16）

- unit：`stats-service.service`（[deploy/stats-service.service](deploy/stats-service.service)）；专用账户 `stats-service`，`WorkingDirectory=/opt/stats-service`，`EnvironmentFile=/etc/stats-service/stats-service.env`，解释器 `/opt/python312/bin/python3.12`（3.12.13），依赖目录 `/opt/stats-service/site-packages`；只监听 `127.0.0.1:8004`。
- 网关：`/stats/*` → `127.0.0.1:8004`，`^/(users|srs|words|read|stats)/internal(/|$)` → 403/30001；网关 unit After/Wants 含 stats-service。healthz/readyz 只在服务根路径（`127.0.0.1:8004`），不是网关路径。
- auth client（2026-12-16 旧部署）：`stats-service`（enabled）仅含 `srs:reviews:export`、`srs:states:read`。本分支上线时须改为 `srs:attempts:export`、`srs:states:read`，并先保证 SRS 已提供 attempts 导出；未同步 scope 会 403/30001。
- 实测 `/healthz`、`/readyz` 200；真实用户链路（空数据→首次自评→到期复习→总复习 18、correct_rate 0.9444、mastered_count 1）及 SRS 停机 502/90003 降级拒绝、时区 LA 日期偏移均验证通过。完整证据、临时用户清理和仍然阻塞的 P1/P2 项见 [docs/core/05 §1.10](https://github.com/Taler97/retain-the-word/blob/cf8224d0c2447faf5354a6f0fc1cde70eb62062a/docs/05-progress.md#110-stats-service-p0-实现上线与真实数据验收2026-12-16)。
