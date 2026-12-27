# Retain the Word 开发期对外网关

> 状态：开发期方案（HTTP + 服务器地址/路由，无域名/证书）。
> 正式环境需要替换为 HTTPS（域名 + 证书）后再对外开放。
>
> **前端联调提醒（2026-12-16 文档对齐）**：当前 nginx 没有 CORS 响应头/OPTIONS 处理，浏览器不同源请求不能直接联调——前端开发走同源代理（B-20）；`client_max_body_size 64k` 低于 read 画布契约的 256KB 上限，大画布可能在网关层 413（B-21，未修）。见 [docs/core/05 §3](../../docs/core/05-progress.md#3-阻塞项)。

## 路由（与 [nginx.conf](nginx.conf) 同步）

| 前缀 | upstream | 用途 |
|---|---|---|
| `/auth/*` | `127.0.0.1:8001` auth-service | 用户认证接口、JWKS；`service-token`/`introspect`/`healthz` 网关 403。`/auth/login`、`/auth/register`、`/auth/email/code` 按 IP 限流（429/20005） |
| `/users/*` | `127.0.0.1:8002` user-service | 用户设置、模型状态占位接口 |
| `/srs/*` | `127.0.0.1:8003` srs-service | 词书、今日计划、会话、生词本等用户接口 |
| `/words/*` | `127.0.0.1:3002` word-service | 词条详情、搜索等用户读接口 |
| `/read/*` | `127.0.0.1:3003` read-service | 文章、报告、画布、划词、生词本等用户接口 |
| `/stats/*` | `127.0.0.1:8004` stats-service | P0 只读统计（today / learning curve） |
| `/reader/*` | `/opt/reader` 静态文件 | 新阅读器 SPA（独立前端仓库 `retain-the-word-frontend` 的 `reader/dist/`），同源访问 `/read/*`；history fallback 到 `/reader/index.html`，hash 资源长缓存 |
| `/` | `127.0.0.1:8090` gift-web | 静态站（回环，不直接对外） |

- `^/(users|srs|words|read|stats)/internal(/|$)` 在网关统一 403/30001；`/auth/service-token`、`/auth/introspect`、`/auth/healthz`、`/words/healthz|readyz` 也 403。服务自身仍校验 token/scope；网关不是唯一防线。
- **train-service（8005）没有网关路由**，只供内网服务调用；不要尝试把前端接到 `/train/*`。
- 当前配置**没有** CORS 白名单/响应头，也无 HTTPS 监听；它不能直接被不同源的浏览器前端调用。请求体上限见下方『已知限制』。

## 已知限制（2026-12-16 对齐时记录，未在文档变更中修改配置）

- **B-20，跨域与 TLS**：只监听 HTTP `:80`，无域名/证书，无 CORS 响应头；开发期请用同源反向代理，正式上线需配置域名、HTTPS 和明确的 CORS 策略。
- **B-21，请求体上限**：`client_max_body_size 64k`，但 [docs/core/02 §6.5](../../docs/core/02-api-contract.md) 允许 read 画布序列化 ≤256KB（≤2000 项）。当前较大的画布经网关保存可能被 nginx 413 拒绝（非服务 JSON 信封）。需单独评审并验证网关上限，不要假定契约的 256KB 已可通过网关。
- 登录/注册/邮箱验证码限流：网关按 IP 记 `429/20005`；`/auth/email/code` 独立 zone（5 次/分钟，burst 2），接口自身错误码仍以 [docs/core/02](../../docs/core/02-api-contract.md) 为准。

## 阅读器静态入口（2026-12-17 配置，2026-12-18 已上线；2026-12-23 更正源码仓库）

> **源码归属**：Reader SPA 在独立前端仓库 [retain-the-word-frontend 的 reader/](https://github.com/Taler97/retain-the-word-frontend/tree/main/reader)，本仓库只保存部署说明和网关配置。

- 构建：在独立前端仓库 `retain-the-word-frontend` 的 `reader/` 执行 `npm ci && npm run build`；把 `dist/` **内容**复制到网关机 `/opt/reader/`
  （使 `/opt/reader/index.html`、`/opt/reader/assets/` 就位），确认目录与文件对 nginx worker 可读。
- Nginx：`location = /reader` → 308 `/reader/`；`/reader/assets/` 只服务存在文件并带
  `Cache-Control: public, max-age=31536000, immutable`；其余 `/reader/*` 使用 `try_files`
  回退 `/reader/index.html`，并对 index 返回 `Cache-Control: no-cache`。不新增 CORS、不改 `/read/`
  代理与 30 秒超时；`reader` 的 API 仍是同源 `/read/...`。
- 验证：`nginx -t` 后 reload；`/reader/` 与深链 `/reader/articles/<uid>` 返回 HTML（均 200），
  `/reader/assets/<hash>.js` 200 且带长缓存，`/read/articles` 行为不变；无 token 直接请求 API 仍
  401/20001。2026-12-17 配置时只改仓库配置；2026-12-18 已上线，2026-12-23 又部署点词查词静态文件（见 [docs/core/05-progress.md](../../docs/core/05-progress.md) §1.19、§1.32）。

## B 机部署（2026-12-15）

- 网关配置：`/etc/retain-gateway/nginx.conf`
- 网关 systemd：`/etc/systemd/system/retain-gateway.service`
- gift-web 配置备份后改为 `listen 127.0.0.1:8090;`，由网关 `/` 反代
- 验证：
  - `http://<B机地址>/auth/healthz` → 网关 403/30001（不对外）
  - `http://<B机地址>/auth/service-token`、`/auth/introspect` → 网关 403/30001（不对外）
  - `http://<B机地址>/auth/.well-known/jwks.json` → 200，返回 `kid=k1` 公钥集
  - `http://<B机地址>/auth/register`、`/auth/login`、`/auth/me`、`/auth/refresh` 经网关可用；旧 refresh 复用仍返回 401/20003
  - 登录接口连续请求触发网关限流，返回 JSON `429/20005`
  - `http://<B机地址>/` 仍是 gift-web 页面

## B 机部署（2026-12-16：user / srs v2）

- upstream 增加 `user_backend` 127.0.0.1:8002、`srs_backend` 127.0.0.1:8003，新增 `/users/`、`/srs/` 的代理块，并以 `^/(users|srs)/internal(/|$)` 在网关统一返回 403/30001。配置与仓库 [nginx.conf](nginx.conf) 同步；`retain-gateway.service` 的 After/Wants 加入 `user-service.service`、`srs-service.service`。
- 切换前备份 `/root/rtw-deploy-backup-20261216/nginx.conf.pre-user-srs`（仅运维备份，不入库）；`nginx -t` 通过后只 reload gateway，未重启其他旧服务。
- 已实测：无 token 的 `/users/me/settings`、`/srs/books` → 401/20001；`/users/internal/settings/1`、`/srs/internal/states/1`、`/srs/internal` → 403/30001；`/auth/.well-known/jwks.json` 200（EdDSA kid k1）；`/` 仍 200 gift-web。真实用户 token 经网关 `POST /srs/books/b_cet4/join` 后 `current_book_uid=b_cet4`，同一设置可由回环直接携带 service token 读取（经网关仍 403）。证据见 [docs/core/05 §1.8](https://github.com/Taler97/retain-the-word/blob/76b13dad29b812e6b80e1e89a97ea902c955fc25/docs/05-progress.md#18-user-service--srs-service-v2-部署与上线验证2026-12-16)。

## 后续

- 备案域名就绪后：在网关上启用 443 + 证书，把 80 重定向到 443；删除“开发期 HTTP”说明。
- 其他服务上线时在 `nginx.conf` 中按同样方式加 route，不要把服务端口直接暴露公网。
- 部署 `/reader/` 时先 `nginx -t` 并备份旧配置；回滚可移除阅读器静态块或恢复旧 `/opt/reader`，
  不影响既有 `/read/*` API。

## 待办 / 注意

- gift-web 的配置改动在其自己的文件 `/www/server/nginx/conf/gift-web.conf`（备份 `gift-web.conf.bak-20261215`），不在本仓库；
- 开发期无 TLS/域名，仅用于联调；正式上线前必须启用 443 + 证书，并考虑把 80 重定向到 HTTPS；
- 限流与鉴权在网关/服务两侧都保留，不要把网关当成唯一防线；
- 同步修 B-20（CORS/TLS）和 B-21（64k 请求体上限与画布 256KB 契约冲突）后再对外提供前端入口。
