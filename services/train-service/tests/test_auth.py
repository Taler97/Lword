"""train-service 服务间认证：EdDSA/JWKS、scope 和 HTTP 中间件。"""

from __future__ import annotations

import base64
import time
import uuid

import httpx
import jwt
import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from app import auth, main


def _b64(value: bytes) -> str:
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode("ascii")


def _keypair(kid: str = "k1"):
    private = Ed25519PrivateKey.generate()
    raw = private.public_key().public_bytes(
        serialization.Encoding.Raw, serialization.PublicFormat.Raw
    )
    jwk = {
        "kty": "OKP",
        "crv": "Ed25519",
        "alg": "EdDSA",
        "use": "sig",
        "kid": kid,
        "x": _b64(raw),
    }
    return private, jwk


def _token(private, *, kid: str = "k1", **overrides) -> str:
    now = int(time.time())
    claims = {
        "iss": "auth-service",
        "aud": "retain-the-word",
        "sub": "svc:test-client",
        "cid": "test-client",
        "token_use": "service",
        "scope": "train:compute",
        "iat": now,
        "exp": now + 300,
        "jti": str(uuid.uuid4()),
    }
    claims.update(overrides)
    for key in [k for k, v in claims.items() if v is None]:
        del claims[key]
    return jwt.encode(claims, private, algorithm="EdDSA", headers={"kid": kid})


def _verifier(jwk: dict, *, fetcher=None):
    async def default_fetcher():
        return {"keys": [jwk]}
    return auth.JwksVerifier(
        "http://auth.invalid/auth/.well-known/jwks.json",
        "auth-service",
        "retain-the-word",
        fetcher=fetcher or default_fetcher,
    )


async def test_verify_accepts_valid_service_token_for_required_scope():
    private, jwk = _keypair()
    claims = await _verifier(jwk).verify(_token(private), "train:compute")
    assert claims["sub"] == "svc:test-client"
    assert claims["token_use"] == "service"


@pytest.mark.parametrize(
    ("overrides", "scope", "expected"),
    [
        ({"scope": "word:internal:read"}, "train:compute", 30001),
        ({"token_use": "user", "sub": "42"}, "train:compute", 30001),
        ({"iss": "somewhere-else"}, "train:compute", 20001),
        ({"aud": "another-audience"}, "train:compute", 20001),
        ({"jti": None}, "train:compute", 20001),
        ({"sub": "not-a-service"}, "train:compute", 20001),
        ({"exp": int(time.time()) - 120}, "train:compute", 20002),
    ],
)
async def test_verify_rejects_bad_claims(overrides, scope, expected):
    private, jwk = _keypair()
    with pytest.raises(auth.AuthError) as caught:
        await _verifier(jwk).verify(_token(private, **overrides), scope)
    assert caught.value.code == expected


async def test_verify_rejects_bad_signature_alg_and_kid():
    private, jwk = _keypair()
    other, _ = _keypair()
    verifier = _verifier(jwk)
    for token in [
        _token(other),
        _token(private, kid="k9"),
        jwt.encode({"sub": "svc:test-client"}, "secret", algorithm="HS256", headers={"kid": "k1"}),
    ]:
        with pytest.raises(auth.AuthError) as caught:
            await verifier.verify(token, "train:compute")
        assert caught.value.code == 20001


async def test_jwks_cache_and_unknown_kid_refresh():
    old_private, old_jwk = _keypair("k1")
    new_private, new_jwk = _keypair("k2")
    now = [100.0]
    calls = 0

    async def fetcher():
        nonlocal calls
        calls += 1
        return {"keys": [old_jwk, new_jwk] if calls > 1 else [old_jwk]}

    verifier = auth.JwksVerifier(
        "http://auth.invalid/jwks", "auth-service", "retain-the-word",
        fetcher=fetcher, clock=lambda: now[0],
    )
    await verifier.verify(_token(old_private), "train:compute")
    await verifier.verify(_token(old_private), "train:compute")
    assert calls == 1
    now[0] += 2.0
    await verifier.verify(_token(new_private, kid="k2"), "train:compute")
    assert calls == 2


def test_required_scope_matrix():
    assert auth.required_scope("POST", "/train/fsrs/compute") == "train:compute"
    assert auth.required_scope("POST", "/train/fsrs/compute-batch") == "train:compute"
    assert auth.required_scope("GET", "/train/params/42") == "train:compute"
    assert auth.required_scope("PUT", "/train/params/42") == "train:model:import"
    assert auth.required_scope("DELETE", "/train/params/42") == "train:model:import"
    assert auth.required_scope("POST", "/train/internal/models/import") == "train:model:import"
    assert auth.required_scope("POST", "/train/fsrs/model/switch") == "train:model:import"
    assert auth.required_scope("GET", "/healthz") is None


@pytest.fixture
async def auth_client(monkeypatch):
    private, jwk = _keypair()
    verifier = _verifier(jwk)
    monkeypatch.setattr(main.app.state, "auth_verifier", verifier)
    transport = httpx.ASGITransport(app=main.app)
    async with httpx.AsyncClient(transport=transport, base_url="http://train") as client:
        yield client, private


async def test_http_requires_service_token(auth_client):
    client, private = auth_client
    no_token = await client.post("/train/fsrs/compute", json={"user_id": 42, "rating": "good"})
    assert no_token.status_code == 401
    assert no_token.json()["code"] == 20001
    assert (await client.get("/healthz")).status_code == 200
    ok = await client.post(
        "/train/fsrs/compute",
        json={"user_id": 42, "rating": "good"},
        headers={"Authorization": "Bearer " + _token(private)},
    )
    assert ok.status_code == 200
    assert ok.json()["code"] == 0


async def test_http_scope_boundary_and_user_token_rejected(auth_client):
    client, private = auth_client
    compute = _token(private, scope="train:compute")
    narrow = {"Authorization": "Bearer " + compute}
    put = await client.put("/train/params/42", json={"weights": [1]}, headers=narrow)
    assert put.status_code == 403
    assert put.json()["code"] == 30001
    switch = await client.post("/train/fsrs/model/switch", json={}, headers=narrow)
    assert switch.status_code == 403
    import_model = await client.post("/train/internal/models/import", json={}, headers=narrow)
    assert import_model.status_code == 403
    user_token = _token(private, scope="train:model:import", token_use="user", sub="42")
    rejected = await client.put(
        "/train/params/42", json={"weights": [1]},
        headers={"Authorization": "Bearer " + user_token},
    )
    assert rejected.status_code == 403
    assert rejected.json()["code"] == 30001
