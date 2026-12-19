"""compute-batch 的参数快照：缺失或损坏时必须失败关闭，不能回退默认权重。"""

from __future__ import annotations

import json

import pytest

from app import db as dbm
from app.fsrs import FSRS6_DEFAULT_WEIGHTS
from app.store import DbParamStore, ParamsUnavailableError


def _param_set(weights: list[float] | None = None) -> dict:
    return {
        "algorithm": "FSRS-6",
        "weights": list(weights if weights is not None else FSRS6_DEFAULT_WEIGHTS),
        "desired_retention": 0.9,
        "maximum_interval": 36500,
    }


def _patched_fetch(monkeypatch, rows):
    calls: list[str] = []

    async def fake_fetch_one(sql: str, *args):
        calls.append(sql)
        return rows[len(calls) - 1]

    monkeypatch.setattr(dbm, "fetch_one", fake_fetch_one)
    return calls


async def test_db_snapshot_reads_consistent_valid_universal_once(monkeypatch):
    calls = _patched_fetch(monkeypatch, [
        None,
        {"param_set": json.dumps(_param_set()), "version": 7},
    ])
    params, kind, version = await DbParamStore().snapshot(9)
    assert kind == "universal"
    assert version == "v7"
    assert params.weights == pytest.approx(FSRS6_DEFAULT_WEIGHTS)
    assert len(calls) == 2  # active row + one universal row; no second metadata read


async def test_db_snapshot_personalized_uses_only_the_active_row(monkeypatch):
    weights = list(FSRS6_DEFAULT_WEIGHTS)
    weights[0] = 0.3
    calls = _patched_fetch(monkeypatch, [
        {"weights": json.dumps(weights), "is_active": True},
    ])
    params, kind, version = await DbParamStore().snapshot(42)
    assert kind == "personalized"
    assert version == "u42"
    assert params.weights[0] == pytest.approx(0.3)
    assert len(calls) == 1  # metadata came from the same row, not extra reads


async def test_db_snapshot_missing_universal_is_unavailable(monkeypatch):
    calls = _patched_fetch(monkeypatch, [None, None])
    with pytest.raises(ParamsUnavailableError, match="不存在"):
        await DbParamStore().snapshot(9)
    assert len(calls) == 2


async def test_db_snapshot_corrupt_universal_does_not_fall_back(monkeypatch):
    calls = _patched_fetch(monkeypatch, [
        None,
        {"param_set": {"weights": []}, "version": 1},
    ])
    with pytest.raises(ParamsUnavailableError, match="非法"):
        await DbParamStore().snapshot(9)
    assert len(calls) == 2


async def test_db_snapshot_corrupt_personalized_does_not_fall_back(monkeypatch):
    calls = _patched_fetch(monkeypatch, [{"weights": "[]", "is_active": True}])
    with pytest.raises(ParamsUnavailableError, match="个性化"):
        await DbParamStore().snapshot(9)
    assert len(calls) == 1
