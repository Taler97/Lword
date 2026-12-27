# auth-service

独立账号与鉴权服务（A 线）。**状态：Go 核心已实现，svc_auth 已上真库，已部署 B 机（systemd, 127.0.0.1:8001）；资源服务切换未开始。**

## 设计文档

- [独立鉴权服务详细设计](../../docs/historyDesign/services/auth-service/design/独立鉴权服务详细设计.md)（2026-12-15，历史初稿；邮箱验证码部分由下方 RFC 取代）
- [邮箱验证码注册设计](design/邮箱验证码注册设计.md)（已批准，2026-12-24，PR #114）
- [API 文档](API.md)（2026-12-24，与实现同步）

## 技术栈

**Go**（已定，2026-12-15）：chi + pgx；数据库迁移 goose（当前 migration 先按仓库手写 SQL 落地，goose/sqlc 接入待仓库迁移目录统一）。

- 选型理由：身份与令牌是安全边界，强类型、标准库加密、小依赖面、并发模型适合鉴权、会话与 service client 管理。

## 职责

- 账号与身份的唯一权威：注册、登录、refresh、登出、改密、`/auth/me`
- 注册前邮箱验证码发送（Resend，6 位码）与注册时验证
- 账号资料：`user_id`、`user_uid`、`email`、`password_hash`、`nickname`、`status`
- 会话与 refresh token 的轮换/吊销
- access token 签发与验签公钥（JWKS）
- 服务 client 凭证、service token 与 scope
- 登录限流与安全审计（P1 完善）

## 不做

- 不管用户设置（user-service）、学习数据（srs-service）、词条（word-service）、文章（read-service）
- 不碰其他服务的库；用户设置不迁入本库

## 接口（前缀 `/auth`）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/auth/email/code` | 发送 6 位注册邮箱验证码（Resend；网关按 IP 限流） |
| POST | `/auth/register` | 校验 `email_code` 后注册并返回 token 对 + 公开用户信息 |
| POST | `/auth/login` | 登录并返回 token 对 |
| POST | `/auth/refresh` | 轮换 refresh token 并签发新 access token |
| POST | `/auth/logout` | 吊销当前会话链 |
| POST | `/auth/change-password` | 校验旧口令、修改口令、吊销全部会话 |
| POST | `/auth/logout-all` | 吊销该用户全部会话 |
| GET | `/auth/me` | 当前账号公开信息 |
| POST | `/auth/service-token` | client 凭证换短时 service token |
| POST | `/auth/introspect` | service token 查询 token 状态（可选） |
| GET | `/auth/.well-known/jwks.json` | 验签公钥集 |
| GET | `/auth/healthz` | 健康检查（db 状态） |

P1 另行补：`/auth/password/forgot`、`/auth/password/reset`（依赖邮件通道）。邮箱验证已按 [RFC](design/邮箱验证码注册设计.md) 使用 `/auth/email/code` + 注册 `email_code`，不再设单独的 `/auth/email/verify`。

## 自有库

`svc_auth`：`accounts`、`auth_email_codes`、`auth_sessions`、`service_clients`；P1 可加 `auth_events`。

迁移/基线：[`db/migrations/202612151400__auth__init_schema.sql`](../../db/migrations/202612151400__auth__init_schema.sql)、[`db/migrations/202612241630__auth__email_codes.sql`](../../db/migrations/202612241630__auth__email_codes.sql)、[`db/baseline/07-svc_auth.sql`](../../db/baseline/07-svc_auth.sql)。

## 目录索引

| 路径 | 职责 |
|---|---|
| `cmd/authd/main.go` | HTTP 服务入口；配置/DB/签名 key 校验、优雅关闭 |
| `cmd/authctl/main.go` | 运维 CLI：`key generate`、`client create/rotate/disable/enable/list` |
| `internal/config/config.go` | 环境变量解析与启动校验（含 Resend、发件地址、验证码 pepper 与限流参数） |
| `internal/password/password.go` | scrypt 口令哈希/校验（兼容旧 Python 格式）、口令策略、dummy hash |
| `internal/token/token.go` | Ed25519 JWT 签发/严格验签、JWKS、密钥解析 |
| `internal/store/store.go` | `svc_auth` 全部 SQL 与事务边界（账号/会话/refresh 轮换/service client/邮箱验证码挑战） |
| `internal/service/service.go` | 注册/登录/刷新/登出/改密/me/service-token/introspect 与邮箱验证码用例 |
| `internal/mail/resend.go` | Resend 发信客户端（标准库 HTTP；超时、单次尝试、不记录密钥或正文） |
| `internal/httpapi/httpapi.go` | chi 路由、鉴权中间件、JSON 信封与错误码映射 |
| `API.md` | 接口/字段/token/错误码/调用示例 |
| `deploy/auth-service.service` | systemd unit（B 机 `/etc/systemd/system/auth-service.service`） |
| `deploy/auth-service.env.example` | 环境变量样例（真实值只放 B 机 `/etc/auth-service/auth-service.env`，mode 600） |

## 本机启动 / 测试

```powershell
# 1) 生成 Ed25519 签名 key（seed 只放本地/环境变量，不入库）
$env:AUTH_DATABASE_URL="postgresql://svc_auth:***@127.0.0.1:5432/svc_auth"
go run ./cmd/authctl key generate --kid k1   # 输出 AUTH_JWT_ACTIVE_KID / AUTH_JWT_PRIVATE_KEY

# 2) 建库后应用 migration/baseline（实际执行方式按 db/README）
# 3) 启动服务（默认 :8001）
$env:AUTH_JWT_ACTIVE_KID="k1"; $env:AUTH_JWT_PRIVATE_KEY="<seed>"
go run ./cmd/authd

# 4) 测试（不配 AUTH_TEST_DATABASE_URL 时跳过真库用例）
$env:AUTH_TEST_DATABASE_URL="postgresql://svc_auth:***@127.0.0.1:5432/svc_auth"
go test ./...
```

实现进度：Go 单测 + HTTP 测试通过；2026-12-15 已在 B 机创建 `svc_auth` 库/角色并应用 migration（3 表/9 索引/2 触发器，owner 均为 `svc_auth`，跨库连接被拒），`07-svc_auth.sql` 由 `pg_dump --schema-only` 导出；通过 SSH 隧道对真库跑通 store 真库用例。资源服务切换、`svc_user.users` 迁移、sqlc/goose 接入尚未完成。

2026-12-24：邮箱验证码注册按 [PR #114 合并的 RFC](design/邮箱验证码注册设计.md) 实现（Resend 6 位码、HMAC 挑战表、注册时同事务消费并写 `email_verified_at`、网关 IP 限流）；尚未部署到 B 机。`go test ./...`（含临时库上的 store 集成测试）通过，迁移/基线回放见 [`docs/core/05-progress.md`](../../docs/core/05-progress.md) §1.35。

## B 机部署（2026-12-15）

- 二进制：`/opt/auth-service/authd`、`/opt/auth-service/authctl`（linux/amd64，`-trimpath` 构建）
- 系统用户：`auth-service`（nologin）
- 配置：`/etc/auth-service/auth-service.env`（root:root 600，DSN/Ed25519 seed 不在仓库）
- systemd：`auth-service.service`（`Restart=on-failure`，`ProtectSystem=strict` 等），随 `multi-user.target` 启动
- 监听：`127.0.0.1:8001`（只回环；对外由网关/反向代理提供 HTTPS）
- 开发期对外网关：B 机 Nginx 监听公网 `:80`，`/auth/*` 反代到 `127.0.0.1:8001`，`/` 反代到 gift-web（`127.0.0.1:8090`，不再直接对外）；内部 `service-token`/`introspect`/`healthz` 由网关 403 屏蔽；详见 [deploy/gateway/README.md](../../deploy/gateway/README.md)
- 已验证：`systemctl is-active auth-service = active`、healthz `db=true`、JWKS 返回 `kid=k1`、注册→登录→me→refresh→旧 refresh 复用 401/20003→错误口令 401/20001；测试账号已清理
- 部署步骤：`go build`（GOOS=linux GOARCH=amd64 CGO_ENABLED=0）→ 安装二进制/`auth-service.env` → 安装 unit 并 `systemctl enable --now auth-service`；签名 key 可由 `go run ./cmd/authctl key generate --kid <kid>` 生成

## 对现有服务的影响

- `user-service` 去掉账号/口令/登录/发 token，只保留设置与模型状态；`/users/auth/*` 改走 `/auth/*`，`/users/me` 改走 `/auth/me`；`svc_user.users` 数据迁入 `svc_auth.accounts` 后删除旧表
- `srs-service` 不再自己解码 JWT，所有资源服务统一验证 access token
- `train-service` 等内部接口改用 service token + scope；离线 `trainer` 使用独立的 service client 凭证
- 移除 `X-User-Id` 开发直通和裸 `X-Service` 头
