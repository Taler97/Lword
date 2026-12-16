"""auth-service service token 校验：远端 JWKS + EdDSA + scope。"""

from __future__ import annotations

import asyncio
import time
from typing import Any, Awaitable, Callable

import httpx
import jwt

PUBLIC_PATHS = frozenset({"/", "/healthz", "/readyz", "/docs", "/redoc", "/openapi.json"})


class AuthError(Exception):
    def __init__(self, status_code: int, code: int, message: str):
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message


def bearer_token(header: str | None) -> str:
    if not header:
        raise AuthError(401, 20001, "缺少 Authorization: Bearer <token>")
    parts = header.strip().split()
    if len(parts) != 2 or parts[0].lower() != "bearer" or not parts[1]:
        raise AuthError(401, 20001, "Authorization 头格式错误")
    return parts[1]


def required_scope(method: str, path: str) -> str | None:
    """所有业务路由都要 service token；health/文档不拦。"""
    if path in PUBLIC_PATHS:
        return None
    if path == "/train/internal/models/import" or path == "/train/fsrs/model/switch":
        return "train:model:import"
    if path.startswith("/train/params/") and method.upper() != "GET":
        return "train:model:import"
    if path.startswith("/train/"):
        return "train:compute"
    return None


class JwksVerifier:
    """只接受 auth-service 的 EdDSA service token；按 kid 选公钥并缓存 JWKS。"""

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
            return await self._fetcher()
        async with httpx.AsyncClient(timeout=3.0) as client:
            response = await client.get(self.jwks_url)
            response.raise_for_status()
            body = response.json()
        if not isinstance(body, dict):
            raise ValueError("JWKS is not an object")
        return body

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
                raise AuthError(503, 90002, "auth-service JWKS 暂不可用") from exc
            keys: dict[str, Any] = {}
            for item in document.get("keys", []):
                if not isinstance(item, dict) or item.get("kty") != "OKP":
                    continue
                if item.get("alg") not in (None, "EdDSA"):
                    continue
                try:
                    jwk = jwt.PyJWK.from_dict(item)
                except Exception:
                    continue
                if jwk.key_id:
                    keys[str(jwk.key_id)] = jwk.key
            if not keys:
                raise AuthError(503, 90002, "auth-service JWKS 没有可用的 EdDSA 公钥")
            self._keys = keys
            self._expires_at = now + self._cache_seconds

    async def verify(self, token: str, scope: str) -> dict[str, Any]:
        try:
            header = jwt.get_unverified_header(token)
        except jwt.InvalidTokenError as exc:
            raise AuthError(401, 20001, "access token 无效") from exc
        if header.get("alg") != "EdDSA":
            raise AuthError(401, 20001, "access token 签名算法无效")
        kid = header.get("kid")
        if not isinstance(kid, str) or not kid:
            raise AuthError(401, 20001, "access token 缺少 kid")
        await self._refresh()
        key = self._keys.get(kid)
        if key is None:
            await self._refresh(force=True)
            key = self._keys.get(kid)
        if key is None:
            raise AuthError(401, 20001, "access token kid 未知")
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
            raise AuthError(401, 20002, "token 已过期") from exc
        except jwt.InvalidTokenError as exc:
            raise AuthError(401, 20001, "access token 无效") from exc
        if claims.get("token_use") != "service":
            raise AuthError(403, 30001, "service token required")
        sub = claims.get("sub")
        if not isinstance(sub, str) or not sub.startswith("svc:"):
            raise AuthError(401, 20001, "service token sub 无效")
        scopes = str(claims.get("scope", "")).split()
        if scope not in scopes:
            raise AuthError(403, 30001, f"access token 缺少 scope: {scope}")
        return claims


def verifier_from_env() -> JwksVerifier | None:
    """测试可显式 TRAIN_AUTH_DISABLED=1；生产不设置时缺 JWKS URL 直接拒绝启动。"""
    import os

    if os.environ.get("TRAIN_AUTH_DISABLED", "").strip().lower() in {"1", "true", "yes", "on"}:
        return None
    jwks_url = os.environ.get("TRAIN_AUTH_JWKS_URL", "").strip()
    if not jwks_url:
        raise RuntimeError("TRAIN_AUTH_JWKS_URL is required for train-service")
    return JwksVerifier(
        jwks_url=jwks_url,
        issuer=os.environ.get("TRAIN_AUTH_ISSUER", "auth-service"),
        audience=os.environ.get("TRAIN_AUTH_AUDIENCE", "retain-the-word"),
    )