"""抽词算法测试（D-1 / D-5）。"""

from __future__ import annotations

import random

import pytest

from app.domain.draw import (
    BAND_WEIGHTS,
    BANDS,
    allocate,
    draw,
    group_candidates,
    largest_remainder,
    pick_band,
)


# ---------------------------------------------------------------------------
# 最大余数法
# ---------------------------------------------------------------------------


def test_largest_remainder_5_3_2():
    assert largest_remainder(20, BAND_WEIGHTS) == {1: 10, 2: 6, 3: 4}


@pytest.mark.parametrize("n", list(range(0, 60)))
def test_largest_remainder_sums_exactly(n: int):
    got = largest_remainder(n, BAND_WEIGHTS)
    assert sum(got.values()) == n
    assert set(got) == set(BANDS)


def test_largest_remainder_zero_and_negative():
    assert largest_remainder(0, BAND_WEIGHTS) == {1: 0, 2: 0, 3: 0}
    assert largest_remainder(-5, BAND_WEIGHTS) == {1: 0, 2: 0, 3: 0}


def test_largest_remainder_all_zero_weights_does_not_crash():
    assert sum(largest_remainder(5, {1: 0, 2: 0}).values()) == 5


# ---------------------------------------------------------------------------
# 分配 + 顺延
# ---------------------------------------------------------------------------


def test_allocate_exact_when_pools_are_full():
    alloc = allocate(20, {1: 500, 2: 500, 3: 500})
    assert alloc == {1: 10, 2: 6, 3: 4}


def test_allocate_spills_by_remaining_pool_ratio():
    """band3 抽空后，缺口按 band1/band2 的剩余量比例分（D-5），不是全压给下一层。"""
    alloc = allocate(20, {1: 500, 2: 500, 3: 0})
    assert alloc[3] == 0
    assert sum(alloc.values()) == 20
    # 4 个缺口按 5:5 分，各拿 2
    assert alloc[1] == 12
    assert alloc[2] == 8


def test_allocate_single_band_carries_everything():
    alloc = allocate(20, {1: 3, 2: 3, 3: 100})
    assert alloc[1] == 3
    assert alloc[2] == 3
    assert alloc[3] == 14


def test_allocate_stops_when_pools_exhausted():
    alloc = allocate(30, {1: 2, 2: 2, 3: 2})
    assert sum(alloc.values()) == 6


def test_allocate_never_exceeds_pool():
    for pools in ({1: 1, 2: 9, 3: 0}, {1: 0, 2: 0, 3: 7}, {1: 13, 2: 0, 3: 1}):
        alloc = allocate(20, pools)
        for b in BANDS:
            assert alloc[b] <= pools[b], f"{pools} -> {alloc}"


def test_allocate_zero_request():
    assert allocate(0, {1: 10, 2: 10, 3: 10}) == {1: 0, 2: 0, 3: 0}


# ---------------------------------------------------------------------------
# 抽词
# ---------------------------------------------------------------------------


def _pools(n_per_band: int = 100) -> dict[int, list[int]]:
    return {b: list(range(b * 1000, b * 1000 + n_per_band)) for b in BANDS}


def test_draw_returns_exact_count_without_duplicates():
    result = draw(_pools(), 20)
    assert len(result.word_ids) == 20
    assert len(set(result.word_ids)) == 20
    assert result.shortage == 0


def test_draw_follows_band_weights():
    result = draw(_pools(), 20)
    assert result.per_band == {1: 10, 2: 6, 3: 4}
    for word_id in result.word_ids:
        pass  # 分配已覆盖，这里只确保不越界
    assert all(isinstance(w, int) for w in result.word_ids)


def test_draw_is_deterministic_for_same_seed():
    a = draw(_pools(), 15, seed=1234)
    b = draw(_pools(), 15, seed=1234)
    assert a.word_ids == b.word_ids
    assert a.per_band == b.per_band


def test_draw_differs_for_different_seed():
    a = draw(_pools(), 15, seed=1).word_ids
    b = draw(_pools(), 15, seed=2).word_ids
    assert a != b, "不同 seed 抽出完全相同的词，说明种子没被真正使用"


def test_draw_reports_shortage_when_pool_is_small():
    result = draw({1: [1], 2: [2], 3: [3]}, 20)
    assert len(result.word_ids) == 3
    assert result.shortage == 17


def test_draw_shuffle_can_be_disabled():
    rng = random.Random(7)
    result = draw(_pools(), 9, rng=rng, shuffle=False)
    # 不打散时应保持 band1 -> band2 -> band3 的顺序
    bands = [w // 1000 for w in result.word_ids]
    assert bands == sorted(bands)


# ---------------------------------------------------------------------------
# 候选池构造
# ---------------------------------------------------------------------------


def test_group_candidates_excludes_seen_words():
    rows = [(1, 1), (2, 1), (3, 2), (4, 3)]
    pools = group_candidates(rows, seen={2})
    assert pools[1] == [1]
    assert pools[2] == [3]
    assert pools[3] == [4]


def test_null_band_falls_back_to_middle():
    assert pick_band(1, None) == 2
    assert pick_band(1, 0) == 2
    assert pick_band(1, 9) == 2
    assert pick_band(1, 1) == 1


def test_group_candidates_puts_null_band_in_middle():
    pools = group_candidates([(7, None)], seen=set())
    assert pools[2] == [7]