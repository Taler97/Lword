"""Verify auth-service user access tokens through EdDSA + remote JWKS."""

from __future__ import annotations

import asyncio
import re
import time
from typing import Any, Awaitable, Callable

import httpx
import jwt

from app.errors import ApiError

_MAX_INT64 = 9223372036854775807
_USER_SUB = re.compile(r"^[0-9]{1,19}$")


def bearer_token(header: str | None) -> str:
    if not header:
        raise ApiError(401, 20001, "缺少 Authorization: Bearer <token>")
    parts = header.strip().split()
    if len(parts) != 2 or parts[0].lower() != "bearer" or not parts[1]:
        raise ApiError(401, 20001, "Authorization 头格式错误")
    return parts[1]


def parse_user_id(sub: Any) -> int:
    """Auth access-token sub is a positive decimal int64, not a u_* public id."""
    if not isinstance(sub, str) or not _USER_SUB.fullmatch(sub):
        raise ApiError(401, 20001, "access token 的 sub 不是合法用户 ID")
    value = int(sub)
    if value <= 0 or value > _MAX_INT64:
        raise ApiError(401, 20001, "access token 的 sub 不是合法用户 ID")
    return value


class JwksVerifier:
    """Only accepts auth-service signed user access tokens; caches the JWKS by kid."""

    def __init__(
        self,
        jwks_url: str,
        issuer: str,
        audience: str,
        *,
        fetcher: Callable[[], Awaitable[dict[str, Any]]] | None = None,
        clock: Callable[[], float] = time.monotonic,
        cache_seconds: float = 300.0,
        refresh_min_seconds: float = 1.0,
    ):
        self.jwks_url = jwks_url
        self.issuer = issuer
        self.audience = audience
        self._fetcher = fetcher
        self._clock = clock
        self._cache_seconds = cache_seconds
        self._refresh_min_seconds = refresh_min_seconds
        self._keys: dict[str, Any] = {}
        self._expires_at = 0.0
        self._last_attempt = -1e12
        self._lock = asyncio.Lock()

    async def _fetch_jwks(self) -> dict[str, Any]:
        if self._fetcher is not None:
            document = await self._fetcher()
        else:
            async with httpx.AsyncClient(timeout=3.0) as client:
                response = await client.get(self.jwks_url)
                response.raise_for_status()
                document = response.json()
        if not isinstance(document, dict):
            raise ValueError("JWKS is not an object")
        return document

    async def _refresh(self, *, force: bool = False) -> None:
        now = self._clock()
        if not force and self._keys and now < self._expires_at:
            return
        async with self._lock:
            now = self._clock()
            if not force and self._keys and now < self._expires_at:
                return
            if force and self._keys and now - self._last_attempt < self._refresh_min_seconds:
                return
            self._last_attempt = now
            try:
                document = await self._fetch_jwks()
            except Exception as exc:
                raise ApiError(503, 90002, "auth-service JWKS 暂不可用") from exc
            keys: dict[str, Any] = {}
            try:
                items = document.get("keys", [])
                for item in items:
                    if not isinstance(item, dict) or item.get("kty") != "OKP":
                        continue
                    if item.get("alg") not in (None, "EdDSA"):
                        continue
                    jwk = jwt.PyJWK.from_dict(item)
                    if jwk.key_id:
                        keys[str(jwk.key_id)] = jwk.key
            except Exception as exc:
                raise ApiError(503, 90002, "auth-service JWKS 格式无效") from exc
            if not keys:
                raise ApiError(503, 90002, "auth-service JWKS 没有可用的 EdDSA 公钥")
            self._keys = keys
            self._expires_at = now + self._cache_seconds

    async def verify(self, token: str) -> int:
        try:
            header = jwt.get_unverified_header(token)
        except jwt.InvalidTokenError as exc:
            raise ApiError(401, 20001, "access token 无效") from exc
        if header.get("alg") != "EdDSA":
            raise ApiError(401, 20001, "access token 签名算法无效")
        kid = header.get("kid")
        if not isinstance(kid, str) or not kid:
            raise ApiError(401, 20001, "access token 缺少 kid")
        await self._refresh()
        key = self._keys.get(kid)
        if key is None:
            await self._refresh(force=True)
            key = self._keys.get(kid)
        if key is None:
            raise ApiError(401, 20001, "access token kid 未知")
        try:
            claims = jwt.decode(
                token,
                key,
                algorithms=["EdDSA"],
                issuer=self.issuer,
                audience=self.audience,
                leeway=30,
                options={"require": ["exp", "iat", "iss", "aud", "sub", "jti", "token_use"]},
            )
        except jwt.ExpiredSignatureError as exc:
            raise ApiError(401, 20002, "token 已过期") from exc
        except jwt.InvalidTokenError as exc:
            raise ApiError(401, 20001, "access token 无效") from exc
        if claims.get("token_use") != "user":
            if claims.get("token_use") == "service":
                raise ApiError(403, 30001, "user token required")
            raise ApiError(401, 20001, "token_use 无效")
        return parse_user_id(claims.get("sub"))
