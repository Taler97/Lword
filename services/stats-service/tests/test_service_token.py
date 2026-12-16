import asyncio
import json

import httpx
import pytest

from app.errors import ApiError
from app.service_token import ServiceTokenProvider


def success(token: str = "service-token", expires_in=100) -> httpx.Response:
    return httpx.Response(
        200,
        json={
            "code": 0,
            "message": "ok",
            "data": {
                "access_token": token,
                "token_type": "Bearer",
                "expires_in": expires_in,
                "scope": "srs:reviews:export srs:states:read",
            },
        },
    )


async def make_provider(handler, *, clock=lambda: 1000.0, secret="client-secret"):
    client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    provider = ServiceTokenProvider(
        auth_service_url="http://auth.invalid/",
        client_id="stats-service",
        client_secret=secret,
        http_client=client,
        clock=clock,
    )
    return provider, client


async def test_token_is_cached_and_refreshed_after_lifetime_margin() -> None:
    now = [1000.0]
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        calls.append(request)
        return success(f"token-{len(calls)}")

    provider, client = await make_provider(handler, clock=lambda: now[0])
    async with client:
        assert await provider.get() == "token-1"
        assert await provider.get() == "token-1"
        now[0] = 1089.9
        assert await provider.get() == "token-1"
        now[0] = 1090.0
        assert await provider.get() == "token-2"
    assert len(calls) == 2
    first = calls[0]
    assert first.method == "POST"
    assert str(first.url) == "http://auth.invalid/auth/service-token"
    assert json.loads(first.content) == {
        "client_id": "stats-service",
        "client_secret": "client-secret",
    }
    assert "authorization" not in first.headers


async def test_concurrent_first_gets_coalesce_into_one_exchange() -> None:
    started = asyncio.Event()
    release = asyncio.Event()
    calls = 0

    async def handler(_request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        started.set()
        await release.wait()
        return success()

    provider, client = await make_provider(handler)
    async with client:
        tasks = [asyncio.create_task(provider.get()) for _ in range(8)]
        await asyncio.wait_for(started.wait(), timeout=2)
        await asyncio.sleep(0)
        release.set()
        assert await asyncio.gather(*tasks) == ["service-token"] * 8
    assert calls == 1


async def test_invalidate_only_clears_current_token() -> None:
    calls = 0

    def handler(_request: httpx.Request) -> httpx.Response:
        nonlocal calls
        calls += 1
        return success(f"token-{calls}")

    provider, client = await make_provider(handler)
    async with client:
        assert await provider.get() == "token-1"
        provider.invalidate("different-token")
        assert await provider.get() == "token-1"
        assert calls == 1
        provider.invalidate("token-1")
        assert await provider.get() == "token-2"
        assert calls == 2


@pytest.mark.parametrize(
    "response",
    [
        httpx.Response(500, json={"code": 90001, "message": "boom", "data": None}),
        httpx.Response(401, json={"code": 20001, "message": "invalid", "data": None}),
        httpx.Response(200, json={"code": 90001, "message": "not success", "data": None}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": {}}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": {"access_token": "", "expires_in": 100}}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": {"access_token": "t", "expires_in": 0}}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": {"access_token": "t", "expires_in": True}}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": {"access_token": "t", "expires_in": "100"}}),
        httpx.Response(200, text="not-json"),
    ],
)
async def test_exchange_errors_map_to_502_90003(response: httpx.Response) -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        return response

    provider, client = await make_provider(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await provider.get()
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_network_error_is_502_90003() -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("unreachable")

    provider, client = await make_provider(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await provider.get()
    assert (caught.value.status_code, caught.value.code) == (502, 90003)
