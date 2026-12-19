from datetime import datetime, timezone
from itertools import count

import httpx
import pytest

from app.errors import ApiError
from app.srs import SrsClient

UNTIL = datetime(2026, 12, 16, 12, 20, 0, 123000, tzinfo=timezone.utc)
_OPERATION_SEQ = count(1)


def attempt(
    word_id="w_00000001",
    created_at="2026-12-16T01:00:00.000Z",
    stage="review",
    rating="good",
    operation_id=None,
    **overrides,
):
    if operation_id is None:
        operation_id = f"00000000-0000-4000-8000-{next(_OPERATION_SEQ):012d}"
    value = {
        "word_id": word_id,
        "stage": stage,
        "rating": rating,
        "operation_id": operation_id,
        "created_at": created_at,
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
        1: [
            attempt("w_00000001", "2026-12-16T01:00:00.000Z", "learn", None),
            attempt("w_00000002", "2026-12-16T02:00:00.000Z", "first_recall", "again"),
        ],
        2: [
            attempt("w_00000003", "2026-12-16T03:00:00.000Z", "review", "hard"),
        ],
    }

    def handler(request: httpx.Request) -> httpx.Response:
        requests.append(request)
        assert request.method == "GET"
        assert request.url.path == "/srs/internal/study-attempts/export"
        assert request.headers["authorization"] == "Bearer t1"
        assert request.url.params["user_id"] == "42"
        assert request.url.params["since"] == "1970-01-01T00:00:00.000Z"
        assert request.url.params["until"] == "2026-12-16T12:20:00.123Z"
        assert request.url.params["page_size"] == "1000"
        page = int(request.url.params["page"])
        return httpx.Response(
            200,
            json=envelope({"attempts": pages[page], "page": page, "page_size": 1000, "total": 3}),
        )

    srs, client, tokens = make_client(handler)
    async with client:
        result = await srs.export_study_attempts(42, UNTIL)
    assert [item.word_id for item in result] == ["w_00000001", "w_00000002", "w_00000003"]
    assert [item.stage for item in result] == ["learn", "first_recall", "review"]
    assert [item.rating for item in result] == [None, "again", "hard"]
    assert len(requests) == 2
    assert [request.url.params["page"] for request in requests] == ["1", "2"]
    # One until value for the entire scan; pages are not restarted with a new clock.
    assert {request.url.params["until"] for request in requests} == {"2026-12-16T12:20:00.123Z"}
    assert tokens.invalidated == []


async def test_empty_history_is_one_empty_page() -> None:
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        calls.append(request)
        return httpx.Response(200, json=envelope({"attempts": [], "page": 1, "page_size": 1000, "total": 0}))

    srs, client, _ = make_client(handler)
    async with client:
        assert await srs.export_study_attempts(42, UNTIL) == []
        assert await srs.get_states(42, []) == []
    assert len(calls) == 1


async def test_401_invalidates_token_once_and_retries_with_new_service_token() -> None:
    authorizations = []

    def handler(request: httpx.Request) -> httpx.Response:
        authorization = request.headers["authorization"]
        authorizations.append(authorization)
        if authorization == "Bearer t1":
            return httpx.Response(401, json={"code": 20001, "message": "expired", "data": None})
        return httpx.Response(200, json=envelope({"attempts": [], "page": 1, "page_size": 1000, "total": 0}))

    srs, client, tokens = make_client(handler)
    async with client:
        assert await srs.export_study_attempts(42, UNTIL) == []
    assert authorizations == ["Bearer t1", "Bearer t2"]
    assert tokens.invalidated == ["t1"]


async def test_second_401_is_502_not_endless_retry() -> None:
    calls = []

    def handler(request: httpx.Request) -> httpx.Response:
        calls.append(request.headers["authorization"])
        return httpx.Response(401, json={"code": 20001, "message": "not valid", "data": None})

    tokens = StubTokens()
    srs, client, tokens = make_client(handler, tokens)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)
    assert calls == ["Bearer t1", "Bearer t2"]


def _missing_rating():
    value = attempt(stage="learn", rating=None)
    value.pop("rating")
    return value


@pytest.mark.parametrize(
    "payload",
    [
        # page is not the requested page
        {"attempts": [attempt()], "page": 2, "page_size": 1000, "total": 1},
        # response advertises a different page size
        {"attempts": [attempt()], "page": 1, "page_size": 500, "total": 1},
        # record count exceeds total
        {"attempts": [attempt(), attempt("w_00000002")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt()], "page": 1, "page_size": 1000, "total": True},
        # invalid stage / word id
        {"attempts": [attempt(stage="crammed")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt(word_id="u_00000001")], "page": 1, "page_size": 1000, "total": 1},
        # rating must match the stage
        {"attempts": [attempt(stage="learn", rating="good")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt(stage="review", rating=None)], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt(stage="quick_known", rating="good")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [_missing_rating()], "page": 1, "page_size": 1000, "total": 1},
        # invalid operation id and timestamps
        {"attempts": [attempt(operation_id="not-a-uuid")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt(created_at="2026-12-16T01:00:00")], "page": 1, "page_size": 1000, "total": 1},
        {"attempts": [attempt(created_at="2026-12-16T12:20:00.124Z")], "page": 1, "page_size": 1000, "total": 1},
        # created_at must be nondecreasing across the export
        {
            "attempts": [
                attempt("w_00000001", "2026-12-16T02:00:00.000Z"),
                attempt("w_00000002", "2026-12-16T01:00:00.000Z"),
            ],
            "page": 1,
            "page_size": 1000,
            "total": 2,
        },
        # the same operation id cannot describe two different accepted actions
        {
            "attempts": [
                attempt("w_00000001", operation_id="00000000-0000-4000-8000-000000000999"),
                attempt("w_00000002", operation_id="00000000-0000-4000-8000-000000000999"),
            ],
            "page": 1,
            "page_size": 1000,
            "total": 2,
        },
        # wrong response shape
        {"attempts": "not a list", "page": 1, "page_size": 1000, "total": 1},
    ],
)
async def test_export_contract_violations_are_502_90003(payload) -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=envelope(payload))

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_learn_stage_with_null_rating_and_uppercase_uuid_are_accepted() -> None:
    value = attempt(stage="learn", rating=None, operation_id="ABCDEFAB-CDEF-4ABC-8ABC-ABCDEFABCDEF")

    def handler(_request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=envelope({"attempts": [value], "page": 1, "page_size": 1000, "total": 1}))

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.export_study_attempts(42, UNTIL)
    assert len(result) == 1
    assert result[0].rating is None
    assert result[0].operation_id == "abcdefab-cdef-4abc-8abc-abcdefabcdef"


async def test_quick_known_stage_with_null_rating_is_accepted() -> None:
    value = attempt(stage="quick_known", rating=None)

    def handler(_request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=envelope({"attempts": [value], "page": 1, "page_size": 1000, "total": 1}))

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.export_study_attempts(42, UNTIL)
    assert len(result) == 1
    assert result[0].stage == "quick_known"
    assert result[0].rating is None


async def test_first_recall_easy_is_accepted() -> None:
    value = attempt(stage="first_recall", rating="easy")

    def handler(_request: httpx.Request) -> httpx.Response:
        return httpx.Response(200, json=envelope({"attempts": [value], "page": 1, "page_size": 1000, "total": 1}))

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.export_study_attempts(42, UNTIL)
    assert len(result) == 1
    assert result[0].stage == "first_recall"
    assert result[0].rating == "easy"


async def test_export_total_inconsistency_and_short_page_are_502() -> None:
    pages = {
        1: {"attempts": [attempt()], "page": 1, "page_size": 1000, "total": 2},
        2: {"attempts": [], "page": 2, "page_size": 1000, "total": 2},
    }

    def short_page(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        return httpx.Response(200, json=envelope(pages[page]))

    srs, client, _ = make_client(short_page)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)

    pages2 = {
        1: {"attempts": [attempt()], "page": 1, "page_size": 1000, "total": 2},
        2: {"attempts": [attempt("w_00000002")], "page": 2, "page_size": 1000, "total": 3},
    }

    def changed_total(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        return httpx.Response(200, json=envelope(pages2[page]))

    srs, client, _ = make_client(changed_total)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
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
            await srs.export_study_attempts(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)


async def test_network_failure_is_502_90003() -> None:
    def handler(_request: httpx.Request) -> httpx.Response:
        raise httpx.ConnectError("unreachable")

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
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


async def test_states_omitted_word_is_allowed_but_extra_or_duplicate_word_is_502() -> None:
    def make_handler(states_for_request):
        def handler(request: httpx.Request) -> httpx.Response:
            import json

            words = json.loads(request.content)["word_ids"]
            return httpx.Response(200, json=envelope({"states": states_for_request(words)}))

        return handler

    srs, client, _ = make_client(
        make_handler(lambda words: [{"word_id": words[0], "mastery": "learning", "fsrs_state": "learning"}])
    )
    async with client:
        result = await srs.get_states(42, ["w_00000001", "w_00000002"])
    assert [item.word_id for item in result] == ["w_00000001"]

    cases = [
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


async def test_repeated_operation_is_counted_once_not_twice() -> None:
    repeated = attempt()

    def handler(request: httpx.Request) -> httpx.Response:
        return httpx.Response(
            200,
            json=envelope({"attempts": [repeated, repeated], "page": 1, "page_size": 1000, "total": 1}),
        )

    srs, client, _ = make_client(handler)
    async with client:
        result = await srs.export_study_attempts(42, UNTIL)
    assert len(result) == 1
    assert result[0].word_id == "w_00000001"


async def test_repeated_attempt_leaving_total_incomplete_is_502() -> None:
    calls = []
    repeated = attempt()

    def handler(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        calls.append(page)
        return httpx.Response(
            200,
            json=envelope({"attempts": [repeated], "page": page, "page_size": 1000, "total": 2}),
        )

    srs, client, _ = make_client(handler)
    async with client:
        with pytest.raises(ApiError) as caught:
            await srs.export_study_attempts(42, UNTIL)
    assert (caught.value.status_code, caught.value.code) == (502, 90003)
    assert calls == [1, 2]
