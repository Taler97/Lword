"""参数仓库：默认权重 + 用户个性化权重覆盖。

两种实现，接口形状一致（async）：
  - `MemoryParamStore`：进程内字典，重启即失（默认，测试与本地调试用）
  - `DbParamStore`：读写 svc_train 的 `fsrs_params_universal` / `user_fsrs_models`
选哪个只看 `TRAIN_DATABASE_URL` 是否配置；**compute 仍是纯函数，不碰 DB**
——参数由这里取好后传进去，保证同输入同输出、可回放、可单测。
"""

from __future__ import annotations

import json
import logging
import os
from dataclasses import dataclass
from functools import lru_cache

from app import db
from app.fsrs import FSRS6_DEFAULT_WEIGHTS, Params

log = logging.getLogger("train.store")


@dataclass
class UserParam:
    user_id: int
    weights: tuple[float, ...]
    version: str = "v1"
    source: str = "personalized"


class ParamStore:
    def __init__(self) -> None:
        self._by_user: dict[int, UserParam] = {}
        self._candidates: dict[str, dict] = {}
        self._default = Params()

    @property
    def default_params(self) -> Params:
        return self._default

    def get(self, user_id: int) -> Params:
        """没有个性化参数就用默认权重 —— 这是常态，不是错误。"""
        row = self._by_user.get(user_id)
        if row is None:
            return self._default
        try:
            return Params(weights=row.weights)
        except Exception as exc:  # 权重被写坏了，宁可回退也不让用户学不了
            log.error("用户 %s 的权重非法，回退默认：%s", user_id, exc)
            return self._default

    def kind_of(self, user_id: int) -> str:
        return "personalized" if user_id in self._by_user else "universal"

    def put(self, user_id: int, weights: tuple[float, ...], version: str = "v1") -> UserParam:
        params = Params(weights=weights)  # 先用 Params 校验，非法直接抛
        row = UserParam(user_id=user_id, weights=tuple(float(w) for w in params.weights), version=version)
        self._by_user[user_id] = row
        log.info("写入个性化权重 user=%s version=%s", user_id, version)
        return row

    def delete(self, user_id: int) -> bool:
        return self._by_user.pop(user_id, None) is not None

    def count(self) -> int:
        return len(self._by_user)

    def reset(self) -> None:
        self._by_user.clear()
        self._candidates.clear()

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

    async def universal(self) -> tuple[Params, str]:
        return STORE.default_params, "v1"

    async def put(self, user_id: int, weights, version: str = "v1") -> UserParam:
        return STORE.put(user_id, tuple(weights), version)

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

    async def put(self, user_id: int, weights, version: str = "v1") -> UserParam:
        params = Params(weights=tuple(weights))  # 非法权重在这里就抛
        await db.execute(
            "INSERT INTO user_fsrs_models (user_id, weights, is_active, trained_at)"
            " VALUES ($1, $2::jsonb, true, now())"
            " ON CONFLICT (user_id) DO UPDATE"
            " SET weights = EXCLUDED.weights, is_active = true, trained_at = now()",
            user_id,
            json.dumps([float(w) for w in params.weights]),
        )
        row = UserParam(user_id=user_id, weights=tuple(float(w) for w in params.weights), version=version)
        log.info("写入个性化权重 user=%s（库）", user_id)
        return row

    async def delete(self, user_id: int) -> bool:
        status = await db.execute(
            "UPDATE user_fsrs_models SET is_active = false WHERE user_id = $1 AND is_active",
            user_id,
        )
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