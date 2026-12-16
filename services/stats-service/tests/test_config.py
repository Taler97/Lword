import os

import pytest

from app.config import Settings


def clear_stats_env(monkeypatch):
    for key in list(os.environ):
        if key.startswith("STATS_"):
            monkeypatch.delenv(key, raising=False)


def set_required(monkeypatch):
    monkeypatch.setenv("STATS_DATABASE_URL", "postgresql://stats_test:***@127.0.0.1:1/stats_test")
    monkeypatch.setenv("STATS_AUTH_JWKS_URL", "http://127.0.0.1:9/auth/.well-known/jwks.json")
    monkeypatch.setenv("STATS_SERVICE_CLIENT_SECRET", "test-only-secret")


def test_defaults_are_the_documented_auth_srs_and_timezone_values(monkeypatch) -> None:
    clear_stats_env(monkeypatch)
    set_required(monkeypatch)
    settings = Settings.from_env()
    assert settings.auth_issuer == "auth-service"
    assert settings.auth_audience == "retain-the-word"
    assert settings.auth_service_url == "http://127.0.0.1:8001"
    assert settings.srs_service_url == "http://127.0.0.1:8003"
    assert settings.service_client_id == "stats-service"
    assert settings.default_tz == "Asia/Shanghai"
    assert settings.http_timeout_ms == 5000
    assert settings.db_timeout_ms == 2000
    assert settings.log_level == "INFO"


@pytest.mark.parametrize("missing", [
    "STATS_DATABASE_URL", "STATS_AUTH_JWKS_URL", "STATS_SERVICE_CLIENT_SECRET",
])
def test_required_secrets_fail_fast(monkeypatch, missing) -> None:
    clear_stats_env(monkeypatch)
    set_required(monkeypatch)
    monkeypatch.delenv(missing)
    with pytest.raises(ValueError):
        Settings.from_env()


@pytest.mark.parametrize("name,value", [
    ("STATS_DEFAULT_TZ", "Not/AZone"),
    ("STATS_HTTP_TIMEOUT_MS", "0"),
    ("STATS_HTTP_TIMEOUT_MS", "abc"),
    ("STATS_DB_TIMEOUT_MS", "-1"),
])
def test_invalid_timezone_or_timeout_fails_fast(monkeypatch, name, value) -> None:
    clear_stats_env(monkeypatch)
    set_required(monkeypatch)
    monkeypatch.setenv(name, value)
    with pytest.raises(ValueError):
        Settings.from_env()
