"""抽词算法（分层随机 5:3:2）。

决策依据：docs/08-srs-决策与接口增补.md 的 D-1 / D-5。

纯函数设计：候选池由调用方从数据库取好再传进来，这里不碰 DB。
好处是同 (池, n, seed) 必定产出同一组词，可重放、可测试。
"""

from __future__ import annotations

import math
import random
from dataclasses import dataclass, field

#: 高/中/低频的抽取权重（5:3:2）。用整数权重，最大余数法分配时不会有浮点误差。
BAND_WEIGHTS: dict[int, int] = {1: 5, 2: 3, 3: 2}
BANDS: tuple[int, ...] = (1, 2, 3)

DEFAULT_SEED = 20261211


@dataclass(frozen=True, slots=True)
class DrawResult:
    """一次抽词的结果。"""

    word_ids: list[int]
    per_band: dict[int, int]
    #: 理想配额（未考虑池子大小）
    desired: dict[int, int]
    #: 实际缺口：池子抽空导致少抽了这么多
    shortage: int = 0
    #: 各层可用池大小，排查"为什么今天只有 12 个词"用
    pool_sizes: dict[int, int] = field(default_factory=dict)


def largest_remainder(total: int, weights: dict[int, int]) -> dict[int, int]:
    """最大余数法：把 total 按整数权重拆成整数份。

    保证 sum(result.values()) == total（当 total >= 0 且 weights 非空）。
    """
    out = {k: 0 for k in weights}
    if total <= 0 or not weights:
        return out

    weight_sum = sum(weights.values())
    if weight_sum <= 0:
        first = next(iter(weights))
        out[first] = total
        return out

    exact = {k: total * v / weight_sum for k, v in weights.items()}
    for k, x in exact.items():
        out[k] = int(math.floor(x))

    remainder = total - sum(out.values())
    if remainder > 0:
        # 余数大的先拿；余数相同按 band 升序，保证确定性
        order = sorted(exact, key=lambda k: (-(exact[k] - out[k]), k))
        for k in order[:remainder]:
            out[k] += 1
    return out


def allocate(n: int, pool_sizes: dict[int, int], weights: dict[int, int] = BAND_WEIGHTS) -> dict[int, int]:
    """先按 5:3:2 分，不够的按**剩余池大小比例**顺延（D-5）。"""
    caps = {b: max(0, int(pool_sizes.get(b, 0))) for b in BANDS}
    alloc = {b: 0 for b in BANDS}
    if n <= 0:
        return alloc

    desired = largest_remainder(n, weights)
    for b in BANDS:
        alloc[b] = min(desired[b], caps[b])

    shortage = n - sum(alloc.values())
    # 顺延：谁还有余量，就按余量比例分
    while shortage > 0:
        room = {b: caps[b] - alloc[b] for b in BANDS if caps[b] - alloc[b] > 0}
        if not room:
            break
        extra = largest_remainder(shortage, room)
        progressed = False
        for b, add in extra.items():
            take = min(add, room[b])
            if take > 0:
                alloc[b] += take
                shortage -= take
                progressed = True
        if not progressed:  # 理论上到不了，防御死循环
            break
    return alloc


def draw(
    pools: dict[int, list[int]],
    n: int,
    *,
    seed: int = DEFAULT_SEED,
    rng: random.Random | None = None,
    shuffle: bool = True,
) -> DrawResult:
    """从三层候选池里抽 n 个词。

    pools: {1: [word_id...], 2: [...], 3: [...]}（调用方已排除学过的词）
    """
    r = rng or random.Random(seed)
    sizes = {b: len(pools.get(b, ())) for b in BANDS}
    desired = largest_remainder(n, BAND_WEIGHTS)
    alloc = allocate(n, sizes, BAND_WEIGHTS)

    picked: list[int] = []
    for b in BANDS:
        k = alloc[b]
        if k <= 0:
            continue
        pool = list(pools.get(b, ()))
        picked.extend(r.sample(pool, k))

    if shuffle:
        r.shuffle(picked)

    return DrawResult(
        word_ids=picked,
        per_band=dict(alloc),
        desired=desired,
        shortage=max(0, n - len(picked)),
        pool_sizes=sizes,
    )


def pick_band(word_id: int, band: int | None) -> int:
    """freq_band 为 NULL 的历史数据当 band 2 处理（D-1 兜底）。"""
    return band if band in BANDS else 2


def group_candidates(
    rows: list[tuple[int, int | None]] | list[dict],
    seen: set[int],
) -> dict[int, list[int]]:
    """把 (word_id, freq_band) 列表按层分组，剔除已学过的。

    rows 允许两种形状：asyncpg Record/元组，或 dict（测试里的内存 repo 用 dict）。
    直接 `for a, b in row` 解包 dict 会拿到**键名**，必须显式取值。
    """
    pools: dict[int, list[int]] = {b: [] for b in BANDS}
    for row in rows:
        if isinstance(row, dict):
            word_id, band = row["word_id"], row.get("freq_band")
        else:
            word_id, band = row[0], row[1]
        if word_id in seen:
            continue
        pools[pick_band(word_id, band)].append(word_id)
    return pools