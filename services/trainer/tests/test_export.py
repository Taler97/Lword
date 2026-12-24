from __future__ import annotations

import json

import httpx
import pytest

from fsrs_trainer.export import ExportError, fetch_reviews, import_model


def test_fetch_reviews_pages_until_total_and_sends_filters():
    requests = []

    def handler(request: httpx.Request) -> httpx.Response:
        assert request.method == "GET"
        assert request.url.path == "/srs/internal/reviews/export"
        assert request.headers["authorization"] == "Bearer secret-token"
        params = dict(request.url.params)
        requests.append(params)
        page = int(params["page"])
        assert params["page_size"] == "2"
        assert params["user_id"] == "42"
        assert params["since"] == "2025-01-01T00:00:00Z"
        assert params["until"] == "2025-03-01T00:00:00Z"
        if page == 1:
            records = [{"word_id": "w1", "rating": "good"}, {"word_id": "w2", "rating": "again"}]
        elif page == 2:
            records = [{"word_id": "w3", "rating": "hard"}]
        else:
            raise AssertionError("requested page beyond total")
        return httpx.Response(200, json={"code": 0, "message": "ok", "data": {
            "records": records, "page": page, "page_size": 2, "total": 3,
        }})

    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        result = fetch_reviews(
            reviews_url="http://srs.test/srs/internal/reviews/export",
            token="secret-token", user_id=42, since="2025-01-01T00:00:00Z",
            until="2025-03-01T00:00:00Z", page_size=2, client=client,
        )
    assert result["total"] == 3
    assert [r["word_id"] for r in result["records"]] == ["w1", "w2", "w3"]
    assert [request["page"] for request in requests] == ["1", "2"]
    assert result["user_id"] == 42
    assert result["until"] == "2025-03-01T00:00:00Z"


def test_fetch_reviews_rejects_changed_total_and_hides_token():
    def handler(request: httpx.Request) -> httpx.Response:
        page = int(request.url.params["page"])
        data = {"records": [{"word_id": "w1"}], "page": page, "page_size": 1, "total": 2}
        if page == 2:
            data = {"records": [], "page": page, "page_size": 1, "total": 3}
        return httpx.Response(200, json={"code": 0, "data": data})

    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        with pytest.raises(ExportError, match="total changed") as caught:
            fetch_reviews(reviews_url="http://srs.test/export", token="secret-token", user_id=1, since="2025-01-01T00:00:00Z", page_size=1, client=client)
    assert "secret-token" not in str(caught.value)


def test_fetch_reviews_surfaces_envelope_error_without_token():
    transport = httpx.MockTransport(lambda request: httpx.Response(403, json={"code": 30001, "message": "forbidden"}))
    with httpx.Client(transport=transport) as client:
        with pytest.raises(ExportError) as caught:
            fetch_reviews(reviews_url="http://srs.test/export", token="secret-token", user_id=1, since="2025-01-01T00:00:00Z", client=client)
    assert "403" in str(caught.value)
    assert "secret-token" not in str(caught.value)


def test_import_model_posts_exact_payload_and_returns_nonactive_data():
    received = {}

    def handler(request: httpx.Request) -> httpx.Response:
        assert request.method == "POST"
        assert request.url.path == "/train/internal/models/import"
        assert request.headers["authorization"] == "Bearer import-token"
        received.update(json.loads(request.content))
        return httpx.Response(200, json={"code": 0, "data": {
            "model_id": "abc123", "user_id": "u_1", "is_active": False, "switchable": True,
        }})

    payload = {"user_id": "u_1", "algorithm": "FSRS-6", "weights": [0.1] * 21, "holdout_rmse": 0.2}
    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        data = import_model(import_url="http://train.test/train/internal/models/import", token="import-token", payload=payload, client=client)
    assert received == payload
    assert data["is_active"] is False
    assert data["model_id"] == "abc123"


def test_export_time_formatting_handles_datetime_timezone():
    from datetime import datetime, timezone
    seen = []

    def handler(request: httpx.Request) -> httpx.Response:
        seen.append(dict(request.url.params))
        return httpx.Response(200, json={"code": 0, "data": {"records": [], "page": 1, "total": 0}})

    aware = datetime(2025, 1, 1, 8, 0, tzinfo=timezone.utc)
    with httpx.Client(transport=httpx.MockTransport(handler)) as client:
        fetch_reviews(reviews_url="http://srs.test/export", token="t", user_id=1, since=aware, client=client)
    assert seen[0]["since"] == "2025-01-01T08:00:00Z"
