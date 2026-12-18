"""DbParamStore 真库用例（`TRAIN_TEST_DATABASE_URL` 指向 svc_train 才跑）。

前提：目标库已执行 `db/baseline/04-svc_train.sql` 与 `seeds/01_fsrs_params_universal.sql`。
"""

from __future__ import annotations

import json
import os
import uuid
from datetime import datetime, timedelta, timezone

import pytest

TEST_DSN = os.environ.get("TRAIN_TEST_DATABASE_URL", "")

pytestmark = pytest.mark.skipif(not TEST_DSN, reason="未设置 TRAIN_TEST_DATABASE_URL，跳过真实库用例")


@pytest.fixture()
async def dbstore():
    from app import db as dbm
    from app.store import DbParamStore

    os.environ["TRAIN_DATABASE_URL"] = TEST_DSN
    await dbm.close_pool()
    pool = await dbm.init_pool(TEST_DSN)
    assert pool is not None, "连不上 TRAIN_TEST_DATABASE_URL"
    yield DbParamStore()
    await dbm.close_pool()
    os.environ.pop("TRAIN_DATABASE_URL", None)


@pytest.fixture()
def uid() -> int:
    return int(uuid.uuid4().int % 10**9)


async def test_universal_from_db(dbstore):
    """冷启动用户读的是 fsrs_params_universal 里灌进去的 v1，不是代码里的常量。"""
    params = await dbstore.get(1)
    assert len(params.weights) == 21
    assert params.weights[0] == pytest.approx(0.212)
    assert await dbstore.kind_of(1) == "universal"
    assert (await dbstore.version_of(1)).startswith("v")


async def test_put_persists_candidate_and_switch_activates(dbstore, uid):
    from app import db as dbm
    from app.fsrs import FSRS6_DEFAULT_WEIGHTS
    from app.store import DbParamStore

    custom = list(FSRS6_DEFAULT_WEIGHTS)
    custom[0] = 0.3
    try:
        await dbstore.put(uid, tuple(custom), review_count=12, word_count=6, span_days=4)
        # 入库 ≠ 启用：候选不生效，compute 仍走通用参数
        assert await dbstore.kind_of(uid) == "universal"
        assert (await DbParamStore().get(uid)).weights[0] == pytest.approx(0.212)

        # 同一事务里写了 training_tasks pending
        task = await dbm.fetch_one(
            "SELECT status, review_count, word_count, span_days FROM training_tasks WHERE user_id = $1",
            uid,
        )
        assert task["status"] == "pending"
        assert (task["review_count"], task["word_count"], task["span_days"]) == (12, 6, 4)

        # 切换启用后才个性化
        assert await dbstore.switch(uid, "personalized") is True
        assert await dbstore.kind_of(uid) == "personalized"
        assert (await DbParamStore().get(uid)).weights[0] == pytest.approx(0.3)
        assert await dbstore.version_of(uid) == f"u{uid}"

        # 回退通用，再删也不会两次成功
        assert await dbstore.switch(uid, "universal") is False
        assert await dbstore.kind_of(uid) == "universal"
        assert await dbstore.delete(uid) is True
        assert await dbstore.delete(uid) is False
    finally:
        await dbm.execute("DELETE FROM training_tasks WHERE user_id = $1", uid)
        await dbm.execute("DELETE FROM user_fsrs_models WHERE user_id = $1", uid)


async def test_switch_personalized_without_row_returns_none(dbstore, uid):
    assert await dbstore.switch(uid, "personalized") is None


async def test_put_rejects_wrong_weight_count(dbstore, uid):
    from app.fsrs import FSRSInputError

    with pytest.raises((FSRSInputError, ValueError, TypeError)):
        await dbstore.put(uid, (0.1,) * 20)


async def test_import_candidate_persists_inactive_model_and_pending_task(dbstore, uid):
    """评审 #5：离线导入在一个事务里写未启用模型行 + pending 任务；重启后仍在，switch 后启用。"""
    from app import db as dbm
    from app.fsrs import FSRS6_DEFAULT_WEIGHTS
    from app.store import DbParamStore

    custom = list(FSRS6_DEFAULT_WEIGHTS)
    custom[0] = 0.5
    requested = datetime(2026, 12, 16, 10, 14, tzinfo=timezone(timedelta(hours=8)))
    try:
        await dbstore.import_candidate(
            model_id="m-test",
            user_id=uid,
            weights=tuple(custom),
            holdout_rmse=0.21,
            baseline_rmse=0.25,
            review_count=431,
            word_count=96,
            span_days=15,
            trained_at=requested,
        )
        # 入库 ≠ 启用：新 store 实例（模拟重启）读到的仍是通用参数
        assert await dbstore.kind_of(uid) == "universal"
        fresh = DbParamStore()
        assert await fresh.kind_of(uid) == "universal"

        row = await dbm.fetch_one(
            "SELECT weights, is_active, trained_at FROM user_fsrs_models WHERE user_id = $1", uid
        )
        assert row is not None
        assert row["is_active"] is False
        weights = row["weights"]
        if isinstance(weights, str):
            weights = json.loads(weights)
        assert [float(w) for w in weights][0] == pytest.approx(0.5)
        # +08:00 的请求值按 UTC 落库（列是 timestamp without time zone）
        assert row["trained_at"] == datetime(2026, 12, 16, 2, 14)

        task = await dbm.fetch_one(
            "SELECT status, review_count, word_count, span_days, holdout_rmse, baseline_rmse"
            " FROM training_tasks WHERE user_id = $1 ORDER BY id DESC LIMIT 1",
            uid,
        )
        assert task is not None
        assert task["status"] == "pending"
        assert (task["review_count"], task["word_count"], task["span_days"]) == (431, 96, 15)
        assert task["holdout_rmse"] == pytest.approx(0.21)
        assert task["baseline_rmse"] == pytest.approx(0.25)

        # 显式 switch 才启用；新 store 实例也能看到同一份权重
        assert await fresh.switch(uid, "personalized") is True
        assert await fresh.kind_of(uid) == "personalized"
        assert (await fresh.get(uid)).weights[0] == pytest.approx(0.5)
    finally:
        await dbm.execute("DELETE FROM training_tasks WHERE user_id = $1", uid)
        await dbm.execute("DELETE FROM user_fsrs_models WHERE user_id = $1", uid)


async def test_import_candidate_defaults_trained_at_and_upsert_resets_active(dbstore, uid):
    """缺省 trained_at=now()；已启用用户重新导入要回到未启用并再留一条 pending 记录。"""
    from app import db as dbm
    from app.fsrs import FSRS6_DEFAULT_WEIGHTS

    try:
        before = datetime.now(timezone.utc).replace(tzinfo=None)
        await dbstore.import_candidate(
            model_id="m-default-now",
            user_id=uid,
            weights=tuple(FSRS6_DEFAULT_WEIGHTS),
            holdout_rmse=0.2,
            baseline_rmse=0.25,
            review_count=1,
            word_count=1,
            span_days=1,
        )
        after = datetime.now(timezone.utc).replace(tzinfo=None)
        row = await dbm.fetch_one(
            "SELECT trained_at FROM user_fsrs_models WHERE user_id = $1", uid
        )
        assert row is not None and row["trained_at"] is not None
        assert before - timedelta(seconds=5) <= row["trained_at"] <= after + timedelta(seconds=5)

        assert await dbstore.switch(uid, "personalized") is True
        assert await dbstore.kind_of(uid) == "personalized"

        custom = list(FSRS6_DEFAULT_WEIGHTS)
        custom[0] = 0.5
        await dbstore.import_candidate(
            model_id="m-upsert",
            user_id=uid,
            weights=tuple(custom),
            holdout_rmse=0.2,
            baseline_rmse=0.25,
            review_count=2,
            word_count=2,
            span_days=2,
        )
        # 重新导入是覆盖同一行并拉回未启用，不会多出一行模型
        assert await dbstore.kind_of(uid) == "universal"
        rows = await dbm.fetch_all(
            "SELECT is_active, weights FROM user_fsrs_models WHERE user_id = $1", uid
        )
        assert len(rows) == 1
        assert rows[0]["is_active"] is False
        weights = rows[0]["weights"]
        if isinstance(weights, str):
            weights = json.loads(weights)
        assert [float(w) for w in weights][0] == pytest.approx(0.5)
        tasks = await dbm.fetch_all(
            "SELECT status FROM training_tasks WHERE user_id = $1", uid
        )
        assert len(tasks) == 2
        assert all(task["status"] == "pending" for task in tasks)
    finally:
        await dbm.execute("DELETE FROM training_tasks WHERE user_id = $1", uid)
        await dbm.execute("DELETE FROM user_fsrs_models WHERE user_id = $1", uid)


async def test_import_candidate_rejects_out_of_range_weights_before_any_write(dbstore, uid):
    from app import db as dbm
    from app.fsrs import FSRS6_DEFAULT_WEIGHTS, FSRSInputError

    bad = list(FSRS6_DEFAULT_WEIGHTS)
    bad[4] = 0.5  # LOWER[4] = 1.0
    try:
        with pytest.raises(FSRSInputError):
            await dbstore.import_candidate(
                model_id="m-bad",
                user_id=uid,
                weights=tuple(bad),
                holdout_rmse=0.2,
                baseline_rmse=0.25,
                review_count=1,
                word_count=1,
                span_days=1,
            )
        assert await dbm.fetch_val(
            "SELECT count(*) FROM user_fsrs_models WHERE user_id = $1", uid
        ) == 0
        assert await dbm.fetch_val(
            "SELECT count(*) FROM training_tasks WHERE user_id = $1", uid
        ) == 0
    finally:
        await dbm.execute("DELETE FROM training_tasks WHERE user_id = $1", uid)
        await dbm.execute("DELETE FROM user_fsrs_models WHERE user_id = $1", uid)
