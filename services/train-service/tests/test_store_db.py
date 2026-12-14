"""DbParamStore 真库用例（`TRAIN_TEST_DATABASE_URL` 指向 svc_train 才跑）。

前提：目标库已执行 `db/baseline/04-svc_train.sql` 与 `seeds/01_fsrs_params_universal.sql`。
"""

from __future__ import annotations

import os
import uuid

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