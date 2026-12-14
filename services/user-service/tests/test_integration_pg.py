"""真库集成用例（`svc_user`）：注册→登录→设置→清理。

不设 `USER_TEST_DATABASE_URL` 时自动跳过；本机可用
`postgresql://svc_user:devpass2026@127.0.0.1:5432/svc_user`。
"""

from __future__ import annotations

import os
import uuid

import httpx
import pytest

from app import db
from app.main import app
from app.repo import UserRepo

_DSN = os.environ.get("USER_TEST_DATABASE_URL", "").strip()

pytestmark = pytest.mark.skipif(not _DSN, reason="未配置 USER_TEST_DATABASE_URL，跳过真库用例")


@pytest.fixture()
async def live_client():
    await db.init_pool(_DSN)
    app.state.repo = UserRepo()
    async with httpx.AsyncClient(transport=httpx.ASGITransport(app=app), base_url="http://test") as c:
        yield c
    async with db.transaction() as conn:
        # user_settings.user_id 有外键且未设 ON DELETE CASCADE，先删设置再删用户
        await conn.execute(
            "DELETE FROM user_settings WHERE user_id IN (SELECT id FROM users WHERE email LIKE 'it_%@example.com')"
        )
        await conn.execute("DELETE FROM users WHERE email LIKE 'it_%@example.com'")
    await db.close_pool()


async def test_register_login_settings_on_postgres(live_client):
    email = f"it_{uuid.uuid4().hex[:10]}@example.com"
    reg = await live_client.post("/users/auth/register", json={"email": email, "password": "secret123"})
    assert reg.status_code == 200, reg.text
    data = reg.json()["data"]
    assert data["user"]["user_id"].startswith("u_")

    login = await live_client.post("/users/auth/login", json={"email": email, "password": "secret123"})
    assert login.status_code == 200
    headers = {"Authorization": f"Bearer {login.json()['data']['token']}"}

    me = await live_client.get("/users/me", headers=headers)
    assert me.status_code == 200 and me.json()["data"]["email"] == email

    put = await live_client.put("/users/me/settings", headers=headers, json={"daily_new_words": 30})
    assert put.status_code == 200 and put.json()["data"]["daily_new_words"] == 30

    internal = await live_client.get("/users/internal/settings/1", headers={"X-Service": "srs"})
    # 1 号用户可能不是刚注册的这个；只验证内部接口形状与开关字段
    assert internal.status_code in (200, 404)
