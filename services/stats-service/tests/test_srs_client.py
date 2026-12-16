from datetime import datetime, timezone

import httpx
import pytest

from app.errors import ApiError
from app.srs import SrsClient

UNTIL = datetime(2026, 12, 16, 12, 20, 0, 123000, tzinfo=timezone.utc)


def record(word_id="w_00000001", reviewed_at="2026-12-16T01:00:00.000Z", **overrides):
    value = {
        "word_id": word_id,
        "rating": "good",
        "hint_level": "none",
        "reviewed_at": reviewed_at,
        "interval_before": 0,
        "interval_after": 1,
        "stability_before": 0.1,
        "stability_after": 1.0,
        "state_before": None,
        "state_after": "learning",
        "difficulty_before": 1.0,
        "difficulty_after": 1.0,
        "elapsed_days": 0,
        "scheduled_days": 1,
        "model_kind": "universal",
        "fsrs_version": None,
    }
    value.update(overrides)
    return value


class StubTokens:
    def __init__(self, token="t1"):
        self.token = token
        self.gets = 0
        self.invalidated = []

    async def get(self):
        self.gets += 1
        return self.token

    def invalidate(self, token=None):
        self.invalidated.append(token)
        if token is None or token == self.token:
            self.token = "t2"


def envelope(data):
    return {"code": 0, "message": "ok", "data": data}


def make_client(handler, tokens=None):
    tokens = tokens or StubTokens()
    client = httpx.AsyncClient(transport=httpx.MockTransport(handler))
    return SrsClient("http://srs.invalid", tokens, client), client, tokens


async def test_export_paginates_with_one_fixed_until_and_strict_success_envelope() -> None:
    requests = []
    pages = {
        1: [record("w_00000001", "2026-12-16T01:00:00.000Z"), record("w_00000002", "2026-12-16T02:00:00.000Z")],
        2: [record("w_00000003", "2026-12-16T03:00:00.000Z")],
    }

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        assert request.method == "GET"
        assert request.url.path == "/srs/internal/reviews/export"
        assert request.headers["authorization"] == "Bearer t1"
        assert request.url.params["user_id"] == "42"
        assert request.url.params["since"] == "1970-01-01T00:00:00.000Z"
        assert request.url.params["until"] == "2026-12-16T12:20:00.123Z"
        assert request.url.params["page_size"] == "1000"
        page = int(request.url.params["page"])
        return httpx.Response(200, json=envelope({"records": pages[page], "page": page, "page_size": 1000, "total": 3}))

    srs, client, tokens = make_client(handler)
    async with client:
        result = await srs.export_reviews(42, UNTIL)
    assert [item.word_id for item in result] == ["w_00000001", "w_00000002", "w_00000003"]
    assert len(requests) == 2
    assert [request.url.params["page"] for request in requests] == ["1", "2"]
    # One until value for the entire scan; pages are not restarted with a new clock.
    assert {request.url.params["until"] for request in requests} == {"2026-12-16T12:20:00.123Z"}
    assert tokens.invalidated == []


async def test_empty_history_is_one_empty_page_and_no_state_request() -> None:
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        calls.append(request)
        return httpx.Response(200, json=envelope({"records": [], "page": 1, "page_size": 1000, "total": 0}))

    srs, client, tokens = make_client(handler)
    async with client:
        # An empty list must make zero batch calls; we can observe that only one HTTP call is made.
        assert await srs.export_reviews(42, UNTIL) == []
        assert await srs.get_states(42, []) == []
    assert len(calls) == 1


async def test_401_invalidates_token_once_and_retries_with_new_service_token() -> None:
    authorizations = []

    def handler(request: httpx.Request) -> httpx.Response:
        authorization = request.headers["authorization"]
        authorizations.append(authorization)
        if authorization == "Bearer t1":
            return httpx.Response(401, json={"code": 20001, "message": "expired", "data": None})
        return httpx.Response(200, json=envelope({"records": [], "page": 1, "page_size": 1000, "total": 0}))

    srs, client, tokens = make_client(handler)
    async with client:
        assert await srs.export_reviews(42, UNTIL) == []
    assert authorizations == ["Bearer t1", "Bearer t2"]
    assert tokens.invalidated == ["t1"]


async def test_second_401_is_502_not_endless_retry() -> None:
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        calls.append(request.headers["authorization"])
        return httpx.Response(401, json={"code": 20001, "message": "not valid", "data": None})

    tokens = StubTokens()
    # invalidate() changes token only from t1; later t2 stays t2.
    srs, client, tokens = make_client(handler, tokens)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)
    assert calls == ["Bearer t1", "Bearer t2"]


@pytest.mark.parametrize(
    "page1",
    [
        # total changes across pages
        {"records": [record()], "page": 1, "page_size": 1000, "total": 2},
        # page is not the requested page
        {"records": [record()], "page": 2, "page_size": 1000, "total": 1},
        # response advertises a different page size
        {"records": [record()], "page": 1, "page_size": 500, "total": 1},
        # record count exceeds total
        {"records": [record(), record("w_00000002")], "page": 1, "page_size": 1000, "total": 1},
        # invalid rating
        {"records": [record(rating="perfect")], "page": 1, "page_size": 1000, "total": 1},
        # invalid word id
        {"records": [record(word_id="u_00000001")], "page": 1, "page_size": 1000, "total": 1},
        # invalid state_before
        {"records": [record(state_before="crammed")], "page": 1, "page_size": 1000, "total": 1},
        # naive reviewed_at cannot be bucketed reliably
        {"records": [record(reviewed_at="2026-12-16T01:00:00")], "page": 1, "page_size": 1000, "total": 1},
        # time beyond fixed until
        {"records": [record(reviewed_at="2026-12-16T12:20:00.124Z")], "page": 1, "page_size": 1000, "total": 1},
        # reviewed_at must be nondecreasing across the export
        {"records": [record("w_00000001", "2026-12-16T02:00:00.000Z"), record("w_00000002", "2026-12-16T01:00:00.000Z")], "page": 1, "page_size": 1000, "total": 2},
        # page has the right number shape but not response shape
        {"records": "not a list", "page": 1, "page_size": 1000, "total": 1},
    ],
)
async def test_export_contract_violations_are_502_90003(page1) -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=envelope(page1))

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_export_total_inconsistency_and_short_page_are_502() -> None:
    pages = {1: {"records": [record()], "page": 1, "page_size": 1000, "total": 2}, 2: {"records": [], "page": 2, "page_size": 1000, "total": 2}}

    def short_page(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        return httpx.Response(200, json=envelope(pages[page]))

    srs, client, _ = make_client(short_page)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)

    pages2 = {1: {"records": [record()], "page": 1, "page_size": 1000, "total": 2}, 2: {"records": [record("w_00000002")], "page": 2, "page_size": 1000, "total": 3}}

    def changed_total(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        return httpx.Response(200, json=envelope(pages2[page]))

    srs, client, _ = make_client(changed_total)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


@pytest.mark.parametrize(
    "response",
    [
        httpx.Response(500, json={"code": 90001, "message": "boom", "data": None}),
        httpx.Response(200, json={"code": 90001, "message": "bad", "data": None}),
        httpx.Response(200, json={"code": 0, "message": "ok", "data": None}),
        httpx.Response(200, text="not-json"),
        httpx.Response(200, json={"code": True, "message": "ok", "data": {}}),
    ],
)
async def test_export_http_or_envelope_failures_are_502(response) -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        return response

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_network_failure_is_502_90003() -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("unreachable")

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_states_batch_chunks_at_2000_with_numeric_user_and_preserves_requested_order() -> None:
    chunks = []
    word_ids = [f"w_{index:08d}" for index in range(1, 2002)]

    def handler(request: httpx.Request) -> httpx.Response:
        assert request.method == "POST"
        assert request.url.path == "/srs/internal/states/batch"
        assert request.headers["authorization"] == "Bearer t1"
        import json

        body = json.loads(request.content)
        assert body["user_id"] == 42
        assert type(body["user_id"]) is int
        chunk = body["word_ids"]
        chunks.append(chunk)
        return httpx.Response(
            200,
            json=envelope({"states": [{"word_id": word, "mastery": None, "fsrs_state": "learning"} for word in chunk]}),
        )

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.get_states(42, word_ids)
    assert [len(chunk) for chunk in chunks] == [2000, 1]
    assert [item.word_id for item in result] == word_ids
    assert all(item.mastery is None and item.fsrs_state == "learning" for item in result)


async def test_states_missing_extra_or_duplicate_word_is_502() -> None:
    def make_handler(states_for_request):
        def handler(request: httpx.Request) -> httpx.Response:
            import json

            words = json.loads(request.content)["word_ids"]
            return httpx.Response(200, json=envelope({"states": states_for_request(words)}))

        return handler

    cases = [
        lambda words: [{"word_id": words[0], "mastery": "learning", "fsrs_state": "learning"}],
        lambda words: [{"word_id": w, "mastery": "learning", "fsrs_state": "learning"} for w in [*words, "w_99999999"]],
        lambda words: [{"word_id": words[0], "mastery": "learning", "fsrs_state": "learning"}] * 2,
        lambda words: [{"word_id": words[0], "mastery": 42, "fsrs_state": "learning"}, {"word_id": words[1], "mastery": None, "fsrs_state": "learning"}],
    ]
    for states_for_request in cases:
        srs, client, _ = make_client(make_handler(states_for_request))
        async with client:
            with pytest.raises(ApiError) as caught:
                await srs.get_states(42, ["w_00000001", "w_00000002"])
        assert (caught.value.status_code, caught.value.code) == (502, 90003)

async def test_repeated_record_is_counted_once_not_twice() -> None:
    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json=envelope({"records": [record(), record()], "page": 1, "page_size": 1000, "total": 1}),
        )

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.export_reviews(42, UNTIL)
    assert len(result) == 1
    assert result[0].word_id == "w_00000001"


async def test_repeated_record_leaving_total_incomplete_is_502() -> None:
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        calls.append(page)
        return httpx.Response(
            200,
            json=envelope({"records": [record()], "page": page, "page_size": 1000, "total": 2}),
        )

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_reviews(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)
    assert calls == [1, 2]
