"""Cache auth-service service access tokens with expiry margin and in-flight coalescing."""

from __future__ import annotations

import asyncio
import math
import time
from collections.abc import Callable

import httpx

from app.errors import ApiError


class ServiceTokenProvider:
    """Exchange stats-service client credentials for short-lived service tokens."""

    def __init__(
        self,
        *,
        auth_service_url: str,
        client_id: str,
        client_secret: str,
        http_client: httpx.AsyncClient,
        clock: Callable[[], float] = time.monotonic,
    ):
        self._url = auth_service_url.rstrip("/") + "/auth/service-token"
        self._client_id = client_id
        self._client_secret = client_secret
        self._http = http_client
        self._clock = clock
        self._token: str | None = None
        self._expires_at = 0.0
        self._lock = asyncio.Lock()
        self._requests = 0

    async def get(self) -> str:
        now = self._clock()
        if self._token is not None and now < self._expires_at:
            return self._token
        async with self._lock:
            now = self._clock()
            if self._token is not None and now < self._expires_at:
                return self._token
            try:
                response = await self._http.post(
                    self._url,
                    json={"client_id": self._client_id, "client_secret": self._client_secret},
                )
            except httpx.HTTPError as exc:
                raise ApiError(502, 90003, "auth-service 暂不可用，无法获取 service token") from exc
            self._requests += 1
            if response.status_code != 200:
                raise ApiError(502, 90003, "auth-service 拒绝签发 stats-service service token")
            try:
                body = response.json()
                data = body["data"]
                if body.get("code") != 0 or not isinstance(data, dict):
                    raise ValueError("not a success envelope")
                token = data["access_token"]
                expires = data["expires_in"]
                if not isinstance(token, str) or not token:
                    raise ValueError("empty access_token")
                if isinstance(expires, bool) or not isinstance(expires, (int, float)):
                    raise ValueError("invalid expires_in")
                if not math.isfinite(float(expires)) or expires <= 0:
                    raise ValueError("invalid expires_in")
            except (ValueError, KeyError, TypeError) as exc:
                raise ApiError(502, 90003, "auth-service service token 响应无效") from exc
            lifetime = float(expires)
            margin = min(30.0, lifetime / 10.0)
            self._token = token
            self._expires_at = self._clock() + lifetime - margin
            return token

    def invalidate(self, token: str | None = None) -> None:
        """Clear the cached token after a downstream 401, optionally only if unchanged."""
        if token is None or self._token == token:
            self._token = None
            self._expires_at = 0.0
