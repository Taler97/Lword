# Retain the Word 开发期对外网关

> 状态：开发期方案（HTTP + 服务器地址/路由，无域名/证书）。
> 正式环境需要替换为 HTTPS（域名 + 证书）后再对外开放。

## 路由

- `/auth/*` → `127.0.0.1:8001`（auth-service）
  - 对外只开放用户接口与 `/.well-known/jwks.json`
  - `service-token`、`introspect`、`healthz` 在网关层 403，不暴露到公网
  - `/auth/login`、`/auth/register` 在网关按 IP 限流（超出返回 JSON `429/20005`）
- `/users/*` → `127.0.0.1:8002`（user-service；用户设置与模型状态）
  - `/users/internal/*` 在网关 403/30001，不对外（服务自身仍校验 service token）
- `/srs/*` → `127.0.0.1:8003`（srs-service；用户接口）
  - `/srs/internal/*` 在网关 403/30001，不对外（服务自身仍按 scope 鉴权）
- `/` → `127.0.0.1:8090`（gift-web 静态站；由原来的 `0.0.0.0:80` 迁到回环 8090，不直接对外）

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
- 已实测：无 token 的 `/users/me/settings`、`/srs/books` → 401/20001；`/users/internal/settings/1`、`/srs/internal/states/1`、`/srs/internal` → 403/30001；`/auth/.well-known/jwks.json` 200（EdDSA kid k1）；`/` 仍 200 gift-web。真实用户 token 经网关 `POST /srs/books/b_cet4/join` 后 `current_book_uid=b_cet4`，同一设置可由回环直接携带 service token 读取（经网关仍 403）。证据见 [docs/05 §1.8](../../docs/05-progress.md)。

## 后续

- 备案域名就绪后：在网关上启用 443 + 证书，把 80 重定向到 443；删除“开发期 HTTP”说明。
- 其他服务上线时在 `nginx.conf` 中按同样方式加 route，不要把服务端口直接暴露公网。

## 待办 / 注意

- gift-web 的配置改动在其自己的文件 `/www/server/nginx/conf/gift-web.conf`（备份 `gift-web.conf.bak-20261215`），不在本仓库；
- 开发期无 TLS/域名，仅用于联调；正式上线前必须启用 443 + 证书，并考虑把 80 重定向到 HTTPS；
- 限流与鉴权在网关/服务两侧都保留，不要把网关当成唯一防线。
