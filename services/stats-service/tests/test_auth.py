import base64
import time
import uuid

import jwt
import pytest
from cryptography.hazmat.primitives import serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey

from app.auth import JwksVerifier, bearer_token, parse_user_id
from app.errors import ApiError


def _b64(value: bytes) -> str:
    return base64.urlsafe_b64encode(value).rstrip(b"=").decode("ascii")


def _jwk(private: Ed25519PrivateKey, kid: str = "k1") -> dict:
    public: Ed25519PublicKey = private.public_key()
    raw = public.public_bytes(serialization.Encoding.Raw, serialization.PublicFormat.Raw)
    return {"kty": "OKP", "crv": "Ed25519", "x": _b64(raw), "kid": kid, "alg": "EdDSA", "use": "sig"}


@pytest.fixture(scope="module")
def keypair():
    private = Ed25519PrivateKey.generate()
    return private, _jwk(private)


def make_token(
    private: Ed25519PrivateKey,
    *,
    sub: str = "42",
    token_use: str = "user",
    iss: str = "auth-service",
    aud: str = "retain-the-word",
    kid: str | None = "k1",
    exp_delta: int = 300,
) -> str:
    now = int(time.time())
    payload = {
        "iss": iss,
        "aud": aud,
        "sub": sub,
        "exp": now + exp_delta,
        "iat": now,
        "jti": uuid.uuid4().hex,
        "token_use": token_use,
    }
    headers = {"kid": kid} if kid is not None else None
    return jwt.encode(payload, private, algorithm="EdDSA", headers=headers)


def make_verifier(jwk: dict, *, calls: list[int] | None = None, clock=None):
    async def fetcher():
        if calls is not None:
            calls.append(1)
        return {"keys": [jwk]}

    kwargs = {"fetcher": fetcher}
    if clock is not None:
        kwargs["clock"] = clock
    return JwksVerifier(
        "http://127.0.0.1:9/auth/.well-known/jwks.json",
        "auth-service",
        "retain-the-word",
        **kwargs,
    )


def test_bearer_token_rejects_missing_and_malformed_values() -> None:
    assert bearer_token("Bearer abc.def") == "abc.def"
    assert bearer_token("bearer abc.def") == "abc.def"
    for value in (None, "", "abc", "Basic abc", "Bearer", "Bearer a b"):
        with pytest.raises(ApiError) as caught:
            bearer_token(value)
        assert (caught.value.status_code, caught.value.code) == (401, 20001)


@pytest.mark.parametrize("sub", ["42", "9223372036854775807", "1"])
def test_parse_user_id_accepts_positive_numeric_int64(sub: str) -> None:
    assert parse_user_id(sub) == int(sub)


@pytest.mark.parametrize(
    "sub",
    ["u_00000042", "0", "-1", " 42", "42 ", "9223372036854775808", "1.0", "", None, 42, True],
)
def test_parse_user_id_rejects_public_prefixed_non_positive_and_bool(sub) -> None:
    with pytest.raises(ApiError) as caught:
        parse_user_id(sub)
    assert (caught.value.status_code, caught.value.code) == (401, 20001)


async def test_valid_user_token_is_accepted_and_jwks_cached_until_expiry(keypair) -> None:
    private, jwk = keypair
    now = [1000.0]
    calls: list[int] = []
    verifier = make_verifier(jwk, calls=calls, clock=lambda: now[0])
    assert await verifier.verify(make_token(private, sub="42")) == 42
    assert await verifier.verify(make_token(private, sub="43")) == 43
    assert len(calls) == 1
    now[0] = 1000.0 + 301.0
    assert await verifier.verify(make_token(private, sub="44")) == 44
    assert len(calls) == 2


async def test_unknown_kid_forces_a_refresh_after_rotation(keypair) -> None:
    private1, jwk1 = keypair
    private2 = Ed25519PrivateKey.generate()
    jwk2 = _jwk(private2, kid="k2")
    now = [1000.0]
    calls = [0]

    async def fetcher():
        calls[0] += 1
        keys = [jwk1] if calls[0] == 1 else [jwk1, jwk2]
        return {"keys": keys}

    verifier = JwksVerifier(
        "http://127.0.0.1:9/jwks",
        "auth-service",
        "retain-the-word",
        fetcher=fetcher,
        clock=lambda: now[0],
    )
    assert await verifier.verify(make_token(private1)) == 42
    assert calls[0] == 1
    now[0] += 2.0
    assert await verifier.verify(make_token(private2, kid="k2")) == 42
    assert calls[0] == 2


async def test_expired_token_uses_20002(keypair) -> None:
    private, jwk = keypair
    verifier = make_verifier(jwk)
    token = make_token(private, exp_delta=-60)
    with pytest.raises(ApiError) as caught:
        await verifier.verify(token)
    assert (caught.value.status_code, caught.value.code) == (401, 20002)


@pytest.mark.parametrize(
    "issuer,audience,key",
    [
        ("other-issuer", "retain-the-word", None),
        ("auth-service", "other-audience", None),
        ("auth-service", "retain-the-word", "other-key"),
    ],
)
async def test_wrong_issuer_audience_or_signature_is_401(keypair, issuer, audience, key) -> None:
    private, jwk = keypair
    signing_key = Ed25519PrivateKey.generate() if key == "other-key" else private
    token = make_token(signing_key, iss=issuer, aud=audience)
    verifier = make_verifier(jwk)
    with pytest.raises(ApiError) as caught:
        await verifier.verify(token)
    assert (caught.value.status_code, caught.value.code) == (401, 20001)


async def test_service_token_cannot_call_user_route(keypair) -> None:
    private, jwk = keypair
    verifier = make_verifier(jwk)
    with pytest.raises(ApiError) as caught:
        await verifier.verify(make_token(private, token_use="service", sub="svc:stats-service"))
    assert (caught.value.status_code, caught.value.code) == (403, 30001)


async def test_other_token_use_rejected(keypair) -> None:
    private, jwk = keypair
    verifier = make_verifier(jwk)
    with pytest.raises(ApiError) as caught:
        await verifier.verify(make_token(private, token_use="access"))
    assert (caught.value.status_code, caught.value.code) == (401, 20001)


@pytest.mark.parametrize("sub", ["u_00000042", "0", "9223372036854775808"])
async def test_token_with_invalid_numeric_sub_is_401(keypair, sub) -> None:
    private, jwk = keypair
    verifier = make_verifier(jwk)
    with pytest.raises(ApiError) as caught:
        await verifier.verify(make_token(private, sub=sub))
    assert (caught.value.status_code, caught.value.code) == (401, 20001)


async def test_missing_kid_or_wrong_algorithm_is_401(keypair) -> None:
    private, jwk = keypair
    verifier = make_verifier(jwk)
    for token in (
        make_token(private, kid=None),
        jwt.encode(
            {"iss": "auth-service", "aud": "retain-the-word", "sub": "42", "exp": int(time.time()) + 300, "iat": int(time.time()), "jti": "x", "token_use": "user"},
            "test-secret-for-hmac-sha256-at-least-32-bytes",
            algorithm="HS256",
            headers={"kid": "k1"},
        ),
    ):
        with pytest.raises(ApiError) as caught:
            await verifier.verify(token)
        assert (caught.value.status_code, caught.value.code) == (401, 20001)


async def test_jwks_unavailable_or_empty_is_503_90002(keypair) -> None:
    private, _ = keypair

    async def unavailable():
        raise RuntimeError("boom")

    async def empty():
        return {"keys": []}

    for fetcher in (unavailable, empty):
        verifier = JwksVerifier(
            "http://127.0.0.1:9/jwks", "auth-service", "retain-the-word", fetcher=fetcher
        )
        with pytest.raises(ApiError) as caught:
            await verifier.verify(make_token(private))
        assert (caught.value.status_code, caught.value.code) == (503, 90002)
