"""train-service 接口层：契约、校验、个性化参数生命周期、候选模型导入。

这里不重算 FSRS —— 数值正确性在 test_fsrs_golden.py 里由黄金用例钉死；
本文件只验证"接口行为"，字段名一律按 docs/core/02 §5.1 的 FSRSInterval。
"""

from __future__ import annotations

import json

import httpx
import pytest

from app import main
from app.fsrs import FSRS6_DEFAULT_WEIGHTS
from app.store import STORE


def _valid_weights(w0: float | None = None) -> list[float]:
    """返回一组满足逐项 LOWER/UPPER 的 21 个权重（默认值，可改 w[0]）。"""
    weights = list(FSRS6_DEFAULT_WEIGHTS)
    if w0 is not None:
        weights[0] = w0
    return weights


def _with_weight(index: int, value: float) -> list[float]:
    weights = _valid_weights()
    weights[index] = value
    return weights


@pytest.fixture(autouse=True)
def _clean_store():
    STORE.reset()
    yield
    STORE.reset()


@pytest.fixture
async def client():
    transport = httpx.ASGITransport(app=main.app)
    async with httpx.AsyncClient(transport=transport, base_url="http://train") as c:
        yield c


async def _compute(client, **body) -> dict:
    r = await client.post("/train/fsrs/compute", json={"user_id": "u_7", **body})
    return {"status": r.status_code, "json": r.json()}


async def _raw_json(client, method: str, path: str, payload: dict):
    """httpx 的 json= 拒绝 NaN/Inf，这里用标准 json.dumps(allow_nan=True) 直发原文。"""
    r = await client.request(
        method,
        path,
        content=json.dumps(payload, allow_nan=True),
        headers={"Content-Type": "application/json"},
    )
    return r


async def test_healthz(client):
    r = await client.get("/healthz")
    assert r.status_code == 200
    body = r.json()
    assert body["code"] == 0
    assert body["data"]["service"] == "train-service"
    assert body["data"]["personalized_users"] == 0


async def test_compute_new_word_uses_w2(client):
    out = await _compute(client, rating="good")
    assert out["status"] == 200
    data = out["json"]["data"]
    # S0(good) = w[2] = 2.3065；I = round(S0) = 2
    assert data["new_stability"] == pytest.approx(2.3065, abs=1e-4)
    assert data["next_interval_days"] == 2
    # 新词首评没有"回忆概率"，必须显式是 null，不能硬编 1.0
    assert data["retrievability"] is None
    assert data["model_kind"] == "universal"


async def test_compute_review_returns_next_interval(client):
    out = await _compute(client, rating="good", elapsed_days=5, stability=5.0, difficulty=5.0)
    data = out["json"]["data"]
    # t == S 时 R 必须恰好是 0.9 —— 这是稳定度的定义，不是巧合
    assert data["retrievability"] == pytest.approx(0.9, abs=1e-6)
    assert data["new_stability"] == pytest.approx(17.3615, abs=1e-3)
    assert data["new_difficulty"] == pytest.approx(4.9902, abs=1e-3)
    assert data["next_interval_days"] == 17


async def test_compute_accepts_integer_rating_too(client):
    by_str = (await _compute(client, rating="easy", elapsed_days=5, stability=5.0, difficulty=5.0))["json"]
    by_int = (await _compute(client, rating=4, elapsed_days=5, stability=5.0, difficulty=5.0))["json"]
    assert by_str["data"]["new_stability"] == by_int["data"]["new_stability"]
    # easy 一定比 good 推得远
    assert by_str["data"]["next_interval_days"] > 17


async def test_compute_rejects_rating_out_of_range(client):
    out = await _compute(client, rating=5)
    assert out["status"] == 400
    assert out["json"]["code"] == 10001


async def test_compute_requires_elapsed_when_stability_given(client):
    out = await _compute(client, rating="good", stability=5.0)
    assert out["status"] == 400
    assert "elapsed_days" in out["json"]["message"]


async def test_curve_returns_four_ratings(client):
    r = await client.post(
        "/train/fsrs/curve",
        json={"user_id": "u_7", "rating": "good", "stability": 5.0, "difficulty": 5.0, "elapsed_days": 5},
    )
    assert r.status_code == 200
    by_rating = r.json()["data"]["by_rating"]
    assert set(by_rating) == {"1", "2", "3", "4"}
    # again 一定比 easy 推得近
    assert by_rating["1"]["next_interval_days"] < by_rating["4"]["next_interval_days"]


async def test_universal_params_endpoint(client):
    data = (await client.get("/train/fsrs/params")).json()["data"]
    assert data["algorithm"] == "FSRS-6"
    assert len(data["weights"]) == 21
    assert data["weights"][2] == pytest.approx(2.3065, abs=1e-6)


async def test_params_put_stores_candidate_without_activating(client):
    """评审 #3：入库 ≠ 启用。PUT 后是候选（is_active=false），compute 仍用通用权重。"""
    weights = _valid_weights(0.5)
    r = await client.put(
        "/train/params/u_7",
        json={"weights": weights, "review_count": 10, "word_count": 5, "span_days": 3},
    )
    assert r.status_code == 200
    data = r.json()["data"]
    assert data["model_kind"] == "universal"
    assert data["is_active"] is False

    got = (await client.get("/train/params/u_7")).json()["data"]
    assert got["model_kind"] == "universal"
    assert got["weights"][2] == pytest.approx(2.3065, abs=1e-6), "候选权重不生效"

    # 入库了 training_tasks（内存实现里也留痕，真库那版见 test_store_db）
    assert STORE._pending_tasks[7]["status"] == "pending"
    assert STORE._pending_tasks[7]["review_count"] == 10
    assert STORE.candidates == {}  # 候选模型表 ≠ 参数候选


async def test_switch_personalized_activates_then_universal_rolls_back(client):
    weights = _valid_weights(0.5)
    await client.put("/train/params/u_7", json={"weights": weights})

    r = await client.post("/train/fsrs/model/switch", json={"user_id": "u_7", "kind": "personalized"})
    assert r.status_code == 200
    assert r.json()["data"] == {"user_id": 7, "model_kind": "personalized", "is_active": True}

    got = (await client.get("/train/params/u_7")).json()["data"]
    assert got["model_kind"] == "personalized"
    assert got["weights"][0] == pytest.approx(0.5)

    out = await _compute(client, rating="again")
    assert out["json"]["data"]["model_kind"] == "personalized"
    # 权重全 0.5 时首评 S = w[rating-1] = 0.5，间隔取整为 1
    assert out["json"]["data"]["new_stability"] == pytest.approx(0.5)
    assert out["json"]["data"]["next_interval_days"] == 1

    r = await client.post("/train/fsrs/model/switch", json={"user_id": "u_7", "kind": "universal"})
    assert r.status_code == 200
    assert r.json()["data"]["is_active"] is False
    assert (await _compute(client, rating="again"))["json"]["data"]["model_kind"] == "universal"


async def test_switch_personalized_without_model_is_404(client):
    r = await client.post("/train/fsrs/model/switch", json={"user_id": "u_7", "kind": "personalized"})
    assert r.status_code == 404
    assert r.json()["code"] == 40001


async def test_param_write_can_be_disabled_by_env(client, monkeypatch):
    """评审 #3c：生产用环境变量锁死写入。"""
    monkeypatch.setenv("TRAIN_PARAM_WRITE_ENABLED", "false")
    for call in (
        client.put("/train/params/u_7", json={"weights": _valid_weights()}),
        client.post("/train/fsrs/model/switch", json={"user_id": "u_7", "kind": "personalized"}),
        client.delete("/train/params/u_7"),
    ):
        r = await call
        assert r.status_code == 403
        assert r.json()["code"] == 40005


async def test_params_put_requires_21_weights(client):
    r = await client.put("/train/params/u_7", json={"weights": [0.5] * 20})
    assert r.status_code == 400
    assert r.json()["code"] == 10001


async def test_params_delete_twice_second_is_404(client):
    await client.put("/train/params/u_7", json={"weights": _valid_weights()})
    assert (await client.delete("/train/params/u_7")).status_code == 200
    r = await client.delete("/train/params/u_7")
    assert r.status_code == 404
    assert r.json()["code"] == 40001
    # 删掉后回到通用模型
    assert (await client.get("/train/params/u_7")).json()["data"]["model_kind"] == "universal"


async def test_model_import_stores_candidate_but_does_not_activate(client):
    model = {
        "user_id": "u_7",
        "algorithm": "FSRS-6",
        "weights": _valid_weights(0.5),
        "holdout_rmse": 0.21,
        "baseline_rmse": 0.25,
        "review_count": 431,
        "word_count": 96,
        "span_days": 15,
        "git_sha": "9a0f81f",
    }
    r = await client.post("/train/internal/models/import", json=model)
    assert r.status_code == 200
    data = r.json()["data"]
    assert data["is_active"] is False
    assert data["switchable"] is True
    # 入库不等于启用：用户仍然是通用模型
    assert STORE.kind_of(7) == "universal"
    assert len(STORE.candidates) == 1


async def test_model_import_worse_than_baseline_is_not_switchable(client):
    model = {
        "user_id": "u_7",
        "weights": _valid_weights(),
        "holdout_rmse": 0.30,
        "baseline_rmse": 0.25,
        "review_count": 100,
        "word_count": 40,
        "span_days": 10,
    }
    r = await client.post("/train/internal/models/import", json=model)
    assert r.status_code == 200
    assert r.json()["data"]["switchable"] is False


async def test_model_import_registers_inactive_user_param_and_switch_activates(client):
    """评审 #5：内存模式导入也要登记未启用 UserParam；显式 switch 后才个性化。"""
    model = {
        "user_id": "u_7",
        "weights": _valid_weights(0.5),
        "holdout_rmse": 0.21,
        "baseline_rmse": 0.25,
        "review_count": 431,
        "word_count": 96,
        "span_days": 15,
    }
    r = await client.post("/train/internal/models/import", json=model)
    assert r.status_code == 200
    assert r.json()["data"]["is_active"] is False

    # 候选登记与日志仍在（STORE.import_candidate），同时有了未启用的 UserParam
    assert len(STORE.candidates) == 1
    assert STORE.kind_of(7) == "universal"
    row = STORE._by_user[7]
    assert row.active is False
    assert row.weights[0] == pytest.approx(0.5)
    task = STORE._pending_tasks[7]
    assert task["status"] == "pending"
    assert (task["review_count"], task["word_count"], task["span_days"]) == (431, 96, 15)
    # 未 switch 前 compute 仍用通用参数
    out = await _compute(client, rating="again")
    assert out["json"]["data"]["model_kind"] == "universal"

    r = await client.post("/train/fsrs/model/switch", json={"user_id": "u_7", "kind": "personalized"})
    assert r.status_code == 200
    assert r.json()["data"] == {"user_id": 7, "model_kind": "personalized", "is_active": True}
    assert STORE.kind_of(7) == "personalized"
    out = await _compute(client, rating="again")
    assert out["json"]["data"]["model_kind"] == "personalized"
    assert out["json"]["data"]["new_stability"] == pytest.approx(0.5)


@pytest.mark.parametrize(
    ("weights", "fragment"),
    [
        pytest.param(_with_weight(4, 0.999), "weights[4]", id="below-lower"),
        pytest.param(_with_weight(4, 10.001), "weights[4]", id="above-upper"),
        pytest.param(_with_weight(7, 0.751), "weights[7]", id="above-upper-w7"),
        pytest.param(_with_weight(0, float("nan")), "weights[0]", id="nan"),
        pytest.param(_with_weight(0, float("inf")), "weights[0]", id="posinf"),
        pytest.param(_with_weight(0, float("-inf")), "weights[0]", id="neginf"),
        pytest.param([0.0] * 21, "weights[0]", id="all-zero"),
    ],
)
async def test_weight_guard_rejects_invalid_weights_for_put_and_import(client, weights, fragment):
    """评审 #6：PUT 与 import 共用逐项 LOWER/UPPER 护栏，非法权重 400/10001 且不落任何状态。"""
    r = await _raw_json(client, "PUT", "/train/params/u_7", {"weights": weights})
    assert r.status_code == 400
    body = r.json()
    assert body["code"] == 10001
    assert fragment in body["message"]
    assert STORE.kind_of(7) == "universal"

    model = {
        "user_id": "u_7",
        "weights": weights,
        "holdout_rmse": 0.21,
        "baseline_rmse": 0.25,
        "review_count": 100,
        "word_count": 40,
        "span_days": 10,
    }
    r = await _raw_json(client, "POST", "/train/internal/models/import", model)
    assert r.status_code == 400
    body = r.json()
    assert body["code"] == 10001
    assert fragment in body["message"]
    # 非法输入既不留候选、也不登记用户参数
    assert STORE.candidates == {}
    assert STORE._by_user == {}
    assert STORE.kind_of(7) == "universal"


@pytest.mark.parametrize(
    ("weights", "fragment"),
    [
        pytest.param(_with_weight(4, 1.0), "weights[4]", id="lower-inclusive"),
        pytest.param(_with_weight(4, 10.0), "weights[4]", id="upper-inclusive"),
        pytest.param(_with_weight(18, 0.0), "weights[18]", id="zero-lower-inclusive"),
    ],
)
async def test_weight_guard_accepts_inclusive_bounds(client, weights, fragment):
    r = await client.put("/train/params/u_7", json={"weights": weights})
    assert r.status_code == 200, r.text
    # PUT 只写候选（未启用），候选权重已登记
    assert list(STORE._by_user[7].weights) == pytest.approx(weights)

    model = {
        "user_id": "u_8",
        "weights": weights,
        "holdout_rmse": 0.21,
        "baseline_rmse": 0.25,
        "review_count": 100,
        "word_count": 40,
        "span_days": 10,
    }
    r = await client.post("/train/internal/models/import", json=model)
    assert r.status_code == 200, r.text
    assert STORE.kind_of(8) == "universal"


BATCH = "/train/fsrs/compute-batch"


async def test_compute_batch_matches_single_results_in_request_order(client):
    items = [
        {"item_id": "op-new-easy", "word_id": "w_1", "rating": "easy"},
        {
            "item_id": "op-review-good",
            "word_id": "w_2",
            "rating": "good",
            "hint_level": "none",
            "stability": 5.0,
            "difficulty": 5.0,
            "elapsed_days": 5,
            "reviewed_at": "2026-12-19T00:00:00Z",
        },
        {
            "item_id": "op-review-again",
            "word_id": 12,
            "rating": "again",
            "stability": 2.5,
            "difficulty": 7.0,
            "elapsed_days": 0,
        },
        {
            "item_id": "op-review-hard",
            "word_id": "w_4",
            "rating": "hard",
            "stability": 10.0,
            "difficulty": 5.0,
            "elapsed_days": 20,
        },
    ]
    r = await client.post(BATCH, json={"user_id": "u_7", "items": items})
    assert r.status_code == 200, r.text
    data = r.json()["data"]
    assert data["model_kind"] == "universal"
    assert data["params_version"] == "v1"
    results = data["results"]
    assert [x["item_id"] for x in results] == [x["item_id"] for x in items]
    assert len(results) == len(items)

    # 空状态这一条走首评 easy 的既有一致性：S0/D0 取黄金值，且没有 retrievability。
    assert results[0]["new_stability"] == pytest.approx(8.2956, abs=1e-4)
    assert results[0]["new_difficulty"] == pytest.approx(1.0, abs=1e-4)
    assert results[0]["retrievability"] is None
    assert results[1]["retrievability"] == pytest.approx(0.9, abs=1e-6)

    for item, result in zip(items, results):
        single_body = {k: v for k, v in item.items() if k != "item_id"}
        single = await _compute(client, **single_body)
        assert single["status"] == 200, single
        sdata = single["json"]["data"]
        assert result["next_interval_days"] == sdata["next_interval_days"]
        assert result["new_stability"] == sdata["new_stability"]
        assert result["new_difficulty"] == sdata["new_difficulty"]
        if sdata["retrievability"] is None:
            assert result["retrievability"] is None
        else:
            assert result["retrievability"] == sdata["retrievability"]
        assert data["model_kind"] == sdata["model_kind"]
        assert data["params_version"] == sdata["params_version"]


async def test_compute_batch_loads_params_and_metadata_once(client, monkeypatch):
    STORE.put(7, _valid_weights(0.5))
    STORE.switch(7, "personalized")
    calls = {"get": 0, "kind_of": 0, "version_of": 0}
    for name in calls:
        original = getattr(main.store, name)

        async def counted(*args, _name=name, _original=original, **kwargs):
            calls[_name] += 1
            return await _original(*args, **kwargs)

        monkeypatch.setattr(main.store, name, counted)

    r = await client.post(
        BATCH,
        json={
            "user_id": "u_7",
            "items": [
                {"item_id": "op-1", "rating": "again"},
                {"item_id": "op-2", "rating": "again"},
                {"item_id": "op-3", "rating": "again"},
            ],
        },
    )
    assert r.status_code == 200, r.text
    data = r.json()["data"]
    assert calls == {"get": 1, "kind_of": 1, "version_of": 1}
    assert data["model_kind"] == "personalized"
    assert data["params_version"] == "v1"
    assert [x["new_stability"] for x in data["results"]] == pytest.approx([0.5, 0.5, 0.5])


@pytest.mark.parametrize(
    "items",
    [
        pytest.param([], id="empty"),
        pytest.param([{"item_id": f"op-{i}", "rating": "good"} for i in range(51)], id="over-50"),
        pytest.param(
            [{"item_id": "dup", "rating": "good"}, {"item_id": "dup", "rating": "again"}],
            id="duplicate-item-id",
        ),
        pytest.param([{"item_id": "   ", "rating": "good"}], id="blank-item-id"),
        pytest.param([{"item_id": "op-1", "rating": "5"}], id="unknown-rating"),
        pytest.param([{"item_id": "op-1", "rating": "good", "hint_level": "l4"}], id="bad-hint"),
        pytest.param(
            [
                {"item_id": "op-valid-first", "rating": "good"},
                {"item_id": "op-bad-second", "rating": "good", "stability": 5.0},
            ],
            id="stability-without-elapsed-in-second-item",
        ),
        pytest.param(
            [{"item_id": "op-1", "rating": "good", "choice": "instant"}],
            id="extra-choice-field",
        ),
        pytest.param([{"rating": "good"}], id="missing-item-id"),
        pytest.param([{"item_id": "op-1"}], id="missing-rating"),
    ],
)
async def test_compute_batch_rejects_bad_input_as_a_whole(client, items):
    r = await client.post(BATCH, json={"user_id": "u_7", "items": items})
    assert r.status_code == 400, r.text
    body = r.json()
    assert body["code"] == 10001
    assert body["data"] is None
    assert "results" not in body


async def test_compute_batch_rejects_non_finite_numbers(client):
    payload = {
        "user_id": "u_7",
        "items": [
            {"item_id": "op-ok", "rating": "good"},
            {"item_id": "op-nan", "rating": "good", "stability": float("nan"), "elapsed_days": 1},
        ],
    }
    r = await _raw_json(client, "POST", BATCH, payload)
    assert r.status_code == 400
    assert r.json()["code"] == 10001


async def test_compute_batch_fsrs_error_rejects_last_item_without_partial_results(client, monkeypatch):
    original = main.fsrs.compute
    calls = {"n": 0}

    def fail_on_second(*args, **kwargs):
        calls["n"] += 1
        if calls["n"] == 2:
            raise main.fsrs.FSRSInputError("第二条非法")
        return original(*args, **kwargs)

    monkeypatch.setattr(main.fsrs, "compute", fail_on_second)
    r = await client.post(
        BATCH,
        json={
            "user_id": "u_7",
            "items": [
                {"item_id": "op-ok", "rating": "good"},
                {"item_id": "op-bad", "rating": "good", "stability": 5.0, "difficulty": 5.0, "elapsed_days": 1},
            ],
        },
    )
    assert r.status_code == 400, r.text
    assert r.json()["code"] == 10001
    assert "results" not in r.json()
    # compute-batch 只读：既有的参数/候选状态没有因调用而改变。
    assert STORE.count() == 0
    assert STORE.candidates == {}
    assert STORE._by_user == {}


async def test_compute_batch_parameter_load_failure_is_internal_error(client, monkeypatch):
    async def missing(user_id):
        raise RuntimeError("参数数据不存在")

    called = {"compute": 0}

    def spy(*args, **kwargs):
        called["compute"] += 1
        return main.fsrs.compute(*args, **kwargs)

    monkeypatch.setattr(main.store, "get", missing)
    monkeypatch.setattr(main.fsrs, "compute", spy)
    transport = httpx.ASGITransport(app=main.app, raise_app_exceptions=False)
    async with httpx.AsyncClient(transport=transport, base_url="http://train") as raw_client:
        r = await raw_client.post(
            BATCH,
            json={"user_id": "u_7", "items": [{"item_id": "op-1", "rating": "good"}]},
        )
    assert r.status_code == 500
    assert r.json()["code"] == 90001
    assert called["compute"] == 0

async def test_compute_batch_unavailable_params_snapshot_fails_closed(client, monkeypatch):
    async def unavailable(user_id):
        raise main.ParamsUnavailableError("FSRS 通用参数不存在")

    called = {"compute": 0}

    def spy(*args, **kwargs):
        called["compute"] += 1
        return main.fsrs.compute(*args, **kwargs)

    monkeypatch.setattr(main.store, "snapshot", unavailable)
    monkeypatch.setattr(main.fsrs, "compute", spy)
    r = await client.post(
        BATCH,
        json={"user_id": "u_7", "items": [{"item_id": "op-1", "rating": "good"}]},
    )
    assert r.status_code == 500, r.text
    assert r.json()["code"] == 90001
    assert r.json()["message"] == "FSRS 参数不可用"
    assert called["compute"] == 0
