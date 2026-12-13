"""下游客户端测试：重点验证"失败不算失败"——compute 挂了一定要降级而不是抛。"""

from __future__ import annotations

import httpx
import pytest

from app import clients


class StubResponse:
    def __init__(self, status_code: int = 200, payload: dict | None = None, text: str = "") -> None:
        self.status_code = status_code
        self._payload = payload
        self.text = text

    def json(self) -> dict:
        if self._payload is None:
            raise ValueError("no json")
        return self._payload


class StubClient:
    """按顺序吐出预设的响应/异常，并记录调用次数。"""

    def __init__(self, behaviour):
        self.behaviour = behaviour
        self.calls = 0

    async def __aenter__(self):
        return self

    async def __aexit__(self, *exc):
        return False

    async def post(self, url, json=None, **kw):
        self.calls += 1
        item = self.behaviour[min(self.calls - 1, len(self.behaviour) - 1)]
        if isinstance(item, Exception):
            raise item
        return item

    async def get(self, url, **kw):
        return await self.post(url)


@pytest.fixture
def stub(monkeypatch):
    holder = {}

    def factory(behaviour):
        def _make(*a, **k):
            client = StubClient(behaviour)
            holder["client"] = client
            return client

        monkeypatch.setattr(clients.httpx, "AsyncClient", _make)
        return holder

    return factory


ARGS = dict(
    user_id=7, word_id=42, rating=3, elapsed_days=5, stability=8.0, difficulty=5.0
)


async def test_compute_success(stub):
    stub([StubResponse(200, {"code": 0, "data": {"new_stability": 12.5, "new_difficulty": 4.2, "next_interval_days": 9, "model_kind": "personalized"}})])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is False
    assert out.interval == 9
    assert out.stability == 12.5
    assert out.difficulty == 4.2
    assert out.model_kind == "personalized"


async def test_compute_transport_error_retries_once_then_degrades(stub):
    holder = stub([httpx.ConnectTimeout("boom")])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is True
    assert out.reason == "transport"
    assert out.stability is None  # 不许把半截状态写回去
    assert holder["client"].calls == 2  # 1 次 + 重试 1 次


async def test_compute_5xx_does_not_retry(stub):
    holder = stub([StubResponse(503, None, "unavailable")])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is True
    assert out.reason == "http503"
    assert holder["client"].calls == 1


async def test_compute_4xx_degrades_without_retry(stub):
    holder = stub([StubResponse(422, None, "bad")])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is True
    assert out.reason == "http422"
    assert holder["client"].calls == 1


async def test_compute_business_code_nonzero_degrades(stub):
    stub([StubResponse(200, {"code": 50001, "message": "weights 缺失", "data": None})])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is True
    assert out.reason == "code50001"


async def test_compute_bad_payload_degrades(stub):
    stub([StubResponse(200, {"code": 0, "data": {"next_interval_days": "not-a-number"}})])
    out = await clients.compute_interval(**ARGS)
    assert out.degraded is True
    assert out.reason == "bad_payload"


async def test_user_settings_falls_back_on_failure(stub):
    stub([StubResponse(500, None, "boom")])
    settings = await clients.get_user_settings(7)
    assert settings.source == "default"
    assert settings.daily_new_words == 20


async def test_user_settings_parsed_when_ok(stub):
    stub([StubResponse(200, {"code": 0, "data": {"daily_new_words": 35, "hint_enabled": False, "fsrs_model_kind": "personalized"}})])
    settings = await clients.get_user_settings(7)
    assert settings.source == "user"
    assert settings.daily_new_words == 35
    assert settings.hint_enabled is False
    assert settings.model_kind == "personalized"