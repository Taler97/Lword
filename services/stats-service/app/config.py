"""Environment configuration for stats-service.

All deployment-specific values come from STATS_* variables.  Required values are
validated at import/startup so a missing auth/JWKS client secret can never turn
into an authentication bypass.
"""

from __future__ import annotations

import os
from dataclasses import dataclass
from zoneinfo import ZoneInfo


def _required(name: str) -> str:
    value = os.environ.get(name, "").strip()
    if not value:
        raise ValueError(f"{name} is required for stats-service")
    return value


def _positive_int(name: str, default: int) -> int:
    raw = os.environ.get(name, str(default)).strip()
    try:
        value = int(raw)
    except ValueError as exc:
        raise ValueError(f"{name} must be a positive integer") from exc
    if value <= 0:
        raise ValueError(f"{name} must be a positive integer")
    return value


@dataclass(frozen=True, slots=True)
class Settings:
    database_url: str
    auth_jwks_url: str
    auth_issuer: str
    auth_audience: str
    auth_service_url: str
    srs_service_url: str
    service_client_id: str
    service_client_secret: str
    default_tz: str
    http_timeout_ms: int = 5000
    db_timeout_ms: int = 2000
    log_level: str = "INFO"

    @classmethod
    def from_env(cls) -> "Settings":
        default_tz = os.environ.get("STATS_DEFAULT_TZ", "Asia/Shanghai").strip() or "Asia/Shanghai"
        try:
            ZoneInfo(default_tz)
        except Exception as exc:  # ZoneInfoNotFoundError, ValueError for traversal paths
            raise ValueError(f"STATS_DEFAULT_TZ is not a valid IANA timezone: {default_tz!r}") from exc
        return cls(
            database_url=_required("STATS_DATABASE_URL"),
            auth_jwks_url=_required("STATS_AUTH_JWKS_URL"),
            auth_issuer=os.environ.get("STATS_AUTH_ISSUER", "auth-service").strip() or "auth-service",
            auth_audience=os.environ.get("STATS_AUTH_AUDIENCE", "retain-the-word").strip() or "retain-the-word",
            auth_service_url=os.environ.get("STATS_AUTH_SERVICE_URL", "http://127.0.0.1:8001").strip(),
            srs_service_url=os.environ.get("STATS_SRS_SERVICE_URL", "http://127.0.0.1:8003").strip(),
            service_client_id=os.environ.get("STATS_SERVICE_CLIENT_ID", "stats-service").strip() or "stats-service",
            service_client_secret=_required("STATS_SERVICE_CLIENT_SECRET"),
            default_tz=default_tz,
            http_timeout_ms=_positive_int("STATS_HTTP_TIMEOUT_MS", 5000),
            db_timeout_ms=_positive_int("STATS_DB_TIMEOUT_MS", 2000),
            log_level=os.environ.get("STATS_LOG_LEVEL", "INFO").strip().upper() or "INFO",
        )
