"""测试夹具：内存仓库 + ASGI 客户端（不连库也能跑）。"""

from __future__ import annotations

import os

os.environ.setdefault("USER_JWT_SECRET", "test-secret")
os.environ.setdefault("USER_INSECURE_DEV_AUTH", "false")
os.environ.setdefault("USER_LOG_LEVEL", "warning")

import httpx  # noqa: E402
import pytest  # noqa: E402

from app.main import app  # noqa: E402
from tests.fakes import FakeRepo  # noqa: E402


@pytest.fixture()
def repo() -> FakeRepo:
    r = FakeRepo()
    app.state.repo = r
    return r


@pytest.fixture()
async def client(repo) -> httpx.AsyncClient:
    transport = httpx.ASGITransport(app=app)
    async with httpx.AsyncClient(transport=transport, base_url="http://test") as c:
        yield c


@pytest.fixture()
def auth(repo, client):
    """注册一个用户并返回 Bearer 头。"""

    async def _make(email: str = "a@example.com", password: str = "secret123") -> dict:
        resp = await client.post("/users/auth/register", json={"email": email, "password": password})
        assert resp.status_code == 200, resp.text
        token = resp.json()["data"]["token"]
        return {"Authorization": f"Bearer {token}"}

    return _make
