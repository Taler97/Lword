from datetime import datetime, timedelta, timezone
from itertools import count

import pytest
from fastapi.testclient import TestClient

from app.errors import ApiError
from app.main import create_app
from app.srs import StateItem, StudyAttempt

NOW = datetime(2026, 12, 16, 12, 20, 0, 120000, tzinfo=timezone.utc)
_OPERATION_SEQ = count(1)


def att(word_id, at, stage, rating):
    number = next(_OPERATION_SEQ)
    return StudyAttempt(
        word_id=word_id,
        stage=stage,
        rating=rating,
        operation_id=f"00000000-0000-4000-8000-{number:012d}",
        created_at=at,
    )


def standard_attempts():
    items = [
        att("w_00000004", datetime(2026, 12, 14, 2, 0, tzinfo=timezone.utc), "first_recall", "again"),
        att("w_00000004", datetime(2026, 12, 14, 3, 0, tzinfo=timezone.utc), "review", "good"),
        att("w_00000005", datetime(2026, 12, 14, 4, 0, tzinfo=timezone.utc), "learn", None),
        att("w_00000003", datetime(2026, 12, 15, 2, 0, tzinfo=timezone.utc), "first_recall", "hard"),
        att("w_00000003", datetime(2026, 12, 15, 3, 0, tzinfo=timezone.utc), "review", "again"),
        att("w_00000001", datetime(2026, 12, 15, 16, 30, tzinfo=timezone.utc), "learn", None),
        att("w_00000002", datetime(2026, 12, 16, 1, 0, tzinfo=timezone.utc), "first_recall", "again"),
        att("w_00000001", datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc), "first_recall", "good"),
        att("w_00000002", datetime(2026, 12, 16, 2, 1, tzinfo=timezone.utc), "review", "again"),
        att("w_00000002", datetime(2026, 12, 16, 2, 2, tzinfo=timezone.utc), "review", "good"),
    ]
    return sorted(items, key=lambda item: item.created_at)


STANDARD_STATES = {
    "w_00000001": StateItem("w_00000001", "mastered", "review"),
    "w_00000002": StateItem("w_00000002", "familiar", "review"),
    "w_00000003": StateItem("w_00000003", None, "learning"),
    "w_00000004": StateItem("w_00000004", "mystery", "review"),
}


class FakeVerifier:
    async def verify(self, token):
        if token == "user":
            return 42
        if token == "expired":
            raise ApiError(401, 20002, "token 已过期")
        if token == "service":
            raise ApiError(403, 30001, "user token required")
        raise ApiError(401, 20001, "access token 无效")


class FakeSrs:
    def __init__(self, attempts=None, states=None, error=None):
        self.attempts = list(attempts or [])
        self.states = states or {}
        self.error = error
        self.export_calls = []
        self.state_calls = []

    async def export_study_attempts(self, user_id, until):
        self.export_calls.append((user_id, until))
        if self.error is not None:
            raise self.error
        return list(self.attempts)

    async def get_states(self, user_id, word_ids):
        self.state_calls.append((user_id, list(word_ids)))
        if self.error is not None:
            raise self.error
        return [self.states[word_id] for word_id in word_ids if word_id in self.states]


class DbPing:
    def __init__(self, error=None):
        self.error = error
        self.calls = 0

    async def __call__(self):
        self.calls += 1
        if self.error is not None:
            raise self.error


def app_for(settings, *, srs=None, db=None, now=NOW):
    return create_app(
        settings,
        verifier=FakeVerifier(),
        srs_client=srs or FakeSrs(),
        db_ping=db or DbPing(),
        now=lambda: now,
    )


def auth(token="user"):
    return {"Authorization": f"Bearer {token}"}


def test_health_and_ready_are_public_and_readiness_pings_the_owned_database(settings) -> None:
    db = DbPing()
    with TestClient(app_for(settings, db=db)) as client:
        response = client.get("/healthz")
        assert response.status_code == 200
        assert response.json() == {
            "code": 0,
            "message": "ok",
            "data": {"service": "stats-service", "status": "ok"},
        }
        response = client.get("/readyz")
        assert response.status_code == 200
        assert response.json() == {"code": 0, "message": "ok", "data": {"status": "ready", "db": "up"}}
    assert db.calls == 1


def test_readiness_database_failure_is_503_90002(settings) -> None:
    db = DbPing(error=RuntimeError("connection refused"))
    with TestClient(app_for(settings, db=db)) as client:
        response = client.get("/readyz")
    assert response.status_code == 503
    assert response.json()["code"] == 90002
    assert response.json()["data"] is None


def test_auth_errors_and_service_tokens_are_rejected(settings) -> None:
    with TestClient(app_for(settings)) as client:
        for path in ("/stats/today", "/stats/learning/curve"):
            missing = client.get(path)
            assert missing.status_code == 401
            assert missing.json()["code"] == 20001
            assert missing.json()["data"] is None
            unknown = client.get(path, headers=auth("bogus"))
            assert unknown.status_code == 401 and unknown.json()["code"] == 20001
            expired = client.get(path, headers=auth("expired"))
            assert expired.status_code == 401 and expired.json()["code"] == 20002
            service = client.get(path, headers=auth("service"))
            assert service.status_code == 403 and service.json()["code"] == 30001
            assert service.json()["data"] is None


def test_openapi_exposes_only_p0_routes_and_reserved_paths_are_404(settings) -> None:
    app = app_for(settings)
    assert set(app.openapi()["paths"]) == {
        "/healthz",
        "/readyz",
        "/stats/today",
        "/stats/learning/curve",
    }
    with TestClient(app) as client:
        for path in ("/stats/review/forecast", "/stats/reading", "/stats/model/effect", "/stats/unknown"):
            response = client.get(path, headers=auth())
            assert response.status_code == 404
            assert response.json() == {"code": 40401, "message": "route not found", "data": None}


def test_today_exact_response_contract_metrics_and_usage_of_fixed_snapshot(settings) -> None:
    srs = FakeSrs(standard_attempts(), STANDARD_STATES)
    db = DbPing()
    with TestClient(app_for(settings, srs=srs, db=db)) as client:
        response = client.get("/stats/today", headers=auth())
        second = client.get("/stats/today", headers=auth())
    assert response.status_code == 200
    body = response.json()
    assert body["code"] == 0 and body["message"] == "ok"
    data = body["data"]
    assert data == {
        "date": "2026-12-16",
        "timezone": "Asia/Shanghai",
        "new_learned": 2,
        "reviewed_count": 2,
        "correct_rate": 0.5,
        "streak_days": 3,
        "mastered_count": 1,
        "computed_at": "2026-12-16T12:20:00.120Z",
    }
    assert set(data) == {
        "date", "timezone", "new_learned", "reviewed_count", "correct_rate",
        "streak_days", "mastered_count", "computed_at",
    }
    assert second.json() == body
    assert db.calls == 0
    assert srs.export_calls == [(42, NOW), (42, NOW)]
    expected_words = ["w_00000001", "w_00000002", "w_00000003", "w_00000004"]
    assert srs.state_calls == [(42, expected_words), (42, expected_words)]


def test_today_quick_known_only_marks_streak_without_new_or_review_metrics(settings) -> None:
    srs = FakeSrs(
        [att("w_00000009", datetime(2026, 12, 16, 1, 0, tzinfo=timezone.utc), "quick_known", None)],
        {},
    )
    with TestClient(app_for(settings, srs=srs)) as client:
        response = client.get("/stats/today", headers=auth())
    assert response.status_code == 200
    assert response.json() == {
        "code": 0,
        "message": "ok",
        "data": {
            "date": "2026-12-16",
            "timezone": "Asia/Shanghai",
            "new_learned": 0,
            "reviewed_count": 0,
            "correct_rate": None,
            "streak_days": 1,
            "mastered_count": 0,
            "computed_at": "2026-12-16T12:20:00.120Z",
        },
    }
    assert srs.state_calls == []


def test_curve_exact_contract_three_days_and_mastery_all_history(settings) -> None:
    srs = FakeSrs(standard_attempts(), STANDARD_STATES)
    db = DbPing()
    with TestClient(app_for(settings, srs=srs, db=db)) as client:
        response = client.get("/stats/learning/curve?days=3", headers=auth())
    assert response.status_code == 200
    data = response.json()["data"]
    assert set(data) == {"from", "to", "timezone", "points", "mastery_distribution", "computed_at"}
    assert data["from"] == "2026-12-14"
    assert data["to"] == "2026-12-16"
    assert data["timezone"] == "Asia/Shanghai"
    assert data["computed_at"] == "2026-12-16T12:20:00.120Z"
    assert data["points"] == [
        {"date": "2026-12-14", "new_learned": 1, "reviewed_count": 1, "correct_rate": 1.0},
        {"date": "2026-12-15", "new_learned": 1, "reviewed_count": 1, "correct_rate": 0.0},
        {"date": "2026-12-16", "new_learned": 2, "reviewed_count": 2, "correct_rate": 0.5},
    ]
    assert data["mastery_distribution"] == {
        "learning": 0,
        "familiar": 1,
        "mastered": 1,
        "unknown": 2,
        "total": 4,
    }
    assert set(data["points"][0]) == {"date", "new_learned", "reviewed_count", "correct_rate"}
    assert db.calls == 0


def test_curve_default_is_30_contiguous_zero_filled_days_and_skips_states_for_empty_history(settings) -> None:
    srs = FakeSrs([], {})
    with TestClient(app_for(settings, srs=srs)) as client:
        response = client.get("/stats/learning/curve", headers=auth())
    assert response.status_code == 200
    data = response.json()["data"]
    assert len(data["points"]) == 30
    assert data["from"] == "2026-11-17"
    assert data["to"] == "2026-12-16"
    assert [point["date"] for point in data["points"]] == [
        (datetime.fromisoformat(data["from"]) + timedelta(days=index)).date().isoformat()
        for index in range(30)
    ]
    assert all(
        point["new_learned"] == 0 and point["reviewed_count"] == 0 and point["correct_rate"] is None
        for point in data["points"]
    )
    assert data["mastery_distribution"] == {
        "learning": 0, "familiar": 0, "mastered": 0, "unknown": 0, "total": 0
    }
    assert srs.state_calls == []
    assert len(srs.export_calls) == 1


@pytest.mark.parametrize("days", [1, 365])
def test_curve_allowed_day_bounds(settings, days) -> None:
    with TestClient(app_for(settings)) as client:
        response = client.get(f"/stats/learning/curve?days={days}", headers=auth())
    assert response.status_code == 200
    data = response.json()["data"]
    assert len(data["points"]) == days
    if days == 1:
        assert data["from"] == data["to"] == "2026-12-16"


@pytest.mark.parametrize(
    "path",
    [
        "/stats/today?date=2026-12-16",
        "/stats/today?days=1",
        "/stats/today?unknown=1",
        "/stats/learning/curve?days=0",
        "/stats/learning/curve?days=-1",
        "/stats/learning/curve?days=366",
        "/stats/learning/curve?days=abc",
        "/stats/learning/curve?days=1.5",
        "/stats/learning/curve?days=",
        "/stats/learning/curve?days=%2B1",
        "/stats/learning/curve?days=1&days=2",
        "/stats/learning/curve?days=1&foo=bar",
        "/stats/learning/curve?date=2026-12-16",
        "/stats/learning/curve?days=999999999999999999999999",
        "/stats/learning/curve?days=" + "9" * 5000,
    ],
)
def test_invalid_or_extra_query_is_400_10001_without_upstream_calls(settings, path) -> None:
    srs = FakeSrs()
    with TestClient(app_for(settings, srs=srs)) as client:
        response = client.get(path, headers=auth())
    assert response.status_code == 400
    assert response.json()["code"] == 10001
    assert response.json()["data"] is None
    assert srs.export_calls == []


def test_timezone_header_changes_local_date_and_invalid_header_falls_back(settings) -> None:
    earlier = datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc)
    with TestClient(app_for(settings, now=earlier)) as client:
        response = client.get("/stats/today", headers={**auth(), "X-User-TZ": "America/New_York"})
        assert response.status_code == 200
        data = response.json()["data"]
        assert data["date"] == "2026-12-15"
        assert data["timezone"] == "America/New_York"
        fallback = client.get("/stats/today", headers={**auth(), "X-User-TZ": "Not/AZone"})
        assert fallback.status_code == 200
        assert fallback.json()["data"]["date"] == "2026-12-16"
        assert fallback.json()["data"]["timezone"] == "Asia/Shanghai"
        missing = client.get("/stats/today", headers=auth())
        assert missing.json()["data"]["timezone"] == "Asia/Shanghai"


def test_upstream_failure_is_propagated_as_502_90003_not_silent_zero(settings) -> None:
    error = ApiError(502, 90003, "srs-service 暂不可用")
    srs = FakeSrs(error=error)
    with TestClient(app_for(settings, srs=srs)) as client:
        for path in ("/stats/today", "/stats/learning/curve?days=2"):
            response = client.get(path, headers=auth())
            assert response.status_code == 502
            assert response.json()["code"] == 90003
            assert response.json()["data"] is None

def test_pending_and_skipped_history_without_a_current_state_keeps_stats_200(settings) -> None:
    attempts = [
        att("w_00000011", datetime(2026, 12, 16, 2, 0, tzinfo=timezone.utc), "first_recall", "good"),
        att("w_00000012", datetime(2026, 12, 16, 3, 0, tzinfo=timezone.utc), "review", "easy"),
        att("w_00000013", datetime(2026, 12, 16, 4, 0, tzinfo=timezone.utc), "review", "good"),
    ]
    # w_11 is a pending first recall (no user_words yet); w_12 was later marked 秒了
    # and its FSRS state was cleared. states/batch omits both. Only w_13 still has one.
    states = {"w_00000013": StateItem("w_00000013", "learning", "learning")}
    srs = FakeSrs(attempts, states)
    with TestClient(app_for(settings, srs=srs)) as client:
        today = client.get("/stats/today", headers=auth())
        curve = client.get("/stats/learning/curve?days=2", headers=auth())
    assert today.status_code == 200
    data = today.json()["data"]
    assert data["new_learned"] == 1
    assert data["reviewed_count"] == 2
    assert data["correct_rate"] == 1.0
    assert data["mastered_count"] == 0
    assert curve.status_code == 200
    assert curve.json()["data"]["mastery_distribution"] == {
        "learning": 1,
        "familiar": 0,
        "mastered": 0,
        "unknown": 0,
        "total": 1,
    }
    assert srs.state_calls and srs.state_calls[0][1] == ["w_00000011", "w_00000012", "w_00000013"]
