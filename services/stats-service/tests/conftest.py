"""Test env defaults; no connection is made at import time."""

import os

os.environ.setdefault("STATS_DATABASE_URL", "postgresql://stats_test:***@127.0.0.1:1/stats_test")
os.environ.setdefault("STATS_AUTH_JWKS_URL", "http://127.0.0.1:9/auth/.well-known/jwks.json")
os.environ.setdefault("STATS_AUTH_SERVICE_URL", "http://127.0.0.1:9")
os.environ.setdefault("STATS_SRS_SERVICE_URL", "http://127.0.0.1:9")
os.environ.setdefault("STATS_SERVICE_CLIENT_ID", "stats-service")
os.environ.setdefault("STATS_SERVICE_CLIENT_SECRET", "test-only-secret")

import pytest

from app.config import Settings


@pytest.fixture
def settings() -> Settings:
    return Settings(
        database_url="postgresql://stats_test:***@127.0.0.1:1/stats_test",
        auth_jwks_url="http://127.0.0.1:9/auth/.well-known/jwks.json",
        auth_issuer="auth-service",
        auth_audience="retain-the-word",
        auth_service_url="http://127.0.0.1:9",
        srs_service_url="http://127.0.0.1:9",
        service_client_id="stats-service",
        service_client_secret="test-only-secret",
        default_tz="Asia/Shanghai",
    )
