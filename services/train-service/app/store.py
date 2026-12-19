"""参数仓库：默认权重 + 用户个性化权重覆盖。

两种实现，接口形状一致（async）：
  - `MemoryParamStore`：进程内字典，重启即失（默认，测试与本地调试用）
  - `DbParamStore`：读写 svc_train 的 `fsrs_params_universal` / `user_fsrs_models` / `training_tasks`
选哪个只看 `TRAIN_DATABASE_URL` 是否配置；**compute 仍是纯函数，不碰 DB**
——参数由这里取好后传进去，保证同输入同输出、可回放、可单测。

参数状态机（评审 #3）：
  put()     写候选权重（`is_active=false`）+ 同一事务写 `training_tasks(status='pending')`
  switch()  `personalized` 启用候选 / `universal` 回退；**入库从不等于启用**
"""

from __future__ import annotations

import json
import logging
import os
from dataclasses import dataclass
from datetime import datetime, timezone
from functools import lru_cache

from app import db
from app.fsrs import FSRS6_DEFAULT_WEIGHTS, Params

log = logging.getLogger("train.store")


class ParamsUnavailableError(RuntimeError):
    """compute-batch 的已启用参数缺失/损坏时失败关闭，不能用默认值兜底。"""


def _utc_naive(value: datetime) -> datetime:
    """`user_fsrs_models.trained_at` 是 timestamp without time zone：统一存 UTC 墙上时间。"""
    if value.tzinfo is None:
        return value
    return value.astimezone(timezone.utc).replace(tzinfo=None)


@dataclass
class UserParam:
    user_id: int
    weights: tuple[float, ...]
    version: str = "v1"
    source: str = "personalized"
    active: bool = False  # 入库 ≠ 启用：由 model/switch 决定


class ParamStore:
    def __init__(self) -> None:
        self._by_user: dict[int, UserParam] = {}
        self._candidates: dict[str, dict] = {}
        self._pending_tasks: dict[int, dict] = {}
        self._default = Params()

    @property
    def default_params(self) -> Params:
        return self._default

    def get(self, user_id: int) -> Params:
        """没有「已启用」的个性化参数就用默认权重 —— 入库未启用也是常态。"""
        row = self._by_user.get(user_id)
        if row is None or not row.active:
            return self._default
        try:
            return Params(weights=row.weights)
        except Exception as exc:  # 权重被写坏了，宁可回退也不让用户学不了
            log.error("用户 %s 的权重非法，回退默认：%s", user_id, exc)
            return self._default

    def kind_of(self, user_id: int) -> str:
        row = self._by_user.get(user_id)
        return "personalized" if row is not None and row.active else "universal"

    def put(
        self,
        user_id: int,
        weights: tuple[float, ...],
        version: str = "v1",
        *,
        review_count: int | None = None,
        word_count: int | None = None,
        span_days: int | None = None,
    ) -> UserParam:
        params = Params(weights=weights)  # 先用 Params 校验，非法直接抛
        # 写候选即覆盖旧候选，但**不自动启用**（§3：入库 → 评估 → switch 才生效）
        row = UserParam(
            user_id=user_id,
            weights=tuple(float(w) for w in params.weights),
            version=version,
            active=False,
        )
        self._by_user[user_id] = row
        self._pending_tasks[user_id] = {
            "review_count": review_count,
            "word_count": word_count,
            "span_days": span_days,
            "status": "pending",
        }
        log.info("写入个性化候选 user=%s version=%s（未启用）", user_id, version)
        return row

    def switch(self, user_id: int, kind: str) -> bool | None:
        """启用/回退。返回 None 表示没有可启用的模型（接口层回 404）。"""
        row = self._by_user.get(user_id)
        if kind == "personalized":
            if row is None:
                return None
            row.active = True
            return True
        if row is not None:
            row.active = False
        return False

    def delete(self, user_id: int) -> bool:
        self._pending_tasks.pop(user_id, None)
        return self._by_user.pop(user_id, None) is not None

    def count(self) -> int:
        return sum(1 for row in self._by_user.values() if row.active)

    def reset(self) -> None:
        self._by_user.clear()
        self._candidates.clear()
        self._pending_tasks.clear()

    # --- 离线候选模型（P2）：只存不启用，等 model/switch 来启用 ---

    def import_candidate(
        self,
        *,
        model_id: str,
        user_id: int,
        weights: tuple[float, ...],
        holdout_rmse: float,
        baseline_rmse: float,
        algorithm: str = "FSRS-6",
        git_sha: str = "",
    ) -> None:
        self._candidates[model_id] = {
            "model_id": model_id,
            "user_id": user_id,
            "algorithm": algorithm,
            "weights": tuple(weights),
            "holdout_rmse": holdout_rmse,
            "baseline_rmse": baseline_rmse,
            "git_sha": git_sha,
            "is_active": False,
        }
        log.info(
            "候选模型入库 model=%s user=%s (holdout=%.4f baseline=%.4f)",
            model_id, user_id, holdout_rmse, baseline_rmse,
        )

    @property
    def candidates(self) -> dict[str, dict]:
        return dict(self._candidates)


STORE = ParamStore()
DEFAULT_WEIGHTS = tuple(FSRS6_DEFAULT_WEIGHTS)


class MemoryParamStore:
    """`ParamStore` 的 async 外壳：测试仍可直接操作 STORE。"""

    async def get(self, user_id: int) -> Params:
        return STORE.get(user_id)

    async def kind_of(self, user_id: int) -> str:
        return STORE.kind_of(user_id)

    async def version_of(self, user_id: int) -> str:
        return "v1"

    async def snapshot(self, user_id: int) -> tuple[Params, str, str]:
        """进程内实现总是有默认参数；仍按同一快照形态供 compute-batch 使用。"""
        return await self.get(user_id), await self.kind_of(user_id), await self.version_of(user_id)

    async def universal(self) -> tuple[Params, str]:
        return STORE.default_params, "v1"

    async def put(
        self,
        user_id: int,
        weights,
        version: str = "v1",
        *,
        review_count: int | None = None,
        word_count: int | None = None,
        span_days: int | None = None,
    ) -> UserParam:
        return STORE.put(
            user_id,
            tuple(weights),
            version,
            review_count=review_count,
            word_count=word_count,
            span_days=span_days,
        )

    async def import_candidate(
        self,
        *,
        model_id: str,
        user_id: int,
        weights: tuple[float, ...],
        holdout_rmse: float,
        baseline_rmse: float,
        algorithm: str = "FSRS-6",
        git_sha: str = "",
        review_count: int | None = None,
        word_count: int | None = None,
        span_days: int | None = None,
        trained_at: datetime | None = None,
    ) -> None:
        # 保留进程内候选登记与日志；再把同一份权重登记为该用户的未启用候选参数。
        STORE.import_candidate(
            model_id=model_id,
            user_id=user_id,
            weights=tuple(weights),
            holdout_rmse=holdout_rmse,
            baseline_rmse=baseline_rmse,
            algorithm=algorithm,
            git_sha=git_sha,
        )
        # put 走同一份 Params 校验并写 pending task；active=False，因此 kind_of 仍是
        # universal，之后显式 switch(personalized) 才能启用（入库 ≠ 启用）。
        STORE.put(
            user_id,
            tuple(weights),
            review_count=review_count,
            word_count=word_count,
            span_days=span_days,
        )

    async def switch(self, user_id: int, kind: str) -> bool | None:
        return STORE.switch(user_id, kind)

    async def delete(self, user_id: int) -> bool:
        return STORE.delete(user_id)

    async def count(self) -> int:
        return STORE.count()

    async def close(self) -> None:  # pragma: no cover - 无资源
        return None


class DbParamStore:
    """svc_train 持久化：通用参数读 `fsrs_params_universal`，个性化读 `user_fsrs_models`。"""

    def __init__(self) -> None:
        self._default = Params()

    # --- 读 ---

    async def _universal(self) -> tuple[Params, str]:
        row = await db.fetch_one(
            "SELECT param_set, version FROM fsrs_params_universal"
            " ORDER BY enabled_at DESC, version DESC LIMIT 1"
        )
        if row is None:
            return self._default, "v0"
        data = row["param_set"]
        if isinstance(data, str):
            data = json.loads(data)
        try:
            params = Params(
                weights=tuple(float(w) for w in (data.get("weights") or FSRS6_DEFAULT_WEIGHTS)),
                desired_retention=float(data.get("desired_retention", 0.9)),
                maximum_interval=int(data.get("maximum_interval", 36500)),
            )
        except Exception as exc:  # 参数集写坏也不能让 compute 挂
            log.error("fsrs_params_universal 权重非法，回退默认：%s", exc)
            return self._default, "v0"
        return params, f"v{int(row['version'])}"

    async def snapshot(self, user_id: int) -> tuple[Params, str, str]:
        """compute-batch 的一次性参数快照：缺失或损坏就失败，不落默认值兜底。"""
        row = await self._active_user_row(user_id)
        if row is not None:
            try:
                raw = row["weights"]
                if isinstance(raw, str):
                    raw = json.loads(raw)
                params = Params(weights=tuple(float(w) for w in raw))
            except Exception as exc:
                raise ParamsUnavailableError(f"用户 {user_id} 的个性化 FSRS 参数非法") from exc
            return params, "personalized", f"u{user_id}"

        row = await db.fetch_one(
            "SELECT param_set, version FROM fsrs_params_universal"
            " ORDER BY enabled_at DESC, version DESC LIMIT 1"
        )
        if row is None:
            raise ParamsUnavailableError("FSRS 通用参数不存在")
        try:
            data = row["param_set"]
            if isinstance(data, str):
                data = json.loads(data)
            params = Params(
                weights=tuple(float(w) for w in data["weights"]),
                desired_retention=float(data["desired_retention"]),
                maximum_interval=int(data["maximum_interval"]),
            )
            version = f"v{int(row['version'])}"
        except Exception as exc:
            raise ParamsUnavailableError("FSRS 通用参数非法") from exc
        return params, "universal", version

    async def _active_user_row(self, user_id: int):
        return await db.fetch_one(
            "SELECT weights, is_active FROM user_fsrs_models WHERE user_id = $1 AND is_active LIMIT 1",
            user_id,
        )

    async def get(self, user_id: int) -> Params:
        row = await self._active_user_row(user_id)
        if row is not None:
            try:
                raw = row["weights"]
                if isinstance(raw, str):
                    raw = json.loads(raw)
                return Params(weights=tuple(float(w) for w in raw))
            except Exception as exc:
                log.error("用户 %s 的个性化权重非法，回退通用参数：%s", user_id, exc)
        params, _ = await self._universal()
        return params

    async def kind_of(self, user_id: int) -> str:
        return "personalized" if await self._active_user_row(user_id) is not None else "universal"

    async def version_of(self, user_id: int) -> str:
        if await self._active_user_row(user_id) is not None:
            return f"u{user_id}"
        _, version = await self._universal()
        return version

    async def universal(self) -> tuple[Params, str]:
        return await self._universal()

    # --- 写 ---

    async def put(
        self,
        user_id: int,
        weights,
        version: str = "v1",
        *,
        review_count: int | None = None,
        word_count: int | None = None,
        span_days: int | None = None,
    ) -> UserParam:
        params = Params(weights=tuple(weights))  # 非法权重在这里就抛
        payload = json.dumps([float(w) for w in params.weights])
        # 两行同生同死：候选权重 + 待训练任务（§3 参数状态机）
        async with db.transaction() as conn:
            await conn.execute(
                "INSERT INTO user_fsrs_models (user_id, weights, is_active, trained_at)"
                " VALUES ($1, $2::jsonb, false, now())"
                " ON CONFLICT (user_id) DO UPDATE"
                " SET weights = EXCLUDED.weights, is_active = false, trained_at = now()",
                user_id, payload,
            )
            await conn.execute(
                "INSERT INTO training_tasks"
                " (user_id, review_count, word_count, span_days, status)"
                " VALUES ($1, $2, $3, $4, 'pending')",
                user_id, review_count, word_count, span_days,
            )
        row = UserParam(user_id=user_id, weights=tuple(float(p) for p in params.weights), version=version)
        log.info("写入个性化候选 user=%s（库，未启用）+ training_tasks pending", user_id)
        return row

    async def import_candidate(
        self,
        *,
        model_id: str,
        user_id: int,
        weights: tuple[float, ...],
        holdout_rmse: float,
        baseline_rmse: float,
        algorithm: str = "FSRS-6",
        git_sha: str = "",
        review_count: int | None = None,
        word_count: int | None = None,
        span_days: int | None = None,
        trained_at: datetime | None = None,
    ) -> None:
        """离线候选入真库：同一事务写未启用模型行 + pending 任务。

        `model_id` / `algorithm` / `git_sha` 只出现在响应/日志与入参，没有列可落，不持久化。
        `trained_at` 请求值统一转 UTC（列是 timestamp without time zone）；缺省用 now()。
        """
        params = Params(weights=tuple(weights))  # 非法权重在这里就抛（直接调用 store 也守）
        payload = json.dumps([float(w) for w in params.weights])
        trained = _utc_naive(trained_at) if trained_at is not None else None
        async with db.transaction() as conn:
            await conn.execute(
                "INSERT INTO user_fsrs_models (user_id, weights, is_active, trained_at)"
                " VALUES ($1, $2::jsonb, false, COALESCE($3::timestamp, (now() AT TIME ZONE 'UTC')))"
                " ON CONFLICT (user_id) DO UPDATE"
                " SET weights = EXCLUDED.weights, is_active = false,"
                " trained_at = EXCLUDED.trained_at",
                user_id, payload, trained,
            )
            await conn.execute(
                "INSERT INTO training_tasks"
                " (user_id, review_count, word_count, span_days, status, holdout_rmse, baseline_rmse)"
                " VALUES ($1, $2, $3, $4, 'pending', $5, $6)",
                user_id, review_count, word_count, span_days, holdout_rmse, baseline_rmse,
            )
        log.info(
            "候选模型入库 user=%s model=%s（库，未启用，holdout=%.4f baseline=%.4f）"
            "+ training_tasks pending",
            user_id, model_id, holdout_rmse, baseline_rmse,
        )

    async def switch(self, user_id: int, kind: str) -> bool | None:
        if kind == "personalized":
            row = await db.fetch_one("SELECT id FROM user_fsrs_models WHERE user_id = $1", user_id)
            if row is None:
                return None
            await db.execute(
                "UPDATE user_fsrs_models SET is_active = true, trained_at = now() WHERE user_id = $1",
                user_id,
            )
            return True
        await db.execute(
            "UPDATE user_fsrs_models SET is_active = false WHERE user_id = $1 AND is_active", user_id
        )
        return False

    async def delete(self, user_id: int) -> bool:
        """删掉该用户的模型行（候选与已启用都删）；回退通用请用 switch(universal)。"""
        status = await db.execute("DELETE FROM user_fsrs_models WHERE user_id = $1", user_id)
        return status.endswith(" 1")

    async def count(self) -> int:
        return int(await db.fetch_val("SELECT count(*) FROM user_fsrs_models WHERE is_active"))

    async def close(self) -> None:  # pragma: no cover
        await db.close_pool()


@lru_cache(maxsize=1)
def get_store() -> MemoryParamStore | DbParamStore:
    """有 TRAIN_DATABASE_URL 就走库，否则进程内（默认）。"""
    if os.environ.get("TRAIN_DATABASE_URL", "").strip():
        return DbParamStore()
    return MemoryParamStore()


def param_write_enabled() -> bool:
    """参数写入总开关（评审 #3c）：生产部署时显式设 `TRAIN_PARAM_WRITE_ENABLED=false` 锁死。

    默认 true，方便本地/CI；关掉后 PUT / switch / import / DELETE 一律 403。
    """
    raw = os.environ.get("TRAIN_PARAM_WRITE_ENABLED", "true").strip().lower()
    return raw not in {"0", "false", "no", "off"}