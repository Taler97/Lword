# auth-service

独立账号与鉴权服务（A 线）。**状态：设计定稿，DDL / 代码未开始。**

## 设计文档

- [独立鉴权服务详细设计](design/独立鉴权服务详细设计.md)（草案，2026-12-15）

## 技术栈

**Go**（已定，2026-12-15）：chi + pgx/sqlc；数据库迁移 goose。

- 选型理由：身份与令牌是安全边界，强类型、标准库加密、小依赖面、并发模型适合鉴权、会话与 service client 管理。

## 职责

- 账号与身份的唯一权威：注册、登录、refresh、登出、改密、`/auth/me`
- 账号资料：`user_id`、`user_uid`、`email`、`password_hash`、`nickname`、`status`
- 会话与 refresh token 的轮换/吊销
- access token 签发与验签公钥（JWKS）
- 服务 client 凭证、service token 与 scope
- 登录限流与安全审计（P1 完善）

## 不做

- 不管用户设置（user-service）、学习数据（srs-service）、词条（word-service）、文章（read-service）
- 不碰其他服务的库；用户设置不迁入本库

## 接口（规划，前缀 `/auth`）

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/auth/register` | 注册并返回 token 对 + 公开用户信息 |
| POST | `/auth/login` | 登录并返回 token 对 |
| POST | `/auth/refresh` | 轮换 refresh token 并签发新 access token |
| POST | `/auth/logout` | 吊销当前会话链 |
| POST | `/auth/change-password` | 校验旧口令、修改口令、吊销全部会话 |
| POST | `/auth/logout-all` | 吊销该用户全部会话 |
| GET | `/auth/me` | 当前账号公开信息 |
| POST | `/auth/service-token` | client 凭证换短时 service token |
| POST | `/auth/introspect` | service token 查询 token 状态（可选） |
| GET | `/auth/.well-known/jwks.json` | 验签公钥集 |

P1 另行补：`/auth/password/forgot`、`/auth/password/reset`、`/auth/email/verify`（依赖邮件通道）。

## 自有库（规划）

`svc_auth`：`accounts`、`auth_sessions`、`service_clients`；P1 可加 `auth_events`。

## 对现有服务的影响

- `user-service` 去掉账号/口令/登录/发 token，只保留设置与模型状态；`/users/auth/*` 改走 `/auth/*`，`/users/me` 改走 `/auth/me`；`svc_user.users` 数据迁入 `svc_auth.accounts` 后删除旧表
- `srs-service` 不再自己解码 JWT，所有资源服务统一验证 access token
- `train-service` 等内部接口改用 service token + scope；离线 `trainer` 使用独立的 service client 凭证
- 移除 `X-User-Id` 开发直通和裸 `X-Service` 头
