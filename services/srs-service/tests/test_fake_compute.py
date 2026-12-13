"""SRS_FAKE_COMPUTE：没有 train-service 也能演示完整复习体验。"""

from __future__ import annotations

import pytest

from app import clients
from app.config import get_settings


@pytest.fixture(autouse=True)
def _reset_settings():
    """每个用例前后都清缓存，避免 lru_cache 把其他用例的环境变量带进来。"""
    get_settings.cache_clear()
    yield
    get_settings.cache_clear()


async def test_fake_compute_returns_fixed_interval(monkeypatch):
    monkeypatch.setenv("SRS_FAKE_COMPUTE", "true")

    out = await clients.compute_interval(
        user_id=1,
        word_id=1,
        rating=3,
        elapsed_days=2,
        stability=5.0,
        difficulty=5.0,
    )

    assert out.degraded is False
    assert out.interval == 7  # good → 7 天
    assert out.reason == "fake"
    assert out.model_kind == "universal"
    assert out.stability == 5.0
    assert out.difficulty == 5.0


async def test_fake_compute_table_covers_all_grades(monkeypatch):
    monkeypatch.setenv("SRS_FAKE_COMPUTE", "true")

    got = {}
    for grade in (1, 2, 3, 4):
        out = await clients.compute_interval(
            user_id=1, word_id=1, rating=grade, elapsed_days=1, stability=2.0, difficulty=5.0
        )
        got[grade] = out.interval

    assert got == {1: 1, 2: 3, 3: 7, 4: 15}


async def test_fake_off_still_degrades_when_train_missing(monkeypatch):
    monkeypatch.delenv("SRS_FAKE_COMPUTE", raising=False)
    # 没配地址 = 不尝试网络，直接降级；保证开关关着时老路径没被破坏
    monkeypatch.setenv("SRS_TRAIN_SERVICE_URL", "")

    out = await clients.compute_interval(
        user_id=1, word_id=1, rating=3, elapsed_days=1, stability=2.0, difficulty=5.0
    )

    assert out.interval is None
    assert out.degraded is True
    assert out.reason == "train_service_url 未配置"