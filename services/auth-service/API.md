# auth-service API 文档

> 实现依据：[独立鉴权服务详细设计](../../docs/historyDesign/services/auth-service/design/独立鉴权服务详细设计.md) 与 [邮箱验证码注册设计](design/邮箱验证码注册设计.md)；跨服务字段契约以 [docs/core/02-api-contract.md](../../docs/core/02-api-contract.md) §0.1、§2 为准，本文与实现（2026-12-24）同步。
> 本机/内网地址（B 机）：`http://127.0.0.1:8001`（只回环）。
> 开发期对外地址（经网关，无域名/证书）：`http://<服务器地址>/auth`；`/auth/login`、`/auth/register`、`/auth/email/code` 有网关 IP 限流；`service-token`、`introspect`、`healthz` 不对公网开放。正式环境必须改走 HTTPS。
> 所有时间字段为 ISO 8601 UTC 毫秒字符串；所有响应（除 JWKS）使用统一信封 `{"code":0,"message":"ok","data":...}`。

## 1. 鉴权方式

| 调用方 | 请求头 | token 类型 | 说明 |
|---|---|---|---|
| 用户 | `Authorization: Bearer <access token>` | JWT，`token_use=user` | 由 `/auth/register`、`/auth/login`、`/auth/refresh` 返回 |
| 服务 | `Authorization: Bearer <service token>` | JWT，`token_use=service` | 由 `/auth/service-token` 用 client 凭证换取 |

- **不再接受** `X-User-Id`、`X-Service`、`X-Internal-Token`；开发态同样不接受。
- 用户 token 不能调用内部/管理接口；service token 不能调用用户接口（返回 403/30001）。
- access token 是 EdDSA（Ed25519）JWT，header 带 `kid`；资源服务通过 `GET /auth/.well-known/jwks.json` 缓存公钥后本地验签。
- 验签必须校验：`alg=EdDSA`、`kid`、签名、`iss=auth-service`、`aud=retain-the-word`、`exp`（必须存在、允许 30s 时钟偏差）、`token_use`、`sub` 类型；拒绝 `alg=none`、HS256、缺失 `exp` 等。

### 1.1 用户 access token claims

```json
{
  "iss": "auth-service",
  "aud": "retain-the-word",
  "sub": "1",
  "uid": "u_000001",
  "sid": "<family_id>",
  "token_use": "user",
  "iat": 1765760000,
  "exp": 1765760900,
  "jti": "..."
}
```

- `sub` 是数字 `user_id` 的字符串（内部服务使用）；对外 API 的 `user_id` 字段是 `user_uid`（`u_000001`）。
- `sid` 是 refresh 会话链 `family_id`，用于关联吊销/检查。
- 默认有效期 15 分钟（`AUTH_ACCESS_TTL_SECONDS=900`）。

### 1.2 service token claims

```json
{
  "iss": "auth-service",
  "aud": "retain-the-word",
  "sub": "svc:srs",
  "cid": "srs",
  "token_use": "service",
  "scope": "users:settings:read word:internal:read train:compute",
  "iat": 1765760000,
  "exp": 1765760900,
  "jti": "..."
}
```

- 默认有效期 15 分钟（`AUTH_SERVICE_TOKEN_TTL_SECONDS=900`）。
- 初始 scope：`users:settings:read`、`word:internal:read`、`srs:states:read`、`srs:attempts:export`、`srs:notebook:write`、`srs:reviews:export`、`train:compute`、`train:model:import`、`auth:introspect`。

### 1.3 JWKS

`GET /auth/.well-known/jwks.json` **直接返回**标准 JWKS 文档（不套统一响应信封），`Cache-Control: public, max-age=300`：

```json
{
  "keys": [
    {
      "kty": "OKP",
      "crv": "Ed25519",
      "x": "<base64url 32 字节公钥>",
      "kid": "k1",
      "use": "sig",
      "alg": "EdDSA"
    }
  ]
}
```

密钥轮换时旧公钥可通过 `AUTH_JWT_EXTRA_PUBLIC_KEYS` 保留至少一个 access token 最长有效期。

## 2. 数据模型

### TokenPair

```json
{
  "access_token": "...",
  "refresh_token": "...",
  "token_type": "Bearer",
  "expires_in": 900,
  "refresh_expires_in": 2592000,
  "user": {
    "user_id": "u_000001",
    "email": "a@example.com",
    "nickname": "learner",
    "created_at": "2026-12-15T02:00:00.000Z"
  }
}
```

- `/auth/register`、`/auth/login` 返回 `user`；`/auth/refresh` 不返回 `user`。
- `refresh_token` 是 opaque 随机串（约 43 字符），服务端只存 SHA-256 哈希；默认有效期 30 天。
- 每次 `/auth/refresh` 都会轮换 refresh token；旧 refresh 再次使用会吊销整个会话链（family）。

### PublicUser

| 字段 | 类型 | 说明 |
|---|---|---|
| user_id | string | 对外 ID，`u_000001` 格式 |
| email | string | 小写归一后的邮箱 |
| nickname | string \| null | 昵称 |
| created_at | string | UTC ISO 8601 毫秒 |

## 3. 错误码

| HTTP | code | 场景 |
|---|---|---|
| 400 | 10001 | 参数/JSON 非法、字段未知、邮箱格式/口令策略不满足 |
| 400 | 20006 | 邮箱验证码无效或已过期（错码、过期、已用、错误次数耗尽） |
| 401 | 20001 | 缺少/非法 token、凭据错误、账号不存在（已认证路径） |
| 401 | 20002 | access token 已过期 |
| 401 | 20003 | refresh token 无效/过期/已吊销/复用 |
| 403 | 20004 | 账号已禁用（已认证路径） |
| 403 | 30001 | 无权限（token_use 不符或 service scope 不足） |
| 409 | 50001 | 邮箱已注册 |
| 429 | 20005 | 登录失败触发暂时锁定/网关 IP 限流（含邮箱验证码发送） |
| 500 | 90001 | 服务内部错误 |
| 503 | 90002 | 邮箱验证码暂时无法发送（Resend 或网络失败） |

> 登录失败（未知邮箱、错误口令、禁用账号）统一返回 `401/20001`，不暴露账号是否存在；登录成功后失败计数清零。连续失败默认 5 次锁定 15 分钟，锁定期内登录返回 `429/20005`。
> 邮箱验证码发送按 §4.12 对格式合法邮箱统一返回 200；注册时的验证码错误统一 `400/20006`，验证码发送失败统一 `503/90002`。

## 4. 接口

### 4.1 `POST /auth/register`

注册账号并返回 token 对。不调用 `user-service`（用户设置由 user-service 首次读写时按 `user_id` 懒建）。

请求：

```json
{ "email": "a@example.com", "password": "secret123", "nickname": "learner", "email_code": "123456" }
```

| 字段 | 必填 | 说明 |
|---|---|---|
| email | 是 | 长度 3–128，服务端 trim + lower，简单邮箱格式校验 |
| email_code | 是 | 字符串，恰好 6 位 ASCII 数字（保留前导零）；须与最近发到这个邮箱且未过期、未耗尽的验证码匹配 |
| password | 是 | 8–128 个字符，不能全空白 |
| nickname | 否 | ≤64 字符 |

成功（200）：`data` 为 [TokenPair](#tokenpair)（含 `user`）。
新注册成功时同事务写 `accounts.email_verified_at`；正确验证码但邮箱已注册仍返回 409/50001 并消费该码。错误：400/10001（字段格式不合法）、400/20006（验证码无效/过期/已用/错误次数耗尽）、409/50001、429/20005（后续限流）、500/90001。
响应头带 `Cache-Control: no-store`。

```bash
curl -sS -X POST http://127.0.0.1:8001/auth/register \
  -H 'Content-Type: application/json' \
  -d '{"email":"a@example.com","password":"secret123","nickname":"learner","email_code":"123456"}'
```

### 4.2 `POST /auth/login`

请求：

```json
{ "email": "a@example.com", "password": "secret123" }
```

成功（200）：`data` 为 [TokenPair](#tokenpair)（含 `user`）。
错误：401/20001（凭据错误/未知邮箱/禁用账号）、429/20005（锁定）、400/10001。
响应头带 `Cache-Control: no-store`。

```bash
curl -sS -X POST http://127.0.0.1:8001/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"a@example.com","password":"secret123"}'
```

### 4.3 `POST /auth/refresh`

请求：

```json
{ "refresh_token": "<refresh token>" }
```

成功（200）`data`：

```json
{
  "access_token": "...",
  "refresh_token": "...",
  "token_type": "Bearer",
  "expires_in": 900,
  "refresh_expires_in": 2592000
}
```

语义：

- 严格轮换：旧 refresh 立即置吊销，新 refresh 签发；
- 若提交已吊销/已轮换的旧 refresh，视为复用：吊销整个 family 并返回 401/20003；
- refresh 不存在/过期也返回 401/20003；
- 账号禁用返回 403/20004；
- 客户端必须对同一 refresh token 做单飞（single-flight）刷新，避免并发轮换被当作复用。

### 4.4 `POST /auth/logout`

请求 `{"refresh_token":"<refresh token>"}`（无需 access token）。
吊销该 refresh 所属会话链；成功 `data:null`；对不存在/已吊销 token 也返回 200（幂等）；空/格式非法返回 400/10001。

### 4.5 `POST /auth/logout-all`

鉴权：用户 access token；无请求体。
吊销该用户全部未吊销会话；成功 `data:null`；账号禁用返回 403/20004。

### 4.6 `POST /auth/change-password`

鉴权：用户 access token；请求：

```json
{ "old_password": "secret123", "new_password": "newsecret123" }
```

成功：更新 `password_hash`、`password_changed_at`，同一事务吊销该用户全部会话；返回 `data:null`。客户端需清除本地 token 并重新登录。
错误：旧口令错误 401/20001；新口令不合规或与旧口令相同 400/10001；账号禁用 403/20004。

### 4.7 `GET /auth/me`

鉴权：用户 access token。
成功 `data`：

```json
{
  "user_id": "u_000001",
  "email": "a@example.com",
  "nickname": "learner",
  "created_at": "2026-12-15T02:00:00.000Z"
}
```

账号不存在返回 401/20001；账号禁用返回 403/20004。

### 4.8 `POST /auth/service-token`

无用户鉴权；请求：

```json
{ "client_id": "srs", "client_secret": "<client secret>" }
```

成功（200）`data`：

```json
{
  "access_token": "<service JWT>",
  "token_type": "Bearer",
  "expires_in": 900,
  "scope": "users:settings:read word:internal:read"
}
```

- client 不存在、secret 错误、已禁用、无 scope 分别返回 401/20001 或 403/30001（无 scope）。
- 成功更新 `service_clients.last_used_at`；响应头 `Cache-Control: no-store`。
- client 通过 `authctl client create/rotate/disable/enable/list` 管理，不提供 HTTP 管理接口。

### 4.9 `POST /auth/introspect`

鉴权：service token，且必须包含 scope `auth:introspect`。
请求 `{"token":"<要检查的 access/service token>"}`。
响应 HTTP 200 `data`：

```json
{ "active": true, "token_use": "user", "sub": "1", "uid": "u_000001", "sid": "<family_id>", "iss": "auth-service", "aud": "retain-the-word", "iat": 1765760000, "exp": 1765760900 }
```

- 无效/过期/已吊销 token 返回 `{"code":0,"message":"ok","data":{"active":false}}`。
- user token 的 active 需要账号为 active 且 `sid` 对应 family 仍有未吊销、未过期会话；service token 需要对应 client 仍 enabled。
- 资源服务本地验签即可；需要立即感知登出/禁用时使用本接口。

### 4.10 `GET /auth/.well-known/jwks.json`

无鉴权；返回标准 JWKS 文档（见 §1.3），不套信封。

### 4.11 `GET /auth/healthz`

无鉴权；成功（200）：

```json
{ "code": 0, "message": "ok", "data": { "status": "ok", "db": true, "service": "auth-service" } }
```

`db` 为 PostgreSQL 连接检查结果（`false` 表示数据库暂不可用，不代表鉴权放行）。

### 4.12 `POST /auth/email/code`

无鉴权。向邮箱发送注册用的 6 位验证码（Resend）。同一邮箱的并发请求按邮箱行锁串行处理。

请求：

```json
{ "email": "a@example.com" }
```

| 字段 | 必填 | 说明 |
|---|---|---|
| email | 是 | 长度 3–128，服务端 trim + lower，简单邮箱格式校验 |

成功（200）：

```json
{ "code": 0, "message": "ok", "data": { "cooldown_seconds": 60 } }
```

- 对格式合法的邮箱，无论已注册、仍在冷却或到达发送额度，都返回相同的 200 与 `cooldown_seconds`（默认 60）。200 只表示请求已被受理，不保证邮件送达；已注册邮箱也走同一发送路径。
- `400/10001`：JSON 非法、字段缺失/未知或邮箱格式不合法。`503/90002`：Resend 不可用、超时或未返回 2xx。其他内部错误 `500/90001`；网关还可能先返回 `429/20005`（按 IP 限流）。
- 重发：成功发信后 60 秒冷却；默认 10 分钟过期；每个码最多 5 次错误尝试；每邮箱每个固定小时最多 5 次发送（含提供方失败的尝试）。被冷却或额度静默拦下时不会替换当前有效码；允许的新发送会立即作废旧码、重置错误次数。
- 响应头带 `Cache-Control: no-store`。

## 5. 调用示例（完整流程）

```bash
BASE=http://127.0.0.1:8001

# 先发注册验证码，再把收件箱里的 6 位码填入 EMAIL_CODE（10 分钟内有效）
curl -sS -X POST "$BASE/auth/email/code" -H 'Content-Type: application/json' \
  -d '{"email":"a@example.com"}'
EMAIL_CODE=123456

# 注册拿 token 对
PAIR=$(curl -sS -X POST "$BASE/auth/register" -H 'Content-Type: application/json' \
  -d "{\"email\":\"a@example.com\",\"password\":\"secret123\",\"nickname\":\"learner\",\"email_code\":\"$EMAIL_CODE\"}")
ACCESS=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["data"]["access_token"])' "$PAIR")
REFRESH=$(python3 -c 'import json,sys; print(json.loads(sys.argv[1])["data"]["refresh_token"])' "$PAIR")

# 访问受保护接口
curl -sS "$BASE/auth/me" -H "Authorization: Bearer $ACCESS"

# 刷新（旧 refresh 立刻失效）
curl -sS -X POST "$BASE/auth/refresh" -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$REFRESH\"}"

# 登出当前会话链
curl -sS -X POST "$BASE/auth/logout" -H 'Content-Type: application/json' \
  -d "{\"refresh_token\":\"$REFRESH\"}"
```

## 6. 变更记录

| 日期 | 内容 |
|---|---|
| 2026-12-15 | 初版：按 auth-service 实际实现补全接口、token、错误码与部署地址 |
| 2026-12-24 | 新增 `POST /auth/email/code`（Resend 6 位验证码）；注册新增必填 `email_code` 与 `400/20006`，同步限流与发送失败 `503/90002` |
