"""密码哈希（stdlib scrypt）+ token 签发/校验（stdlib HS256，与 srs-service 完全同一格式）。

不引第三方库：bcrypt/PyJWT 都要装依赖，而这里只需要一个摘要算法和一次 HMAC。
"""

from __future__ import annotations

import base64
import binascii
import hashlib
import hmac
import json
import os
import time

from app.errors import ERR_TOKEN_EXPIRED, ERR_UNAUTHORIZED, ApiError

_N = 2 ** 14
_R = 8
_P = 1
_DKLEN = 32
_MAXMEM = 64 * 1024 * 1024

# srs-service 里 `_to_user_id` 用 int(str(raw))，所以 token 的 sub 必须是数字串。


def hash_password(password: str) -> str:
    salt = os.urandom(16)
    digest = hashlib.scrypt(password.encode(), salt=salt, n=_N, r=_R, p=_P, dklen=_DKLEN, maxmem=_MAXMEM)
    return f"scrypt${_N}${_R}${_P}${_b64(salt)}${_b64(digest)}"


def verify_password(stored: str, password: str) -> bool:
    try:
        algo, n, r, p, salt_b64, digest_b64 = stored.split("$")
        if algo != "scrypt":
            return False
        expected = hashlib.scrypt(
            password.encode(),
            salt=_unb64(salt_b64),
            n=int(n),
            r=int(r),
            p=int(p),
            dklen=len(_unb64(digest_b64)),
            maxmem=_MAXMEM,
        )
    except (ValueError, TypeError, binascii.Error):
        return False
    return hmac.compare_digest(expected, _unb64(digest_b64))


def create_token(user_id: int, secret: str, ttl_hours: int, tz: str | None = None) -> str:
    now = int(time.time())
    payload = {"sub": str(user_id), "iat": now, "exp": now + ttl_hours * 3600}
    if tz:
        payload["tz"] = tz
    return sign(payload, secret)


def decode_token(token: str, secret: str, leeway: int = 30) -> dict:
    parts = token.split(".")
    if len(parts) != 3:
        raise ApiError(ERR_UNAUTHORIZED, "token 格式错误", 401)
    header_b64, body_b64, sig_b64 = parts
    expected = hmac.new(secret.encode(), f"{header_b64}.{body_b64}".encode(), hashlib.sha256).digest()
    try:
        given = _unb64(sig_b64)
    except (binascii.Error, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 签名不可解析", 401) from None
    if not hmac.compare_digest(expected, given):
        raise ApiError(ERR_UNAUTHORIZED, "token 签名校验失败", 401)

    try:
        header = json.loads(_unb64(header_b64))
        payload = json.loads(_unb64(body_b64))
    except (binascii.Error, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 内容损坏", 401) from None
    if header.get("alg") != "HS256":
        raise ApiError(ERR_UNAUTHORIZED, f"不支持的 alg：{header.get('alg')}", 401)

    exp = payload.get("exp")
    if exp is not None and time.time() > float(exp) + leeway:
        raise ApiError(ERR_TOKEN_EXPIRED, "token 已过期", 401)
    return payload


def sign(payload: dict, secret: str) -> str:
    header = _b64(json.dumps({"alg": "HS256", "typ": "JWT"}, separators=(",", ":")).encode())
    body = _b64(json.dumps(payload, separators=(",", ":"), ensure_ascii=False).encode())
    sig = hmac.new(secret.encode(), f"{header}.{body}".encode(), hashlib.sha256).digest()
    return f"{header}.{body}.{_b64(sig)}"


def _b64(raw: bytes) -> str:
    return base64.urlsafe_b64encode(raw).rstrip(b"=").decode("ascii")


def _unb64(text: str) -> bytes:
    return base64.urlsafe_b64decode(text + "=" * (-len(text) % 4))
