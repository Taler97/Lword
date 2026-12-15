# user-service · 用户设置（A 线）

> 目标职责（2026-12-15 定稿）：用户设置（`/users/me/settings`）与 FSRS 模型状态展示（`/users/me/fsrs-model-status`）。
> 账号、登录、口令、token 签发/校验由独立鉴权服务 `auth-service` 负责；`/users/auth/*` 迁往 `/auth/*`，`/users/me` 迁往 `/auth/me`。
> 现状：仓库内代码仍是迁移前的 Python 过渡实现（含临时账号/登录/token），待按 Go 重写并按上述边界收敛；下文目录、实现细节与接口暂时对应过渡实现。
> 不存学习数据（那在 `svc_srs`），不存词条（那在 `svc_word`）。

## 技术选型（按 AGENTS §3.1 记在本文件）

**Go**（已定，2026-12-15）：chi + pgx/sqlc；数据库迁移 goose。

- 选型理由：身份/用户域，强类型与显式错误处理、标准库加密、并发模型适合鉴权与内部接口。
- **迁移状态**：仓库现有代码是迁移前的 Python（FastAPI + asyncpg）过渡实现，需按 Go 重写；账号/登录/token 部分按独立鉴权方案迁往 `auth-service`，本服务只保留设置与模型状态。
- **鉴权**：用户接口由 `auth-service` 签发的 access token 识别身份；内部设置接口使用 service token（scope：`users:settings:read`）。

### 迁移前 Python 实现（过渡）

| 项 | 选择 | 理由 |
|---|---|---|
| 语言/框架 | Python 3.12 + FastAPI + asyncpg | 与 A 线 `srs-service`/`train-service` 同栈，联调与共用测试夹具成本最低 |
| 密码哈希 | **stdlib `hashlib.scrypt`**（n=2¹⁴, r=8, p=1） | 不引第三方依赖；`password_hash` 存 `scrypt$n$r$p$salt_b64$digest_b64` |
| token | **stdlib HS256 JWT**（hmac + sha256），`app/security.py` | 契约要求「user-service 唯一签发」；与 srs 的 `app/auth.py` 同一格式，**密钥必须同值** |
| 测试 | pytest + `httpx.ASGITransport`（内存仓库）+ 真库集成用例 | 无库可跑 15 个用例；配 `USER_TEST_DATABASE_URL` 再多 1 个真库用例 |

## 目录

```
app/config.py    环境变量（USER_*）
app/security.py  scrypt 哈希 + HS256 签发/校验
app/db.py        asyncpg 连接池（会话时区强制 UTC，D-10）
app/repo.py      SQL 全在这里（users / user_settings）
app/schemas.py   请求体 + 响应字段（settings_payload / iso）
app/service.py   业务编排（不写 SQL）
app/api.py       路由 + 鉴权依赖 + 内部接口校验
app/main.py      lifespan / 异常处理器
tests/           15 个接口+安全用例、1 个真库用例
```

## 接口（前缀 `/users`）

> 迁移说明：下表为过渡实现接口；最终保留 `/users/me/settings` 与 `/users/me/fsrs-model-status`，账号、登录与 `/users/me` 都迁往 `auth-service`（`/auth/*`）。

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/auth/register` | 注册；返回 token + 公开用户信息（`user_id` = `u_000001`） |
| POST | `/auth/login` | 登录；不区分「用户不存在/密码错」，统一 401 |
| GET | `/me` | 当前用户资料 |
| GET/PUT | `/me/settings` | 用户设置（`daily_new_words` 5–50、`fsrs_model_kind` 等） |
| GET | `/me/fsrs-model-status` | 当前模型档位 + 训练进度（训练 P2 前固定 `not_started`） |
| POST | `/internal/auth/verify` | 服务间：校验 token → `user_id`/`user_uid` |
| GET | `/internal/settings/{user_id}` | 服务间：srs 读设置用（字段：`daily_new_words`/`hint_enabled`/`fsrs_model_kind`） |

响应统一信封 `{code, message, data}`；错误码按 docs/02 §0.2：`10001` 参数、`20001/20002` 鉴权、`30001` 无权限、`40002` 不存在、`50001` 冲突、`90001` 内部。

## 关键实现细节

- **token 的 `sub` 是数字 id**（`str(users.id)`）：srs 的 `_to_user_id` 是 `int(str(raw))`，传 `u_000001` 会 401。对外暴露的 `user_id` 仍是 `u_000001`。
- **`user_uid` 回填**：`users.user_uid` 是 NOT NULL+UNIQUE，而 uid 依赖自增 id → 同一事务内先插哨兵 `t<uuid4>`，再 `UPDATE user_uid='u_%06d'`。
- **内部接口**：必须带 `X-Service`；配置 `USER_INTERNAL_TOKEN` 后还要带 `X-Internal-Token`。
- **时区**：连接池 `server_settings={"timezone":"UTC"}`，`datetime` 按 naive-UTC 序列化成 `...Z`（与 srs/train 一致，D-10）。

## 本机启动 / 联调

```powershell
# 1) 建库（首次）：db/README.md 的角色与 baseline 流程
# 2) 起服务
$env:USER_DATABASE_URL="postgresql://svc_user:***@127.0.0.1:5432/svc_user"
$env:USER_JWT_SECRET="dev-only-change-me"   # 必须与 SRS_JWT_SECRET 相同
python -m uvicorn app.main:app --port 8002
# 3) 让 srs 用它（并关掉 X-User-Id 直通）
$env:SRS_USER_SERVICE_URL="http://127.0.0.1:8002"; $env:SRS_INSECURE_DEV_AUTH="false"
```

## 测试

```powershell
$env:PYTHONPATH="<repo>/services/user-service;<python>/Lib/site-packages"
$env:USER_TEST_DATABASE_URL="postgresql://svc_user:***@127.0.0.1:5432/svc_user"  # 可选，加上才跑真库用例
python -m pytest -q        # 16 passed（15 + 1 真库）
```

## 已知限制 / 待办

- `fsrs-model-status` 的训练进度是占位（`not_started`）：训练管线在 P2（docs/07），届时接 `train-service` 的 `training_tasks`。
- 没有 refresh token / 邮箱验证 / 找回密码（契约未定义，属于后续迭代）。
- 没有限流；注册接口公开，部署到公网前要在网关加。
- `/internal/auth/verify` 目前是「校验 token + 确认用户存在」，其他服务也可以自行验签（srs 就是自行验签）。
