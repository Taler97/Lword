"""user-service 配置：全部来自环境变量，不用 pydantic-settings（少一个依赖）。

关键约束：`USER_JWT_SECRET` 必须与 srs-service 的 `SRS_JWT_SECRET` 一致，
否则 srs 验签失败（docs/02 §0.1：user-service 是唯一颁发 token 的地方）。
"""

from __future__ import annotations

import os
from dataclasses import dataclass, field
from functools import lru_cache


def _env(name: str, default: str = "") -> str:
    return os.environ.get(name, default).strip()


def _env_int(name: str, default: int) -> int:
    try:
        return int(_env(name, str(default)))
    except ValueError:
        return default


def _env_bool(name: str, default: bool) -> bool:
    raw = _env(name, "true" if default else "false").lower()
    return raw in {"1", "true", "yes", "on"}


@dataclass(frozen=True, slots=True)
class Settings:
    database_url: str = field(default_factory=lambda: _env("USER_DATABASE_URL", ""))
    jwt_secret: str = field(default_factory=lambda: _env("USER_JWT_SECRET", "dev-only-change-me"))
    token_ttl_hours: int = field(default_factory=lambda: _env_int("USER_TOKEN_TTL_HOURS", 168))
    internal_token: str = field(default_factory=lambda: _env("USER_INTERNAL_TOKEN", ""))
    insecure_dev_auth: bool = field(default_factory=lambda: _env_bool("USER_INSECURE_DEV_AUTH", False))
    default_daily_new_words: int = field(default_factory=lambda: _env_int("USER_DEFAULT_DAILY_NEW_WORDS", 20))
    log_level: str = field(default_factory=lambda: _env("USER_LOG_LEVEL", "info"))
    port: int = field(default_factory=lambda: _env_int("USER_PORT", 8002))


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    return Settings()
