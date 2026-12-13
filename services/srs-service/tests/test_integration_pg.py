"""真实 PostgreSQL 集成测试：跑的是 repo.py 的 SQL，不是内存假仓储。

没有 `SRS_TEST_DATABASE_URL` 时整组跳过——有 PG 就把它指过去：

    SRS_TEST_DATABASE_URL=postgresql://svc_srs:...@127.0.0.1:5432/svc_srs pytest -q

前提：目标库已执行 db/baseline/03-svc_srs.sql 与 seeds/02_srs_dev_book.sql。
每个用例用一个随机 user_id，结束时只删自己写的数据，不碰别人的。
"""

from __future__ import annotations

import asyncio
import os
import uuid
from datetime import datetime, timedelta, timezone

import pytest

TEST_DSN = os.environ.get("SRS_TEST_DATABASE_URL", "")

pytestmark = pytest.mark.skipif(not TEST_DSN, reason="未设置 SRS_TEST_DATABASE_URL，跳过真实库集成测试")


@pytest.fixture()
async def db():
    from app import db as dbm
    from app.config import get_settings

    os.environ["SRS_DATABASE_URL"] = TEST_DSN
    get_settings.cache_clear()
    await dbm.close_pool()
    pool = await dbm.init_pool()
    assert pool is not None, "连不上 SRS_TEST_DATABASE_URL"
    yield dbm
    await dbm.close_pool()


@pytest.fixture()
async def uid():
    # 9 位随机数，落在真实 id 空间之外，避免撞生产数据
    return int(uuid.uuid4().int % 10**9)


async def _cleanup(db, user_id: int) -> None:
    for sql in (
        "DELETE FROM notebook_entries WHERE user_id = $1",
        "DELETE FROM review_records WHERE user_id = $1",
        "DELETE FROM new_word_records WHERE user_id = $1",
        "DELETE FROM sessions WHERE user_id = $1",
        "DELETE FROM daily_draw_words WHERE draw_id IN (SELECT id FROM daily_draws WHERE user_id = $1)",
        "DELETE FROM daily_draws WHERE user_id = $1",
        "DELETE FROM learning_states WHERE user_id = $1",
        "DELETE FROM user_books WHERE user_id = $1",
    ):
        await db.execute(sql, user_id)


async def test_draw_session_and_state(db, uid):
    from app import service

    try:
        await service.join_book(uid, 1)
        draw = await service.draw_today(uid)
        assert len(draw["words"]) == sum(int(v) for v in draw["per_band"].values())

        again = await service.draw_today(uid)
        assert again["reused"] is True, "同一天重复抽词必须复用同一批"

        sess = await service.session_flow(uid, "new")
        assert sess["total"] > 0
        first = sess["words"][0]["word_id"]

        out = await service.submit_new_word(uid, sess["session_id"], first, "known")
        assert out["rating"] == "good"
        assert out["next_review_at"].endswith("Z")

        state = await service.state_view(uid, first)
        assert state["mastery"] == "learning"

        today = await service.today(uid)
        assert today["sections"]["due"] == [], "新学的词当天不进复习"

        # 新词提交必须落 new_word_records（供训练服务导出）
        n = await db.fetch_val(
            "SELECT count(*) FROM new_word_records WHERE user_id = $1", uid
        )
        assert n == 1
    finally:
        await _cleanup(db, uid)


async def test_review_path_after_due(db, uid):
    """把 next_review_at 拨到过去，走"到期 → 复习 → 记录"的真实 SQL。"""
    from app import service

    try:
        await service.join_book(uid, 1)
        await service.draw_today(uid)
        sess = await service.session_flow(uid, "new")
        word_id = sess["words"][0]["word_id"]
        await service.submit_new_word(uid, sess["session_id"], word_id, "vague")

        # 模拟隔了一天：下次复习时间拨回过去
        await db.execute(
            "UPDATE learning_states SET next_review_at = now() - interval '1 hour' WHERE user_id = $1",
            uid,
        )
        rs = await service.session_flow(uid, "review")
        assert rs["total"] >= 1

        out = await service.submit_review(uid, rs["session_id"], word_id, "good")
        # 本地没起 train-service，compute 会走降级分支：状态不动、间隔沿用上次、记录照写
        assert out["degraded"] is True
        assert out["interval_after"] == out["interval_before"]
        assert out["next_index"] >= 1

        since = datetime.now(timezone.utc) - timedelta(hours=1)
        records = await service.internal_reviews(uid, since, page=1, page_size=10)
        assert records["total"] >= 1
        assert records["records"][0]["rating"] in {"again", "hard", "good", "easy"}
    finally:
        await _cleanup(db, uid)


async def test_transaction_rolls_back_everything(db, uid):
    """事务里的多写要么全成、要么全不成（docs/07 事务边界）。"""
    from app import repo

    try:
        now_naive = datetime.now(timezone.utc).replace(tzinfo=None)  # 库里存 naive UTC
        async with db.transaction():
            await repo.insert_new_word_record(uid, 1, "known")
            await repo.upsert_state(
                user_id=uid,
                word_id=1,
                mastery="learning",
                stability=2.5,
                difficulty=5.0,
                retrievability=None,
                next_review_at=now_naive + timedelta(days=1),
                last_reviewed_at=now_naive,
                consecutive_correct_no_hint=1,
                total_hints=0,
                last_result="good",
                lapses=0,
            )
            raise RuntimeError("故意炸掉，验证回滚")

        raise AssertionError("上面的 RuntimeError 应该把事务炸掉")
    except RuntimeError:
        n_rec = await db.fetch_val("SELECT count(*) FROM new_word_records WHERE user_id = $1", uid)
        n_state = await db.fetch_val("SELECT count(*) FROM learning_states WHERE user_id = $1", uid)
        assert n_rec == 0, "回滚后 new_word_records 不应留痕"
        assert n_state == 0, "回滚后 learning_states 不应留痕"
    finally:
        await _cleanup(db, uid)


async def test_transaction_commits_on_success(db, uid):
    from app import repo

    try:
        async with db.transaction():
            await repo.insert_new_word_record(uid, 1, "known")
            await repo.insert_new_word_record(uid, 2, "vague")
        n = await db.fetch_val("SELECT count(*) FROM new_word_records WHERE user_id = $1", uid)
        assert n == 2
    finally:
        await _cleanup(db, uid)


async def test_concurrent_draw_is_single_batch(db, uid):
    """同一天并发抽词：靠「确定性种子 + (user_id,draw_date)/(draw_id,word_id) 唯一约束」收敛成一批。"""
    from app import service

    try:
        await service.join_book(uid, 1)
        results = await asyncio.gather(*[service.draw_today(uid) for _ in range(8)])
        batches = {tuple(w["word_id"] for w in r["words"]) for r in results}
        assert len(batches) == 1, f"并发抽词得到 {len(batches)} 种结果，种子或唯一约束失效"
        batch = next(iter(batches))
        assert len(batch) > 0

        n_draws = await db.fetch_val("SELECT count(*) FROM daily_draws WHERE user_id = $1", uid)
        assert n_draws == 1, "同一天只能有一行 daily_draws"

        n_words = await db.fetch_val(
            "SELECT count(*) FROM daily_draw_words WHERE draw_id ="
            " (SELECT id FROM daily_draws WHERE user_id = $1)",
            uid,
        )
        assert n_words == len(batch), "daily_draw_words 条数应与返回的词数一致"
    finally:
        await _cleanup(db, uid)


async def test_activity_dates_runs(db, uid):
    """回归：activity_dates 曾把 int 直接拼进 ($2 || ' days')，asyncpg 报 expected str, got int。"""
    from app import repo

    try:
        assert await repo.activity_dates(uid, days=400) == []
    finally:
        await _cleanup(db, uid)


async def test_streak_view_with_real_rows(db, uid):
    """回归：/srs/streak 曾 500（now() 是 timestamptz，与 naive 列比较偏 8 小时 + 参数类型错）。"""
    from app import repo, service

    try:
        await repo.insert_new_word_record(uid, 1, "known")
        view = await service.streak_view(uid)
        assert view["current"] >= 1
        assert view["active_today"] is True
    finally:
        await _cleanup(db, uid)