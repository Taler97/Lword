"""鉴权：HS256 JWT（stdlib 实现，不引第三方库）。

**已知待对齐**：user-service 最终用 JWT 还是 session 还没定（见 docs/08 待拍板表）。
这里先按 `Authorization: Bearer <jwt>`，payload 里 `sub` = user_id。
签名密钥从 SRS_JWT_SECRET 读，联调时与 user-service 保持一致即可，不需要改代码。
"""

from __future__ import annotations

import base64
import binascii
import hashlib
import hmac
import json
import time
from dataclasses import dataclass

from fastapi import Header

from app.config import get_settings
from app.errors import ERR_TOKEN_EXPIRED, ERR_UNAUTHORIZED, ApiError


@dataclass(frozen=True, slots=True)
class Identity:
    user_id: int
    tz_name: str | None
    raw_token: str | None = None


def _b64url_decode(part: str) -> bytes:
    padding = "=" * (-len(part) % 4)
    return base64.urlsafe_b64decode(part + padding)


def _b64url_encode(raw: bytes) -> str:
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode("ascii")


def sign(payload: dict, secret: str) -> str:
    header = _b64url_encode(json.dumps({"alg": "HS256", "typ": "JWT"}, separators=(",", ":")).encode())
    body = _b64url_encode(json.dumps(payload, separators=(",", ":"), ensure_ascii=False).encode())
    signing_input = f"{header}.{body}".encode()
    sig = hmac.new(secret.encode(), signing_input, hashlib.sha256).digest()
    return f"{header}.{body}.{_b64url_encode(sig)}"


def decode(token: str, secret: str, leeway: int = 30) -> dict:
    parts = token.split(".")
    if len(parts) != 3:
        raise ApiError(ERR_UNAUTHORIZED, "token 格式错误")
    header_b64, body_b64, sig_b64 = parts
    signing_input = f"{header_b64}.{body_b64}".encode()
    expected = hmac.new(secret.encode(), signing_input, hashlib.sha256).digest()
    try:
        given = _b64url_decode(sig_b64)
    except (binascii.Error, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 签名不可解析") from None
    if not hmac.compare_digest(expected, given):
        raise ApiError(ERR_UNAUTHORIZED, "token 签名校验失败")

    try:
        header = json.loads(_b64url_decode(header_b64))
        payload = json.loads(_b64url_decode(body_b64))
    except (binascii.Error, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 内容损坏") from None

    if header.get("alg") != "HS256":
        raise ApiError(ERR_UNAUTHORIZED, f"不支持的 alg：{header.get('alg')}")

    exp = payload.get("exp")
    if exp is not None and time.time() > float(exp) + leeway:
        raise ApiError(ERR_TOKEN_EXPIRED, "token 已过期")
    return payload


async def get_identity(
    authorization: str | None = Header(default=None),
    x_user_id: str | None = Header(default=None),
    x_user_tz: str | None = Header(default=None),
) -> Identity:
    """FastAPI 依赖：解析身份。

    - 正常：Bearer JWT
    - 本地开发（SRS_INSECURE_DEV_AUTH=true）：允许 X-User-Id 直通
    """
    s = get_settings()

    if s.insecure_dev_auth and x_user_id:
        return Identity(user_id=_to_user_id(x_user_id), tz_name=x_user_tz)

    if not authorization or not authorization.lower().startswith("bearer "):
        raise ApiError(ERR_UNAUTHORIZED, "缺少 Authorization: Bearer <token>")

    token = authorization.split(" ", 1)[1].strip()
    payload = decode(token, s.jwt_secret)
    sub = payload.get("sub")
    if sub is None:
        raise ApiError(ERR_UNAUTHORIZED, "token 缺少 sub")
    return Identity(user_id=_to_user_id(sub), tz_name=x_user_tz or payload.get("tz"), raw_token=token)


def _to_user_id(raw: object) -> int:
    try:
        return int(str(raw))
    except (TypeError, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, f"user_id 非法：{raw!r}") from None