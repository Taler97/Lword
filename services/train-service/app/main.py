"""train-service HTTP 入口：FSRS compute + 参数 + 离线模型导入。

边界（docs/core/07）：这里只算数，不碰用户的学习进度；
读写 learning_states 的唯一写者是 srs-service。所以本服务没有"复习"这个概念，
只有"给一个 (S,D,elapsed,rating)，还你 (S',D',interval)"。

路径与字段名以 docs/core/02-api-contract.md §5 为准：
  POST /train/fsrs/compute   GET /train/fsrs/params   POST /train/internal/models/import
"""

from __future__ import annotations

import logging
import math
import os
import uuid
from contextlib import asynccontextmanager
from datetime import datetime

from typing import Literal

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field, field_validator

from app import db as dbm
from app import auth
from app import fsrs
from app.store import STORE, ParamsUnavailableError, get_store, param_write_enabled

logging.basicConfig(level=os.environ.get("TRAIN_LOG_LEVEL", "INFO").upper())
log = logging.getLogger("train.main")


@asynccontextmanager
async def lifespan(_: FastAPI):
    # 有 TRAIN_DATABASE_URL 才连库；连不上不阻断启动（compute 仍可用默认权重）
    dsn = os.environ.get("TRAIN_DATABASE_URL", "").strip()
    if dsn:
        try:
            await dbm.init_pool(dsn)
        except Exception as exc:
            log.error("svc_train 连接失败，参数回退进程内实现：%s", exc)
    yield
    await get_store().close()


app = FastAPI(
    title="retain-the-word / train-service",
    description="FSRS-6 计算与个性化参数（唯一实现点，srs-service 只调用不重算）",
    version="0.1.0",
    lifespan=lifespan,
)

store = get_store()
app.state.auth_verifier = auth.verifier_from_env()


@app.middleware("http")
async def _service_auth(request: Request, call_next):
    """除健康/文档外，所有 /train/* 都需要 auth-service 的 service token。"""
    scope = auth.required_scope(request.method, request.url.path)
    if scope is None:
        return await call_next(request)
    verifier = getattr(request.app.state, "auth_verifier", None)
    if verifier is None:  # 仅测试通过 TRAIN_AUTH_DISABLED 显式关闭
        return await call_next(request)
    try:
        token = auth.bearer_token(request.headers.get("authorization"))
        claims = await verifier.verify(token, scope)
    except auth.AuthError as exc:
        return JSONResponse(
            status_code=exc.status_code,
            content={"code": exc.code, "message": exc.message, "data": None},
        )
    request.state.service_claims = claims
    return await call_next(request)

ERR_BAD_REQUEST = 10001
ERR_NOT_FOUND = 40001
ERR_FORBIDDEN = 40005
ERR_INTERNAL = 90001

RATING_NAMES = ("again", "hard", "good", "easy")


class ComputeRequest(BaseModel):
    user_id: int | str
    word_id: int | str | None = None
    rating: str | int = Field(description="again/hard/good/easy，或 1..4")
    hint_level: str = Field(default="none", description="仅留痕；覆盖规则由调用方先映射好")
    stability: float | None = Field(default=None, description="不传=新词首评")
    difficulty: float | None = None
    elapsed_days: int | None = Field(default=None, description="距上次复习天数，<0 按 0")
    reviewed_at: datetime | None = None


class CurveRequest(ComputeRequest):
    pass


class ComputeBatchItem(BaseModel):
    """One independent item in a batch; no choice=instant item is ever sent."""

    model_config = ConfigDict(extra="forbid")

    item_id: str = Field(min_length=1, max_length=200, description="调用方的不透明关联 id，批内唯一")
    word_id: int | str | None = None
    rating: Literal["again", "hard", "good", "easy"]
    hint_level: Literal["none", "l1", "l2", "l3"] = "none"
    stability: float | None = None
    difficulty: float | None = None
    elapsed_days: int | None = None
    reviewed_at: datetime | None = None

    @field_validator("item_id")
    @classmethod
    def _item_id_not_blank(cls, value: str) -> str:
        if not value.strip():
            raise ValueError("item_id 不能为空")
        return value

    @field_validator("stability", "difficulty")
    @classmethod
    def _finite_number(cls, value: float | None) -> float | None:
        if value is not None and not math.isfinite(value):
            raise ValueError("stability/difficulty 必须是有限数值")
        return value


class ComputeBatchRequest(BaseModel):
    """Batch compute: same semantics as single compute, at most one plan per call."""

    model_config = ConfigDict(extra="forbid")

    user_id: int | str
    items: list[ComputeBatchItem] = Field(min_length=1, max_length=50)


class ParamsRequest(BaseModel):
    weights: list[float] = Field(min_length=21, max_length=21, description="FSRS-6 的 21 个权重")
    version: str = "v1"
    review_count: int | None = Field(default=None, description="入队 training_tasks 用，可空")
    word_count: int | None = None
    span_days: int | None = None


class SwitchRequest(BaseModel):
    """模型切换入口（契约 §5，评审 #4）：personalized 启用候选，universal 回退。"""

    user_id: int | str
    kind: Literal["universal", "personalized"]


class ModelImportRequest(BaseModel):
    """离线 trainer 产出的候选模型（docs/core/02 §5.2）。只入库，不启用。"""

    user_id: int | str
    algorithm: str = "FSRS-6"
    weights: list[float] = Field(min_length=21, max_length=21)
    holdout_rmse: float
    baseline_rmse: float
    review_count: int
    word_count: int
    span_days: int
    data_until: datetime | None = None
    git_sha: str = ""
    trained_at: datetime | None = None


def ok(data) -> dict:
    return {"code": 0, "message": "ok", "data": data}


def bad(message: str, code: int = ERR_BAD_REQUEST) -> JSONResponse:
    return JSONResponse(status_code=400, content={"code": code, "message": message, "data": None})


def forbidden(message: str) -> JSONResponse:
    return JSONResponse(status_code=403, content={"code": ERR_FORBIDDEN, "message": message, "data": None})


def _grade_of(rating: str | int) -> int:
    """四档 → 1..4。字符串按契约，整数给内部调用方留一条路。"""
    if isinstance(rating, bool):
        raise fsrs.FSRSInputError(f"rating 非法：{rating!r}")
    if isinstance(rating, int):
        if 1 <= rating <= 4:
            return rating
        raise fsrs.FSRSInputError(f"rating 必须 1..4，实际 {rating}")
    if rating in RATING_NAMES:
        return RATING_NAMES.index(rating) + 1
    raise fsrs.FSRSInputError(f"rating 非法：{rating!r}，允许 {RATING_NAMES} 或 1..4")


def _user_id(value: int | str) -> int:
    if isinstance(value, bool):
        raise fsrs.FSRSInputError(f"user_id 非法：{value!r}")
    if isinstance(value, int):
        return value
    text = str(value).strip()
    if text.startswith("u_"):
        text = text[2:]
    if text.startswith("_"):
        text = text[1:]
    if not text.isdigit():
        raise fsrs.FSRSInputError(f"user_id 非法：{value!r}")
    return int(text)


@app.exception_handler(RequestValidationError)
async def _validation(request: Request, exc: RequestValidationError) -> JSONResponse:
    first = exc.errors()[0] if exc.errors() else {}
    loc = ".".join(str(p) for p in first.get("loc", []) if p != "body")
    return bad(f"参数校验失败：{loc} {first.get('msg', '')}".strip())


@app.exception_handler(Exception)
async def _unhandled(request: Request, exc: Exception) -> JSONResponse:
    log.exception("未处理异常 %s %s", request.method, request.url.path)
    return JSONResponse(
        status_code=500, content={"code": ERR_INTERNAL, "message": "服务内部错误", "data": None}
    )


@app.get("/healthz")
async def healthz() -> dict:
    return ok({"status": "ok", "service": "train-service", "personalized_users": await store.count()})


# ---------------------------------------------------------------------------
# FSRS 计算
# ---------------------------------------------------------------------------


@app.post("/train/fsrs/compute")
async def compute(body: ComputeRequest) -> dict:
    try:
        user_id = _user_id(body.user_id)
        grade = _grade_of(body.rating)
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))

    # 契约层面就钉死：复习调用必须带 elapsed_days，
    # 免得漏传后算法把它当 0 天，静默给出偏大的 S'。
    if body.stability is not None and body.elapsed_days is None:
        return bad("给了 stability 就必须给 elapsed_days")

    params = await store.get(user_id)
    try:
        result = fsrs.compute(
            stability=body.stability,
            difficulty=body.difficulty,
            elapsed_days=max(0, body.elapsed_days or 0) if body.elapsed_days is not None else None,
            rating=grade,
            params=params,
        )
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))

    return ok(
        {
            # 字段名按契约 §5.1 的 FSRSInterval
            "next_interval_days": result.interval,
            "new_stability": round(result.stability, 6),
            "new_difficulty": round(result.difficulty, 6),
            # 新词首评没有"回忆概率"可言，返回 null 而不是硬编 1.0
            "retrievability": None if body.stability is None else round(result.retrievability, 6),
            "model_kind": await store.kind_of(user_id),
            "params_version": await store.version_of(user_id),
        }
    )


@app.post("/train/fsrs/compute-batch")
async def compute_batch(body: ComputeBatchRequest) -> dict:
    """Compute one plan's pending attempts in one call.

    Parameters are loaded once per user and the same FSRS function is applied
    in request order. Any validation error rejects the whole batch; nothing is
    persisted here and callers can safely retry the same request.
    """
    try:
        user_id = _user_id(body.user_id)
        grades = [_grade_of(item.rating) for item in body.items]
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))

    seen: set[str] = set()
    for item in body.items:
        if item.item_id in seen:
            return bad(f"items 中 item_id 重复：{item.item_id}")
        seen.add(item.item_id)
        if item.stability is not None and item.elapsed_days is None:
            return bad("给了 stability 就必须给 elapsed_days")

    try:
        # One snapshot for params + metadata: no mixed reads across a switch, and
        # missing/corrupt parameter data fails closed instead of using defaults.
        params, model_kind, params_version = await store.snapshot(user_id)
    except ParamsUnavailableError as exc:
        log.error("compute-batch 参数不可用 user=%s: %s", user_id, exc)
        return JSONResponse(
            status_code=500,
            content={"code": ERR_INTERNAL, "message": "FSRS 参数不可用", "data": None},
        )
    results: list[dict] = []
    for item, grade in zip(body.items, grades):
        try:
            result = fsrs.compute(
                stability=item.stability,
                difficulty=item.difficulty,
                elapsed_days=max(0, item.elapsed_days or 0) if item.elapsed_days is not None else None,
                rating=grade,
                params=params,
            )
        except fsrs.FSRSInputError as exc:
            return bad(str(exc))
        results.append(
            {
                "item_id": item.item_id,
                "next_interval_days": result.interval,
                "new_stability": round(result.stability, 6),
                "new_difficulty": round(result.difficulty, 6),
                "retrievability": None if item.stability is None else round(result.retrievability, 6),
            }
        )
    return ok({"model_kind": model_kind, "params_version": params_version, "results": results})


@app.post("/train/fsrs/curve")
async def curve(body: CurveRequest) -> dict:
    """一次返回四档结果：前端做"选 easy 会推到几天后"的预演（契约外扩展）。"""
    try:
        user_id = _user_id(body.user_id)
        grade = _grade_of(body.rating)
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))

    params = await store.get(user_id)
    try:
        table = fsrs.compute_curve(
            stability=body.stability,
            difficulty=body.difficulty,
            elapsed_days=None if body.elapsed_days is None else max(0, body.elapsed_days),
            params=params,
        )
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))

    _ = grade
    return ok(
        {
            "model_kind": await store.kind_of(user_id),
            "by_rating": {
                str(g): {
                    "next_interval_days": iv.interval,
                    "new_stability": round(iv.stability, 6),
                    "new_difficulty": round(iv.difficulty, 6),
                    "retrievability": round(iv.retrievability, 6),
                }
                for g, iv in table.items()
            },
        }
    )


# ---------------------------------------------------------------------------
# 参数（通用冷参数 / 个性化覆盖）
# ---------------------------------------------------------------------------


@app.get("/train/fsrs/params")
async def universal_params() -> dict:
    """契约 §5：取当前通用冷参数。冷启动期 compute 全用它。"""
    params, version = await store.universal()
    return ok(
        {
            "algorithm": "FSRS-6",
            "weights": [round(w, 6) for w in params.weights],
            "desired_retention": params.desired_retention,
            "maximum_interval": params.maximum_interval,
            "version": version,
        }
    )


@app.get("/train/params/{user_id}")
async def get_params(user_id: str) -> dict:
    uid = _user_id(user_id)
    params = await store.get(uid)
    return ok(
        {
            "user_id": uid,
            "model_kind": await store.kind_of(uid),
            "weights": [round(w, 6) for w in params.weights],
            "desired_retention": params.desired_retention,
            "maximum_interval": params.maximum_interval,
        }
    )


@app.put("/train/params/{user_id}")
async def put_params(user_id: str, body: ParamsRequest) -> dict:
    """写个性化候选（契约外扩展）：入库不启用，同事务入队 training_tasks（评审 #3）。"""
    if not param_write_enabled():
        return forbidden("参数写入已被环境变量 TRAIN_PARAM_WRITE_ENABLED 关闭")
    uid = _user_id(user_id)
    try:
        row = await store.put(
            uid,
            tuple(body.weights),
            body.version,
            review_count=body.review_count,
            word_count=body.word_count,
            span_days=body.span_days,
        )
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))
    except (TypeError, ValueError) as exc:
        return bad(f"权重非法：{exc}")
    return ok(
        {
            "user_id": uid,
            "model_kind": "universal",
            "is_active": False,
            "version": row.version,
            "note": "已入库为候选参数并入队训练，未启用；启用走 POST /train/fsrs/model/switch",
        }
    )


@app.delete("/train/params/{user_id}")
async def delete_params(user_id: str) -> dict:
    if not param_write_enabled():
        return forbidden("参数写入已被环境变量 TRAIN_PARAM_WRITE_ENABLED 关闭")
    uid = _user_id(user_id)
    if not await store.delete(uid):
        return JSONResponse(
            status_code=404,
            content={"code": ERR_NOT_FOUND, "message": f"该用户没有个性化参数：{uid}", "data": None},
        )
    return ok({"user_id": uid, "model_kind": "universal"})


@app.post("/train/fsrs/model/switch")
async def switch_model(body: SwitchRequest) -> dict:
    """启用/回退用户模型（评审 #4）。入库 ≠ 启用，必须显式走这里。"""
    if not param_write_enabled():
        return forbidden("模型切换已被环境变量 TRAIN_PARAM_WRITE_ENABLED 关闭")
    try:
        uid = _user_id(body.user_id)
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))
    active = await store.switch(uid, body.kind)
    if active is None:
        return JSONResponse(
            status_code=404,
            content={
                "code": ERR_NOT_FOUND,
                "message": f"该用户没有可启用的个性化模型：{uid}",
                "data": None,
            },
        )
    return ok({"user_id": uid, "model_kind": body.kind, "is_active": active})


# ---------------------------------------------------------------------------
# 离线训练导入（P2）：只存候选，绝不启用
# ---------------------------------------------------------------------------


@app.post("/train/internal/models/import")
async def import_model(body: ModelImportRequest) -> dict:
    if not param_write_enabled():
        return forbidden("模型导入已被环境变量 TRAIN_PARAM_WRITE_ENABLED 关闭")
    uid = _user_id(body.user_id)
    try:
        params = fsrs.Params(weights=tuple(body.weights))
    except fsrs.FSRSInputError as exc:
        return bad(str(exc))
    model_id = uuid.uuid4().hex[:16]
    await store.import_candidate(
        model_id=model_id,
        user_id=uid,
        weights=params.weights,
        holdout_rmse=body.holdout_rmse,
        baseline_rmse=body.baseline_rmse,
        algorithm=body.algorithm,
        git_sha=body.git_sha,
        review_count=body.review_count,
        word_count=body.word_count,
        span_days=body.span_days,
        trained_at=body.trained_at,
    )
    worse = body.holdout_rmse > body.baseline_rmse
    log.info(
        "候选模型入库 model=%s user=%s holdout=%.4f baseline=%.4f",
        model_id, uid, body.holdout_rmse, body.baseline_rmse,
    )
    return ok(
        {
            "model_id": model_id,
            "user_id": uid,
            "is_active": False,
            # 契约 §5.2：比基线差也照样入库，但启用时会被拒
            "switchable": not worse,
            "note": "已入库为候选模型，未启用；启用需走 POST /train/fsrs/model/switch",
        }
    )


@app.get("/")
def root() -> dict:
    return ok({"service": "train-service", "docs": "/docs"})
