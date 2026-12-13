"""HTTP 层：只做参数校验、鉴权、调用 service、包信封。

路由里故意不出现任何业务分支——看到 if 就说明这行代码应该搬回 service。
路径以 docs/02-api-contract.md §4 为准；本服务自己的增补（D-7/D-9）记录在 docs/08。
"""

from __future__ import annotations

import logging
from datetime import datetime

from fastapi import APIRouter, Depends, Header, Query, Request
from fastapi.responses import JSONResponse

from app import db, service
from app.auth import Identity, get_identity
from app.config import get_settings
from app.errors import ERR_FORBIDDEN, ERR_INTERNAL, ApiError, ok
from app.schemas import (
    BatchStatesRequest,
    DrawRequest,
    NewWordSubmitRequest,
    NotebookAddRequest,
    ReviewSubmitRequest,
    clamp_page,
    parse_id,
    rating_of,
)

log = logging.getLogger("srs.api")

router = APIRouter()


# ---------------------------------------------------------------------------
# 健康检查（不要鉴权：容器探针会打这里）
# ---------------------------------------------------------------------------


@router.get("/healthz")
async def healthz() -> dict:
    """存活探针：进程活着就 200，不因为数据库不可用而被反复重启。"""
    return ok({"status": "ok", "service": "srs-service", "db": db.is_ready()})


@router.get("/readyz")
async def readyz() -> JSONResponse:
    """就绪探针：数据库没连上就别把流量导进来。"""
    if not db.is_ready():
        return JSONResponse(
            status_code=503,
            content={"code": ERR_INTERNAL, "message": "数据库未就绪", "data": None},
        )
    return JSONResponse(status_code=200, content=ok({"status": "ready"}))


# ---------------------------------------------------------------------------
# 词书
# ---------------------------------------------------------------------------


@router.get("/srs/books")
async def books(
    category: str | None = Query(default=None), user: Identity = Depends(get_identity)
):
    return ok(await service.list_books(user.user_id, category))


@router.get("/srs/books/{book_id}")
async def book_detail(book_id: str, ident: Identity = Depends(get_identity)):
    return ok(await service.book_detail(ident.user_id, parse_id(book_id, field="book_id")))


@router.post("/srs/books/{book_id}/join")
async def join_book(book_id: str, ident: Identity = Depends(get_identity)):
    return ok(await service.join_book(ident.user_id, parse_id(book_id, field="book_id")))


# ---------------------------------------------------------------------------
# 抽词 / 今日任务 / 跳过
# ---------------------------------------------------------------------------


@router.post("/srs/draw")
async def draw(body: DrawRequest | None = None, ident: Identity = Depends(get_identity)):
    book_id = body.book_id if body else None
    return ok(
        await service.draw_today(
            ident.user_id,
            book_id=None if book_id is None else parse_id(book_id, field="book_id"),
        )
    )


@router.get("/srs/today")
async def today(ident: Identity = Depends(get_identity)):
    return ok(await service.today(ident.user_id))


@router.post("/srs/skip/{word_id}")
async def skip(word_id: str, ident: Identity = Depends(get_identity)):
    # 跳过按 (用户, 当天抽词) 记账，不要求会话还活着（D-3）
    return ok(await service.skip_word(ident.user_id, parse_id(word_id, field="word_id")))


# ---------------------------------------------------------------------------
# 会话（新词 / 复习共用一个容器）
# ---------------------------------------------------------------------------


@router.get("/srs/session/new")
async def session_new(
    session_id: str | None = Query(default=None), ident: Identity = Depends(get_identity)
):
    """不带 session_id 开新会话；带上就是断点续学。"""
    return ok(await service.session_flow(ident.user_id, "new", session_id))


@router.get("/srs/session/review")
async def session_review(
    session_id: str | None = Query(default=None), ident: Identity = Depends(get_identity)
):
    return ok(await service.session_flow(ident.user_id, "review", session_id))


@router.post("/srs/session/new/submit")
async def submit_new_word(body: NewWordSubmitRequest, ident: Identity = Depends(get_identity)):
    return ok(
        await service.submit_new_word(
            ident.user_id,
            body.session_id,
            parse_id(body.word_id, field="word_id"),
            body.self_eval,
        )
    )


@router.post("/srs/session/review/submit")
async def submit_review(body: ReviewSubmitRequest, ident: Identity = Depends(get_identity)):
    return ok(
        await service.submit_review(
            ident.user_id,
            body.session_id,
            parse_id(body.word_id, field="word_id"),
            rating_of(body.rating),
            body.hint_level,
        )
    )


# ---------------------------------------------------------------------------
# 状态 / 续航 / 生词本
# ---------------------------------------------------------------------------


@router.get("/srs/state/{word_id}")
async def state(word_id: str, ident: Identity = Depends(get_identity)):
    return ok(await service.state_view(ident.user_id, parse_id(word_id, field="word_id")))


@router.get("/srs/streak")
async def streak(ident: Identity = Depends(get_identity)):
    return ok(await service.streak_view(ident.user_id))


@router.get("/srs/notebook")
async def notebook(
    source: str | None = Query(default=None),
    page: int = Query(default=1),
    page_size: int = Query(default=20),
    ident: Identity = Depends(get_identity),
):
    p, ps = clamp_page(page, page_size)
    return ok(await service.notebook_list(ident.user_id, p, ps, source))


@router.post("/srs/notebook/add")
async def notebook_add(body: NotebookAddRequest, ident: Identity = Depends(get_identity)):
    return ok(
        await service.notebook_add(
            ident.user_id, parse_id(body.word_id, field="word_id"), body.source
        )
    )


@router.delete("/srs/notebook/{word_id}")
async def notebook_remove(word_id: str, ident: Identity = Depends(get_identity)):
    return ok(await service.notebook_remove(ident.user_id, parse_id(word_id, field="word_id")))


# ---------------------------------------------------------------------------
# 内部接口（服务间调用）：共用 X-Internal-Token，不走用户 JWT
# ---------------------------------------------------------------------------


def _check_internal(token: str | None) -> None:
    expected = get_settings().internal_token
    if expected and token != expected:
        raise ApiError(ERR_FORBIDDEN, "内部接口鉴权失败")


@router.post("/srs/internal/states/batch")
async def internal_states_batch(
    body: BatchStatesRequest, x_internal_token: str | None = Header(default=None)
):
    _check_internal(x_internal_token)
    return ok(
        await service.internal_states_batch(
            parse_id(body.user_id, field="user_id"),
            [parse_id(w, field="word_id") for w in body.word_ids],
        )
    )


@router.get("/srs/internal/states/{user_id}")
async def internal_states(
    user_id: str,
    page: int = Query(default=1),
    page_size: int = Query(default=500),
    x_internal_token: str | None = Header(default=None),
):
    """已废弃（D-7）：只给老调用方留一条命，新代码用 batch。"""
    _check_internal(x_internal_token)
    return ok(
        await service.internal_states_page(
            parse_id(user_id, field="user_id"), page, page_size
        )
    )


@router.get("/srs/internal/reviews/export")
async def internal_reviews_export(
    user_id: str,
    since: datetime,
    until: datetime | None = Query(default=None),
    page: int = Query(default=1),
    page_size: int = Query(default=1000),
    x_internal_token: str | None = Header(default=None),
):
    _check_internal(x_internal_token)
    return ok(
        await service.internal_reviews(
            parse_id(user_id, field="user_id"), since, until, page, page_size
        )
    )


# ---------------------------------------------------------------------------
# 统一异常出口：任何未捕获异常都不许把 500 原文漏给前端
# ---------------------------------------------------------------------------


async def unhandled_exception_handler(request: Request, exc: Exception) -> JSONResponse:
    log.exception("未处理异常 %s %s", request.method, request.url.path)
    return JSONResponse(
        status_code=500,
        content={"code": ERR_INTERNAL, "message": "服务内部错误", "data": None},
    )


async def api_error_handler(request: Request, exc: ApiError) -> JSONResponse:
    return JSONResponse(
        status_code=exc.http_status,
        content={"code": exc.code, "message": exc.message, "data": None},
    )