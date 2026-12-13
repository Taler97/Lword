"""user-service 入口：lifespan 管连接池，注册路由与异常处理器。

启动示例（本机）：
    USER_DATABASE_URL=postgresql://svc_user:devpass2026@127.0.0.1:5432/svc_user \\
    USER_JWT_SECRET=dev-only-change-me \\
    python -m uvicorn app.main:app --port 8002
"""

from __future__ import annotations

import logging

from fastapi import FastAPI, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse

from app import db
from app.api import router
from app.config import get_settings
from app.errors import ERR_BAD_REQUEST, ERR_INTERNAL, ApiError

log = logging.getLogger("user")


def create_app() -> FastAPI:
    settings = get_settings()
    logging.basicConfig(level=getattr(logging, settings.log_level.upper(), logging.INFO))

    app = FastAPI(title="retain-the-word · user-service", version="0.1.0")

    @app.on_event("startup")
    async def _startup() -> None:
        if settings.database_url:
            await db.init_pool(settings.database_url)
        else:
            log.warning("USER_DATABASE_URL 未配置：只提供内存外的 500（联调请配上）")
        from app.repo import REPO

        app.state.repo = REPO

    @app.on_event("shutdown")
    async def _shutdown() -> None:
        await db.close_pool()

    @app.exception_handler(ApiError)
    async def _api_error(request: Request, exc: ApiError) -> JSONResponse:
        return JSONResponse(
            status_code=exc.http_status, content={"code": exc.code, "message": exc.message, "data": None}
        )

    @app.exception_handler(RequestValidationError)
    async def _validation(request: Request, exc: RequestValidationError) -> JSONResponse:
        first = (exc.errors() or [{}])[0]
        msg = first.get("msg", "参数错误")
        loc = ".".join(str(p) for p in first.get("loc", []) if p not in ("body", "query"))
        return JSONResponse(
            status_code=400,
            content={"code": ERR_BAD_REQUEST, "message": f"{loc}: {msg}" if loc else msg, "data": None},
        )

    @app.exception_handler(Exception)
    async def _unhandled(request: Request, exc: Exception) -> JSONResponse:
        log.exception("未处理异常 %s %s", request.method, request.url.path)
        return JSONResponse(
            status_code=500, content={"code": ERR_INTERNAL, "message": "服务内部错误", "data": None}
        )

    app.include_router(router, prefix="/users")

    @app.get("/")
    async def root() -> dict:
        return {"service": "user-service", "docs": "/docs", "health": "/users/healthz"}

    return app


app = create_app()
