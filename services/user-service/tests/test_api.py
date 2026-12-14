"""接口层用例（ASGI + 内存仓库）：契约形状、错误码、鉴权、设置更新。"""

from __future__ import annotations


async def test_register_returns_token_and_public_id(client):
    resp = await client.post(
        "/users/auth/register", json={"email": "New@Example.com", "password": "secret123", "nickname": "小明"}
    )
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert data["user"]["user_id"] == "u_000001"
    assert data["user"]["email"] == "new@example.com"  # 统一小写
    assert data["user"]["nickname"] == "小明"
    assert data["token"].count(".") == 2
    assert data["expires_in"] == 168 * 3600


async def test_register_duplicate_email_conflict(client):
    payload = {"email": "dup@example.com", "password": "secret123"}
    assert (await client.post("/users/auth/register", json=payload)).status_code == 200
    resp = await client.post("/users/auth/register", json=payload)
    assert resp.status_code == 409
    assert resp.json()["code"] == 50001


async def test_register_invalid_email_and_short_password(client):
    bad_email = await client.post("/users/auth/register", json={"email": "nope", "password": "secret123"})
    assert bad_email.status_code == 400 and bad_email.json()["code"] == 10001
    short_pw = await client.post("/users/auth/register", json={"email": "ok@example.com", "password": "123"})
    assert short_pw.status_code == 400 and short_pw.json()["code"] == 10001


async def test_login_ok_and_wrong_password(client):
    await client.post("/users/auth/register", json={"email": "l@example.com", "password": "secret123"})
    ok = await client.post("/users/auth/login", json={"email": "L@example.com", "password": "secret123"})
    assert ok.status_code == 200 and ok.json()["data"]["token"]
    bad = await client.post("/users/auth/login", json={"email": "l@example.com", "password": "wrong-pass"})
    assert bad.status_code == 401 and bad.json()["code"] == 20001
    unknown = await client.post("/users/auth/login", json={"email": "none@example.com", "password": "secret123"})
    assert unknown.status_code == 401


async def test_me_requires_token(client):
    no_auth = await client.get("/users/me")
    assert no_auth.status_code == 401 and no_auth.json()["code"] == 20001
    garbage = await client.get("/users/me", headers={"Authorization": "Bearer not-a-jwt"})
    assert garbage.status_code == 401


async def test_me_returns_profile(client, auth):
    headers = await auth("me@example.com")
    resp = await client.get("/users/me", headers=headers)
    assert resp.status_code == 200
    assert resp.json()["data"]["email"] == "me@example.com"


async def test_settings_defaults_and_update(client, auth):
    headers = await auth("set@example.com")
    got = (await client.get("/users/me/settings", headers=headers)).json()["data"]
    assert got["daily_new_words"] == 20
    assert got["fsrs_model_kind"] == "universal"
    assert got["hint_enabled"] is True

    put = await client.put(
        "/users/me/settings", headers=headers, json={"daily_new_words": 25, "fsrs_model_kind": "personalized"}
    )
    assert put.status_code == 200
    assert put.json()["data"]["daily_new_words"] == 25
    assert put.json()["data"]["fsrs_model_kind"] == "personalized"


async def test_settings_out_of_range_rejected(client, auth):
    headers = await auth("range@example.com")
    resp = await client.put("/users/me/settings", headers=headers, json={"daily_new_words": 60})
    assert resp.status_code == 400 and resp.json()["code"] == 10001


async def test_fsrs_model_status(client, auth):
    headers = await auth("fsrs@example.com")
    data = (await client.get("/users/me/fsrs-model-status", headers=headers)).json()["data"]
    assert data["model_kind"] == "universal"
    assert data["training"]["status"] == "not_started"


async def test_internal_verify_and_settings(client, auth):
    headers = await auth("int@example.com")
    token = headers["Authorization"].split(" ", 1)[1]

    # 没带 X-Service → 403
    missing = await client.post("/users/internal/auth/verify", json={"token": token})
    assert missing.status_code == 403

    verified = await client.post("/users/internal/auth/verify", json={"token": token}, headers={"X-Service": "srs"})
    assert verified.status_code == 200
    data = verified.json()["data"]
    assert data["user_id"] == 1 and data["user_uid"] == "u_000001"

    bad_token = await client.post(
        "/users/internal/auth/verify", json={"token": "x.y.z"}, headers={"X-Service": "srs"}
    )
    assert bad_token.status_code == 401

    settings = (await client.get("/users/internal/settings/1", headers={"X-Service": "srs"})).json()["data"]
    # srs-service 的 clients.get_user_settings 读的是这三个键
    assert settings["daily_new_words"] == 20
    assert settings["hint_enabled"] is True
    assert settings["fsrs_model_kind"] == "universal"
