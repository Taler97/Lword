"""配置：只用标准库读环境变量。

刻意不用 pydantic-settings —— 配置项都是扁平字符串/整数，
为了几行读环境变量的代码引一个依赖（还拖 pydantic 版本）不划算。

所有变量都以 `SRS_` 开头，未设置时用下面的默认值。
"""

from __future__ import annotations

import os
from dataclasses import dataclass, field
from functools import lru_cache


def _env(name: str, default: str) -> str:
    return os.environ.get(name, default)


def _env_int(name: str, default: int) -> int:
    raw = os.environ.get(name)
    if raw is None or raw.strip() == "":
        return default
    try:
        return int(raw)
    except ValueError:
        return default


def _env_float(name: str, default: float) -> float:
    raw = os.environ.get(name)
    if raw is None or raw.strip() == "":
        return default
    try:
        return float(raw)
    except ValueError:
        return default


def _env_bool(name: str, default: bool) -> bool:
    raw = os.environ.get(name)
    if raw is None:
        return default
    return raw.strip().lower() in ("1", "true", "yes", "on")


@dataclass(frozen=True, slots=True)
class Settings:
    # 数据库
    database_url: str = field(default_factory=lambda: _env("SRS_DATABASE_URL", ""))
    db_min_size: int = field(default_factory=lambda: _env_int("SRS_DB_MIN_SIZE", 2))
    db_max_size: int = field(default_factory=lambda: _env_int("SRS_DB_MAX_SIZE", 10))
    db_command_timeout: float = field(default_factory=lambda: _env_float("SRS_DB_COMMAND_TIMEOUT", 5.0))
    strict_startup: bool = field(default_factory=lambda: _env_bool("SRS_STRICT_STARTUP", False))

    # 下游服务
    user_service_url: str = field(default_factory=lambda: _env("SRS_USER_SERVICE_URL", "http://user-service:8001"))
    word_service_url: str = field(default_factory=lambda: _env("SRS_WORD_SERVICE_URL", "http://word-service:8002"))
    train_service_url: str = field(default_factory=lambda: _env("SRS_TRAIN_SERVICE_URL", "http://train-service:8005"))
    train_timeout_ms: int = field(default_factory=lambda: _env_int("SRS_TRAIN_TIMEOUT_MS", 300))  # D-6
    train_retries: int = field(default_factory=lambda: _env_int("SRS_TRAIN_RETRIES", 1))  # D-6
    # 联调开关：不真调 train-service，按固定间隔表返回（前端/read 线演示用）
    fake_compute: bool = field(default_factory=lambda: _env_bool("SRS_FAKE_COMPUTE", False))

    # 业务默认值
    default_tz: str = field(default_factory=lambda: _env("SRS_DEFAULT_TZ", "Asia/Shanghai"))  # D-2
    default_daily_new_words: int = field(default_factory=lambda: _env_int("SRS_DEFAULT_DAILY_NEW_WORDS", 20))
    default_hint_enabled: bool = field(default_factory=lambda: _env_bool("SRS_DEFAULT_HINT_ENABLED", True))
    default_model_kind: str = field(default_factory=lambda: _env("SRS_DEFAULT_MODEL_KIND", "universal"))
    internal_batch_limit: int = field(default_factory=lambda: _env_int("SRS_INTERNAL_BATCH_LIMIT", 2000))  # D-7
    internal_token: str = field(default_factory=lambda: _env("SRS_INTERNAL_TOKEN", ""))

    # 鉴权
    jwt_secret: str = field(default_factory=lambda: _env("SRS_JWT_SECRET", "dev-only-change-me"))
    insecure_dev_auth: bool = field(default_factory=lambda: _env_bool("SRS_INSECURE_DEV_AUTH", False))

    log_level: str = field(default_factory=lambda: _env("SRS_LOG_LEVEL", "INFO"))


@lru_cache(maxsize=1)
def get_settings() -> Settings:
    return Settings()