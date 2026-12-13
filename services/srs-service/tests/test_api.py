"""端到端接口测试：HTTP 层 + service 编排层，用内存 fake 替换 repo/clients。

路径与字段名按 docs/02-api-contract.md（srs-service 一节），不是自创的：
  POST /srs/draw · GET/POST /srs/session/new · /srs/session/new/submit
  POST /srs/session/review/submit · POST /srs/skip/{word_id} · GET /srs/state/{word_id}

覆盖：抽词配额、新词落状态、次日才复习、四档复习、提示降档、降级分支、
今日任务、断点续学、错误信封、生词本、内部批量/导出。
"""

from __future__ import annotations

from datetime import timedelta

import httpx
import pytest

from app import clients, main, repo
from app.schemas import parse_id, word_ref
from tests.fakes import REPO_FUNCTIONS, FakeClients, FakeRepo, utcnow

USER = {"X-User-Id": "7", "X-User-TZ": "Asia/Shanghai"}


@pytest.fixture
def env(monkeypatch):
    fake = FakeRepo()
    fake.seed_book()
    fc = FakeClients()
    for name in REPO_FUNCTIONS:
        monkeypatch.setattr(repo, name, getattr(fake, name))
    monkeypatch.setattr(clients, "get_user_settings", fc.get_user_settings)
    monkeypatch.setattr(clients, "compute_interval", fc.compute_interval)
    return fake, fc


@pytest.fixture
async def api(env):
    transport = httpx.ASGITransport(app=main.app)
    async with httpx.AsyncClient(transport=transport, base_url="http://srs") as client:
        client.headers.update(USER)
        yield client


async def _join_and_draw(api):
    await api.post("/srs/books/1/join")
    return (await api.post("/srs/draw")).json()["data"]


async def _open_new_session(api):
    return (await api.get("/srs/session/new")).json()["data"]


async def _submit_new(api, session_uid, word_id, self_eval="known"):
    return (
        await api.post(
            "/srs/session/new/submit",
            json={"session_id": session_uid, "word_id": word_id, "self_eval": self_eval},
        )
    ).json()["data"]


async def _open_review_session(api):
    return (await api.get("/srs/session/review")).json()["data"]


async def _submit_review(api, session_uid, word_id, rating="good", hint_level="none"):
    return (
        await api.post(
            "/srs/session/review/submit",
            json={
                "session_id": session_uid,
                "word_id": word_id,
                "rating": rating,
                "hint_level": hint_level,
            },
        )
    ).json()["data"]


# ---------------------------------------------------------------------------
# 基础：信封、鉴权、404
# ---------------------------------------------------------------------------


async def test_health_needs_no_auth(api):
    body = (await api.get("/healthz", headers={})).json()
    assert body["code"] == 0 and body["data"]["status"] == "ok"


async def test_missing_identity_is_401_envelope(env):
    transport = httpx.ASGITransport(app=main.app)
    async with httpx.AsyncClient(transport=transport, base_url="http://srs") as anon:
        r = await anon.get("/srs/books")
    assert r.status_code == 401
    assert r.json()["code"] == 20001
    assert r.json()["data"] is None


async def test_unknown_book_is_404(api):
    r = await api.get("/srs/books/999")
    assert r.status_code == 404
    assert r.json()["code"] == 40002


async def test_invalid_self_eval_is_400_envelope(api):
    data = await _join_and_draw(api)
    session = await _open_new_session(api)
    r = await api.post(
        "/srs/session/new/submit",
        json={
            "session_id": session["session_id"],
            "word_id": data["words"][0]["word_id"],
            "self_eval": "bogus",
        },
    )
    assert r.status_code == 400
    assert r.json()["code"] == 10001


async def test_invalid_rating_is_400(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    # 直接造一个到期状态，不依赖"新词次日到期"的时序
    fake.states[(7, word_id)] = {
        "user_id": 7,
        "word_id": word_id,
        "mastery": "learning",
        "stability": 5.0,
        "difficulty": 5.0,
        "next_review_at": utcnow() - timedelta(minutes=5),
        "last_reviewed_at": utcnow() - timedelta(days=1),
        "consecutive_correct_no_hint": 1,
        "total_hints": 0,
        "last_result": "good",
        "lapses": 0,
    }
    rs = await _open_review_session(api)
    r = await api.post(
        "/srs/session/review/submit",
        json={"session_id": rs["session_id"], "word_id": word_id, "rating": "满分", "hint_level": "none"},
    )
    assert r.status_code == 400
    assert r.json()["code"] == 10001


# ---------------------------------------------------------------------------
# 抽词
# ---------------------------------------------------------------------------


async def test_draw_allocates_5_3_2(api):
    data = await _join_and_draw(api)
    assert len(data["words"]) == 20
    assert data["per_band"]["1"] == 10
    assert data["per_band"]["2"] == 6
    assert data["per_band"]["3"] == 4
    assert data["shortage"] == 0


async def test_draw_is_idempotent_within_day(api):
    first = await _join_and_draw(api)
    second = (await api.post("/srs/draw")).json()["data"]
    assert second["reused"] is True
    assert [w["word_id"] for w in second["words"]] == [w["word_id"] for w in first["words"]]


async def test_backlog_reduces_new_words(api, env):
    fake, _ = env
    await api.post("/srs/books/1/join")
    for word_id in range(1, 201):  # 超过 150 的积压阈值
        fake.states[(7, word_id)] = {
            "user_id": 7,
            "word_id": word_id,
            "mastery": "learning",
            "stability": 5.0,
            "difficulty": 5.0,
            "next_review_at": utcnow() - timedelta(hours=2),
            "last_reviewed_at": utcnow() - timedelta(days=3),
            "consecutive_correct_no_hint": 1,
            "total_hints": 0,
            "last_result": "good",
            "lapses": 0,
        }
    data = (await api.post("/srs/draw")).json()["data"]
    assert data["backlog"] == 200
    assert data["new_words_effective"] == 10  # ceil(20*0.5)


# ---------------------------------------------------------------------------
# 新词 → 复习主流程
# ---------------------------------------------------------------------------


async def test_new_word_creates_state_due_tomorrow(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    assert session["kind"] == "new" and session["total"] == 20

    res = await _submit_new(api, session["session_id"], word_id, self_eval="known")
    assert res["rating"] == "good"
    assert res["next_index"] == 1
    assert res["done"] is False

    state = fake.states[(7, word_id)]
    assert state["mastery"] == "learning"
    assert state["last_result"] == "good"
    assert state["next_review_at"] > utcnow()
    # 必须是"本地次日 00:00"，不是 now+24h（D-2）
    from app.domain import schedule

    tz = schedule.resolve_tz("Asia/Shanghai")
    assert schedule.local_date(state["next_review_at"], tz) == schedule.local_date(
        utcnow(), tz
    ) + timedelta(days=1)
    assert state["next_review_at"].hour == 16  # 本地 00:00 == 前一 UTC 日 16:00
    assert fake.new_records[-1]["self_eval"] == "known"

    # 状态接口能读到它
    st = (await api.get(f"/srs/state/{word_id}")).json()["data"]
    assert st["word_id"] == word_ref(word_id) and st["mastery"] == "learning"

    # 当天不该出现在"待复习"里
    today = (await api.get("/srs/today")).json()["data"]
    assert today["sections"]["due"] == []
    assert today["sections"]["again"] == []
    assert len(today["sections"]["new"]) == 19


async def test_session_can_resume_with_session_uid(api):
    await _join_and_draw(api)
    first = await _open_new_session(api)
    again = (await api.get("/srs/session/new", params={"session_id": first["session_id"]})).json()["data"]
    assert again["session_id"] == first["session_id"]
    assert again["total"] == first["total"]
    # 拿 new 会话去开 review，必须被拒（会话类型不匹配 = 状态冲突，409）
    r = await api.get("/srs/session/review", params={"session_id": first["session_id"]})
    assert r.status_code == 409


async def test_review_hint_l2_downgrades_good_to_hard(api, env):
    fake, fc = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], word_id)

    fake.states[(7, word_id)].update(
        next_review_at=utcnow() - timedelta(minutes=5),
        last_reviewed_at=utcnow() - timedelta(days=1),
        stability=5.0,
        difficulty=5.0,
        last_result="good",
    )

    rs = await _open_review_session(api)
    assert word_ref(word_id) in [w["word_id"] for w in rs["words"]]

    res = await _submit_review(api, rs["session_id"], word_id, rating="good", hint_level="l2")
    assert res["rating_input"] == "good"
    assert res["rating"] == "hard"
    assert res["interval_before"] == 1
    assert res["interval_after"] == 3
    assert res["lapses"] == 0
    assert res["degraded"] is False
    # compute 收到的是降档后的 grade（hard=2），而不是用户点的 good(3)
    assert fc.calls[-1]["rating"] == 2


async def test_again_resets_streak_and_counts_lapse(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], word_id)
    fake.states[(7, word_id)].update(
        next_review_at=utcnow() - timedelta(minutes=5),
        last_reviewed_at=utcnow() - timedelta(days=2),
        consecutive_correct_no_hint=2,
        last_result="good",
    )
    rs = await _open_review_session(api)
    res = await _submit_review(api, rs["session_id"], word_id, rating="again")
    assert res["rating"] == "again"
    assert res["interval_after"] == 1
    assert res["lapses"] == 1
    assert fake.states[(7, word_id)]["consecutive_correct_no_hint"] == 0


async def test_train_service_down_degrades_without_corrupting_state(api, env):
    fake, fc = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], word_id)
    st = fake.states[(7, word_id)]
    st.update(
        next_review_at=utcnow() - timedelta(minutes=5),
        last_reviewed_at=utcnow() - timedelta(days=3),
        stability=9.0,
        difficulty=4.0,
        last_result="good",
    )
    before = dict(st)

    fc.degrade = True
    fc._settings.model_kind = "personalized"  # 评审 #2：降级也要能按用户模型分桶
    rs = await _open_review_session(api)
    res = await _submit_review(api, rs["session_id"], word_id, rating="good")

    assert res["degraded"] is True
    assert res["interval_after"] == res["interval_before"]  # 间隔不变
    assert res["model_kind"] == "personalized"
    after = fake.states[(7, word_id)]
    assert after["stability"] == before["stability"]  # FSRS 状态没被写脏
    assert after["next_review_at"] > utcnow()  # 但顺延到明天，不会卡死在这
    assert fake.reviews[-1]["model_kind"] == "personalized"  # 记录照写


async def test_word_outside_session_is_rejected(api):
    data = await _join_and_draw(api)
    session = await _open_new_session(api)
    r = await api.post(
        "/srs/session/new/submit",
        json={"session_id": session["session_id"], "word_id": 9999, "self_eval": "known"},
    )
    assert r.json()["code"] == 10002


# ---------------------------------------------------------------------------
# 跳过 / 今日 / 连击 / 生词本 / 内部接口
# ---------------------------------------------------------------------------


async def test_skip_marks_draw_word(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    r = await api.post(f"/srs/skip/{word_id}")
    assert r.json()["data"]["status"] == "skipped"
    draw_id = next(iter(fake.draw_word_rows))
    assert any(
        row["word_id"] == word_id and row["status"] == "skipped"
        for row in fake.draw_word_rows[draw_id]
    )
    assert word_id in await fake.seen_word_ids(7)


async def test_streak_counts_today_after_learning(api):
    data = await _join_and_draw(api)
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], data["words"][0]["word_id"], self_eval="vague")
    s = (await api.get("/srs/streak")).json()["data"]
    assert s["current"] == 1
    assert s["longest"] == 1
    assert s["active_today"] is True


async def test_notebook_add_list_filter_delete(api):
    assert (await api.post("/srs/notebook/add", json={"word_id": 42, "source": "srs"})).json()["code"] == 0
    listed = (await api.get("/srs/notebook")).json()["data"]
    assert listed["total"] == 1 and listed["items"][0]["word_id"] == word_ref(42)
    # 按来源筛选
    assert (await api.get("/srs/notebook", params={"source": "reading"})).json()["data"]["total"] == 0
    assert (await api.delete("/srs/notebook/42")).json()["data"]["removed"] is True
    assert (await api.get("/srs/notebook")).json()["data"]["total"] == 0
    again = await api.delete("/srs/notebook/42")
    assert again.status_code == 404
    assert again.json()["code"] == 40003
    # 删除后再加回来：复活原行而不是插重复
    await api.post("/srs/notebook/add", json={"word_id": 42, "source": "reading"})
    assert (await api.get("/srs/notebook")).json()["data"]["total"] == 1


async def test_internal_batch_states(api):
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], word_id)
    body = (
        await api.post(
            "/srs/internal/states/batch",
            json={"user_id": 7, "word_ids": [word_id, word_id + 1]},
        )
    ).json()["data"]
    assert len(body["states"]) == 1
    assert body["states"][0]["word_id"] == word_id


async def test_internal_batch_rejects_oversized(api):
    r = await api.post(
        "/srs/internal/states/batch",
        json={"user_id": 7, "word_ids": list(range(1, 2002))},
    )
    assert r.json()["code"] == 10003


async def test_internal_export_paginates(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    word_id = parse_id(data["words"][0]["word_id"])
    session = await _open_new_session(api)
    await _submit_new(api, session["session_id"], word_id)
    fake.states[(7, word_id)].update(
        next_review_at=utcnow() - timedelta(minutes=5),
        last_reviewed_at=utcnow() - timedelta(days=3),
    )
    rs = await _open_review_session(api)
    await _submit_review(api, rs["session_id"], word_id, rating="good")

    body = (
        await api.get(
            "/srs/internal/reviews/export",
            params={"user_id": 7, "since": "2026-01-01T00:00:00Z", "page": 1, "page_size": 10},
        )
    ).json()["data"]
    assert len(body["records"]) == 1
    row = body["records"][0]
    # 白名单字段：不是把 review_records 整行倒出来
    assert set(row) == {
        "word_id", "rating", "hint_level", "reviewed_at",
        "interval_before", "interval_after",
        "stability_before", "stability_after",
    }


# ---------------------------------------------------------------------------
# 词书进度（PRD 4.2：98% = 本册完成）
# ---------------------------------------------------------------------------


async def test_books_list_carries_progress(api, env):
    fake, _ = env
    data = await _join_and_draw(api)
    session = await _open_new_session(api)
    for item in data["words"]:
        await _submit_new(api, session["session_id"], item["word_id"])

    books = (await api.get("/srs/books")).json()["data"]
    b = next(x for x in books if x["id"] == 1)
    assert b["total_count"] == 300
    assert b["learned_count"] == 20        # 当日 20 词全部学过
    assert b["progress"] == 7              # round(20/300*100)
    assert b["joined"] is True
    assert b["is_current"] is True
    assert b["completed"] is False


async def test_book_detail_progress_and_completion(api, env):
    fake, _ = env
    await api.post("/srs/books/1/join")
    # 直接造 294 个已学词 → 98% 完成
    for wid in range(1, 295):
        fake.states[(7, wid)] = {
            "user_id": 7, "word_id": wid, "mastery": "learning",
            "stability": 1.0, "difficulty": 5.0, "retrievability": None,
            "next_review_at": utcnow(), "last_reviewed_at": utcnow(),
            "consecutive_correct_no_hint": 0, "total_hints": 0,
            "last_result": "good", "lapses": 0,
        }
    d = (await api.get("/srs/books/1")).json()["data"]
    assert d["learned_count"] == 294
    assert d["progress"] == 98
    assert d["completed"] is True
    assert d["joined"] is True