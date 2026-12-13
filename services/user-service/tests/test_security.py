"""密码哈希与 token 单测（stdlib 实现，不依赖第三方库）。"""

from __future__ import annotations

import time

import pytest

from app.errors import ERR_TOKEN_EXPIRED, ApiError
from app.security import create_token, decode_token, hash_password, sign, verify_password


def test_password_hash_roundtrip():
    stored = hash_password("secret123")
    assert stored.startswith("scrypt$")
    assert verify_password(stored, "secret123") is True
    assert verify_password(stored, "secret124") is False
    # 同一密码两次哈希盐不同
    assert hash_password("secret123") != stored


def test_verify_password_rejects_garbage():
    assert verify_password("not-a-hash", "x") is False
    assert verify_password("bcrypt$1$2$3$4$5", "x") is False


def test_token_roundtrip_and_sub_is_numeric_string():
    token = create_token(42, "test-secret", ttl_hours=1)
    payload = decode_token(token, "test-secret")
    assert payload["sub"] == "42"
    assert int(payload["sub"]) == 42  # srs-service 的 _to_user_id 依赖这点


def test_token_rejects_wrong_secret_and_tampering():
    token = create_token(1, "secret-a", ttl_hours=1)
    with pytest.raises(ApiError):
        decode_token(token, "secret-b")
    header, body, sig = token.split(".")
    with pytest.raises(ApiError):
        decode_token(f"{header}.{body}.{sig[:-1]}x", "secret-a")


def test_expired_token():
    past = {"sub": "1", "iat": int(time.time()) - 100, "exp": int(time.time()) - 10}
    token = sign(past, "test-secret")
    with pytest.raises(ApiError) as exc:
        decode_token(token, "test-secret", leeway=0)
    assert exc.value.code == ERR_TOKEN_EXPIRED
