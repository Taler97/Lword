"""进程入口：装配路由、异常出口、连接池生命周期。"""

from __future__ import annotations

import logging
from contextlib import asynccontextmanager

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse

from app import tzctx
from app.api import api_error_handler, router, unhandled_exception_handler
from app.config import get_settings
from app.db import close_pool, init_pool
from app.errors import ERR_BAD_REQUEST, ApiError

log = logging.getLogger("srs.main")


@asynccontextmanager
async def lifespan(_: FastAPI):
    settings = get_settings()
    logging.basicConfig(
        level=settings.log_level.upper(),
        format="%(asctime)s %(levelname)s %(name)s %(message)s",
    )
    await init_pool()
    log.info("srs-service 启动，数据库连接池就绪")
    try:
        yield
    finally:
        await close_pool()
        log.info("srs-service 退出，连接池已关闭")


app = FastAPI(
    title="retain-the-word / srs-service",
    description="学习与复习主流程（抽词、新词、四档复习、今日任务、生词本）",
    version="0.1.0",
    lifespan=lifespan,
)

app.include_router(router)


@app.middleware("http")
async def _bind_user_tz(request: Request, call_next):
    """把 `X-User-TZ` 绑到本次请求的 ContextVar 上（D-2），不传就回落默认时区。"""
    tzctx.set_user_tz(request.headers.get("x-user-tz"))
    return await call_next(request)


async def validation_error_handler(request: Request, exc: RequestValidationError) -> JSONResponse:
    """把 FastAPI 的 422 统一成 docs/02 的信封，别让前端同时面对两套错误格式。"""
    first = exc.errors()[0] if exc.errors() else {}
    loc = ".".join(str(p) for p in first.get("loc", []) if p != "body")
    message = f"参数校验失败：{loc} {first.get('msg', '')}".strip()
    return JSONResponse(
        status_code=400,
        content={"code": ERR_BAD_REQUEST, "message": message, "data": None},
    )


app.add_exception_handler(ApiError, api_error_handler)
app.add_exception_handler(RequestValidationError, validation_error_handler)
app.add_exception_handler(Exception, unhandled_exception_handler)


@app.get("/")
async def root() -> dict:
    return {"code": 0, "message": "ok", "data": {"service": "srs-service", "docs": "/docs"}}