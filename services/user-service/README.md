# user-service

用户设置与 FSRS 模型状态展示（A 线）。v2 实现为 Go（chi + pgx），只读写 `svc_user.user_settings`；账号、登录、口令和 token 签发全部归 `auth-service`。设计依据：[user-service v2 对齐重写设计稿](../../docs/historyDesign/services/user-service/design/user-service-v2重写设计稿.md)；字段契约以 [docs/core/02 §2.2](../../docs/core/02-api-contract.md#22-user-service) 为准，机器可读契约见 [user-service.openapi.json](../../docs/api/user-service.openapi.json)。

> 状态：v2 Go 已在 B 机部署（2026-12-16，systemd `user-service.service`，`/opt/user-service/userd`，回环 `127.0.0.1:8002`，网关 `/users/*`）。B 机 `svc_user` 已按获批 migration 清掉旧 `users`、`current_book_id`、旧 FK 与占位行；旧 Python（`app/`、`tests/`、`pyproject.toml`）已删除。部署与冒烟证据见 [docs/core/05 §1.8](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#18-user-service--srs-service-v2-部署与上线验证2026-12-16)。

## 结构

| 路径 | 职责 |
|---|---|
| `cmd/userd/main.go` | 唯一入口：配置、连接池、JWKS verifier、HTTP server、优雅退出 |
| `internal/config` | 从环境变量加载必填和可选配置 |
| `internal/auth` | JWKS 缓存 + EdDSA 验签（用户 token / service token） |
| `internal/httpapi` | 路由、鉴权中间件、严格 JSON 入参、统一信封与错误映射 |
| `internal/service` | 设置部分更新校验、用例层 |
| `internal/repo` | `pgx` 事务与 SQL，只访问 `public.user_settings` |
| `internal/errs` | 错误码与 HTTP 状态 |

## 配置

必填：

| 变量 | 说明 |
|---|---|
| `USER_DATABASE_URL` | `svc_user` 的 PostgreSQL DSN；没有默认值 |
| `USER_AUTH_JWKS_URL` | auth-service 的 JWKS（裸 `{"keys":[...]}`，无 `data` 信封）；没有默认值 |

可选：`USER_LISTEN_ADDR`（默认 `:8002`）、`USER_AUTH_ISSUER`（`auth-service`）、`USER_AUTH_AUDIENCE`（`retain-the-word`）。

旧 `USER_JWT_SECRET`、`USER_TOKEN_TTL_HOURS`、`USER_INTERNAL_TOKEN`、`USER_INSECURE_DEV_AUTH`、`USER_DEFAULT_DAILY_NEW_WORDS` 已删除，不再读取。日志只记录错误类型，不打印 DSN、Authorization 或 token。

## 接口

用户路由（`Authorization: Bearer <auth-service access token>`，EdDSA/JWKS 本地验签；身份只取验签后正整数 `sub`）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/users/me/settings` | 当前用户设置；首次读懒建默认行 |
| PUT | `/users/me/settings` | 严格部分更新，返回完整设置 |
| GET | `/users/me/fsrs-model-status` | 当前模型档位 + P2 训练占位；缺行也先懒建 |

内部路由（`Authorization: Bearer <service token>`，需 `users:settings:read` scope；路径 `user_id` 必须为正整数）：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/users/internal/settings/{user_id}` | 读完整设置；缺行懒建默认行 |

运维（无鉴权）：`GET /healthz` 不查库，返回统一信封 `{"code":0,"message":"ok","data":{"status":"ok","service":"user-service"}}`；`GET /readyz` 做最多 2 秒的 `SELECT 1`，成功返回 `{"code":0,"message":"ok","data":{"status":"ready"}}`，失败 HTTP 503 / code `90002`、`data:null`。

成功统一信封 `{"code":0,"message":"ok","data":...}`；错误 `data:null`。设置 `data`：

```json
{
  "daily_remember_limit": 20,
  "current_book_uid": "b_cet4",
  "auto_popup_discern": true,
  "hint_enabled": true,
  "fsrs_model_kind": "universal",
  "updated_at": "2026-12-16T08:00:00.000Z"
}
```

- 默认：`daily_remember_limit=20`、`current_book_uid=null`、两个开关 `true`、`fsrs_model_kind=universal`。
- `PUT` 是原样 JSON 对象（不是信封）：允许键仅 `daily_remember_limit`（整数 5–50）、`current_book_uid`（非空字符串，按 Unicode 字符最多 32 个，或 `null` 清空）、`auto_popup_discern`（bool）、`hint_enabled`（bool）、`fsrs_model_kind`（`universal` / `personalized`）。缺省键保持原值，`{}` 合法。其它 null、类型不对、越界、未知键（尤其旧 `current_book_id`）一律 400 / `10001`。
- `current_book_uid` 只做类型/长度校验，不查 SRS 或验证书是否存在；选书入口与书存在性校验由 SRS 负责。
- `GET /users/me/fsrs-model-status` 返回 `{"model_kind":"universal","training":{"status":"not_started","params_version":null}}`；这是 P2 占位，不调 train-service。
- 所有设置响应不暴露内部 `id` / `user_id`；数值、布尔为 JSON 原生类型；`updated_at` 是 UTC ISO 8601 毫秒字符串。
- 设置 PUT 采用最后写者胜（`docs/core/02 §0.3` 的 `updated_at` 乐观锁通则明确不适用于本接口）。

## 鉴权与数据行为

- 用户 token 必须是 `auth-service` 签发的 EdDSA JWT：校验 `alg`、`kid`、`iss`、`aud`、`exp`、`iat`、`token_use=user`、`sub`、`uid`、`sid`；`sub` 解析为正整数才是 `user_id`，不用 `uid` 或请求头取身份。
- service token 必须有 `token_use=service`、`sub=svc:<cid>`、`cid` 和 scope `users:settings:read`；错误 scope / token 角色返回 403 / `30001`。
- JWKS 按 `Cache-Control: max-age` 缓存（默认 5 分钟）；未知 `kid` 只触发一次并发合并的刷新，失败时只保留尚未过期的已缓存键。不接受 HS256 或 `none`，不识别 `X-User-Id` / `X-Service` / `X-Internal-Token`，不提供旧注册/登录/me/internal verify 路由。
- 错误码：参数/JSON `10001`（400）、缺/无效 token `20001`（401）、过期 `20002`（401）、无权限/scope `30001`（403）、未知路由 `40001`（404）、内部错误 `90001`（500）、依赖（DB/JWKS）不可用 `90002`（503）。
- `user_settings` 由本服务独占；首次读写在同一短事务里 `INSERT ... ON CONFLICT (user_id) DO NOTHING` 后 `SELECT`，并发首次请求最多一行，已有行不会被重置。目标表已无旧 FK、`current_book_id` 或 `users` 表，清理后为 0 行空表；设置行按用户首次读写懒建。
- 不存时区字段。日界/时区由 SRS 按 `X-User-TZ` / 默认时区处理。用户 token 为本地验签，登出或禁用后的 access token 在过期前（默认 15 分钟）仍可能被接受；需要即时失效时另议 introspect。

## B 机部署（2026-12-16 已执行）

- 从合并后 `main` 的 `0c4177e` 以 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0` 静态构建；安装 `/opt/user-service/userd`（11,223,202 字节，sha256 `d3f2694c9da28e2daa013356ade38878ac40915b219ad753a9a06628c6b898fd`）。
- systemd `user-service.service` 以专用 `user-service` 账户运行，读 `/etc/user-service/user-service.env`（root:root 0600，不入库）。模板见 [deploy/user-service.service](deploy/user-service.service) 与 [deploy/user-service.env.example](deploy/user-service.env.example)。
- 只监听回环 `127.0.0.1:8002`；对外入口是网关 `/users/*`。`/users/internal/*` 在网关直接 403/30001，服务自身仍要求带 `users:settings:read` 的 service token。
- 上线冒烟：`systemctl is-active user-service` active；经网关无 token `/users/me/settings` 为 401/20001；真实 auth-service 用户 token 首次 `GET /users/me/settings` 返回默认并懒建行；SRS `POST /srs/books/b_cet4/join` 后设置回读 `current_book_uid=b_cet4`，service token 直连内部读回一致；`GET /users/me/fsrs-model-status` 返回 P2 占位；旧字段 `current_book_id` 的 PUT 返回 400/10001。测试账号/会话/设置行已清理，证据见 [docs/core/05 §1.8](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#18-user-service--srs-service-v2-部署与上线验证2026-12-16)。

## 本机启动


先按 `db/README.md` 建库并起 auth-service（默认 8001），然后：

```powershell
cd services/user-service
$env:USER_DATABASE_URL="postgresql://svc_user:***@127.0.0.1:5432/svc_user"
$env:USER_AUTH_JWKS_URL="http://127.0.0.1:8001/auth/.well-known/jwks.json"
go run ./cmd/userd
# GET http://127.0.0.1:8002/healthz  /readyz
```

端口约定：auth-service 8001，user-service 8002，srs-service 8003，word-service 3002，train-service 8005。

## 测试

```powershell
cd services/user-service
go vet ./...
go test ./... -count=1
```

默认 `go test` 运行纯单测（严格 patch 解码、EdDSA/JWKS 验签与缓存、配置）并跳过真库/真 auth 集成用例。真实集成用例需要独立临时库（回放最终 baseline）和真实 auth-service：`USER_TEST_DATABASE_URL`、`USER_TEST_AUTH_BASE_URL`、`USER_TEST_SERVICE_CLIENT_ID`、`USER_TEST_SERVICE_CLIENT_SECRET`；可选 `USER_TEST_NARROW_SERVICE_CLIENT_ID/SECRET` 测错 scope 的 403 分支。测试结束删除临时库与进程；不要把任何真实凭据写进仓库。

## 已知限制

- `fsrs-model-status` 训练进度仍是 P2 占位 `not_started`，未连接 `train-service`。
- 本地验签不逐请求 introspect；access token 被吊销/禁用后最长残留至 `exp`（约 15 分钟）。
- 未实现注册、登录、refresh、改密或 `/auth/me`（归 auth-service）；未做用户自助删除设置；设置接口不校验当前书是否存在（归 SRS 选书入口）。
