"""FastAPI entry point for stats-service P0 (today + learning curve).

P0 is read-only relative to svc_stats: one database connection is used only to
answer /readyz with SELECT 1.  Data comes from the existing SRS internal HTTP
APIs, never a cross-database query.
"""

from __future__ import annotations

import asyncio
import logging
import re
from collections.abc import Awaitable, Callable
from contextlib import asynccontextmanager
from datetime import datetime, timedelta, timezone
from typing import Any

import httpx
from fastapi import Depends, FastAPI, Header, Request
from fastapi.exceptions import RequestValidationError
from fastapi.responses import JSONResponse
from starlette.exceptions import HTTPException as StarletteHTTPException

from app import aggregate, auth
from app.config import Settings
from app.errors import ApiError, error_body, ok
from app.service_token import ServiceTokenProvider
from app.srs import SrsClient


def _utc_text(value: datetime) -> str:
    value = value.astimezone(timezone.utc)
    return value.strftime("%Y-%m-%dT%H:%M:%S.") + f"{value.microsecond // 1000:03d}Z"


def _make_db_ping(database_url: str, timeout_ms: int) -> Callable[[], Awaitable[None]]:
    async def ping() -> None:
        connection = None
        timeout_s = timeout_ms / 1000.0
        try:
            import asyncpg

            connection = await asyncio.wait_for(
                asyncpg.connect(database_url, timeout=timeout_s), timeout=timeout_s
            )
            value = await asyncio.wait_for(connection.fetchval("SELECT 1"), timeout=timeout_s)
            if value != 1:
                raise RuntimeError("SELECT 1 returned an unexpected value")
        except Exception as exc:
            raise ApiError(503, 90002, "svc_stats 数据库不可用") from exc
        finally:
            if connection is not None:
                try:
                    await connection.close()
                except Exception:
                    pass

    return ping


def create_app(
    settings: Settings | None = None,
    *,
    verifier: auth.JwksVerifier | None = None,
    srs_client: SrsClient | None = None,
    db_ping: Callable[[], Awaitable[None]] | None = None,
    now: Callable[[], datetime] | None = None,
) -> FastAPI:
    settings = settings or Settings.from_env()
    logger = logging.getLogger("stats-service")
    logging.basicConfig(level=getattr(logging, settings.log_level, logging.INFO))

    owned_http: httpx.AsyncClient | None = None
    if verifier is None:
        verifier = auth.JwksVerifier(
            settings.auth_jwks_url,
            settings.auth_issuer,
            settings.auth_audience,
        )
    if srs_client is None:
        owned_http = httpx.AsyncClient(timeout=httpx.Timeout(settings.http_timeout_ms / 1000.0))
        tokens = ServiceTokenProvider(
            auth_service_url=settings.auth_service_url,
            client_id=settings.service_client_id,
            client_secret=settings.service_client_secret,
            http_client=owned_http,
        )
        srs_client = SrsClient(settings.srs_service_url, tokens, owned_http)
    if db_ping is None:
        db_ping = _make_db_ping(settings.database_url, settings.db_timeout_ms)
    if now is None:
        now = lambda: datetime.now(timezone.utc)

    @asynccontextmanager
    async def lifespan(_app: FastAPI):
        try:
            yield
        finally:
            if owned_http is not None:
                await owned_http.aclose()

    app = FastAPI(title="stats-service", version="0.1.0", lifespan=lifespan)
    app.state.settings = settings
    app.state.verifier = verifier
    app.state.srs_client = srs_client
    app.state.db_ping = db_ping
    app.state.now = now
    app.state.logger = logger

    @app.exception_handler(ApiError)
    async def api_error_handler(_request: Request, exc: ApiError) -> JSONResponse:
        return JSONResponse(status_code=exc.status_code, content=error_body(exc.code, exc.message))

    @app.exception_handler(RequestValidationError)
    async def validation_error_handler(_request: Request, _exc: RequestValidationError) -> JSONResponse:
        return JSONResponse(status_code=400, content=error_body(10001, "请求参数无效"))

    @app.exception_handler(StarletteHTTPException)
    async def http_error_handler(_request: Request, exc: StarletteHTTPException) -> JSONResponse:
        if exc.status_code == 404:
            code, message = 40401, "route not found"
        elif exc.status_code == 405:
            code, message = 10001, "method not allowed"
        else:
            code = 10001 if 400 <= exc.status_code < 500 else 90001
            message = str(exc.detail) if exc.detail else "request failed"
        return JSONResponse(
            status_code=exc.status_code,
            content=error_body(code, message),
            headers=getattr(exc, "headers", None),
        )

    @app.exception_handler(Exception)
    async def unexpected_error_handler(_request: Request, exc: Exception) -> JSONResponse:
        logger.exception("unhandled stats-service error", exc_info=exc)
        return JSONResponse(status_code=500, content=error_body(90001, "服务内部错误"))

    async def require_user(
        request: Request, authorization: str | None = Header(default=None)
    ) -> int:
        token = auth.bearer_token(authorization)
        return await request.app.state.verifier.verify(token)

    def reject_query(request: Request, path: str) -> None:
        if list(request.query_params.keys()):
            raise ApiError(400, 10001, f"{path} 不接受 query 参数")

    def parse_days(request: Request) -> int:
        query = request.query_params
        for key in query.keys():
            if key != "days":
                raise ApiError(400, 10001, f"未知 query 参数：{key}")
        values = query.getlist("days")
        if not values:
            return 30
        if len(values) != 1:
            raise ApiError(400, 10001, "days 只能传一个")
        raw = values[0]
        if re.fullmatch(r"[0-9]+", raw) is None:
            raise ApiError(400, 10001, "days 必须是 1–365 的整数")
        try:
            days = int(raw)
        except ValueError as exc:  # Python's integer-string digit limit
            raise ApiError(400, 10001, "days 必须是 1–365 的整数") from exc
        if not 1 <= days <= 365:
            raise ApiError(400, 10001, "days 必须是 1–365 的整数")
        return days

    def computed_at_for(request: Request) -> datetime:
        value = request.app.state.now()
        if value.tzinfo is None:
            value = value.replace(tzinfo=timezone.utc)
        return aggregate.to_utc_ms(value)

    def timezone_for(request: Request):
        settings_ = request.app.state.settings
        return aggregate.resolve_timezone(request.headers.get("x-user-tz"), settings_.default_tz)

    async def load_snapshot(request: Request, user_id: int, computed_at: datetime):
        client = request.app.state.srs_client
        attempts = await client.export_study_attempts(user_id, computed_at)
        # Graded attempt history can outlive the current FSRS state: a pending
        # first recall has no user_words row yet, and a word later marked 秒了
        # has its state cleared. states/batch returns only words that currently
        # have a state; legitimate omissions contribute to no mastery bucket.
        word_ids = sorted(
            {
                attempt.word_id
                for attempt in attempts
                if attempt.stage in ("review", "first_recall")
            }
        )
        states = await client.get_states(user_id, word_ids) if word_ids else []
        return attempts, states

    @app.get("/healthz")
    async def healthz() -> dict[str, Any]:
        return ok({"service": "stats-service", "status": "ok"})

    @app.get("/readyz")
    async def readyz(request: Request) -> dict[str, Any]:
        try:
            await request.app.state.db_ping()
        except ApiError:
            raise
        except Exception as exc:
            raise ApiError(503, 90002, "svc_stats 数据库不可用") from exc
        return ok({"status": "ready", "db": "up"})

    @app.get("/stats/today")
    async def stats_today(
        request: Request, user_id: int = Depends(require_user)
    ) -> dict[str, Any]:
        reject_query(request, "/stats/today")
        computed_at = computed_at_for(request)
        tz = timezone_for(request)
        attempts, states = await load_snapshot(request, user_id, computed_at)
        summary = aggregate.build_study_summary(attempts, tz)
        today = computed_at.astimezone(tz).date()
        distribution, mastered_count = aggregate.mastery_distribution(states)
        metrics = aggregate.day_metrics(summary, today)
        return ok(
            {
                "date": today.isoformat(),
                "timezone": tz.key,
                "new_learned": metrics["new_learned"],
                "reviewed_count": metrics["reviewed_count"],
                "correct_rate": metrics["correct_rate"],
                "streak_days": aggregate.current_streak(summary.active_dates, today),
                "mastered_count": mastered_count,
                "computed_at": _utc_text(computed_at),
            }
        )

    @app.get("/stats/learning/curve")
    async def stats_learning_curve(
        request: Request, user_id: int = Depends(require_user)
    ) -> dict[str, Any]:
        days = parse_days(request)
        computed_at = computed_at_for(request)
        tz = timezone_for(request)
        attempts, states = await load_snapshot(request, user_id, computed_at)
        summary = aggregate.build_study_summary(attempts, tz)
        today = computed_at.astimezone(tz).date()
        start = today - timedelta(days=days - 1)
        points = []
        for offset in range(days):
            day = start + timedelta(days=offset)
            metrics = aggregate.day_metrics(summary, day)
            points.append(
                {
                    "date": day.isoformat(),
                    "new_learned": metrics["new_learned"],
                    "reviewed_count": metrics["reviewed_count"],
                    "correct_rate": metrics["correct_rate"],
                }
            )
        distribution, _ = aggregate.mastery_distribution(states)
        return ok(
            {
                "from": start.isoformat(),
                "to": today.isoformat(),
                "timezone": tz.key,
                "points": points,
                "mastery_distribution": distribution,
                "computed_at": _utc_text(computed_at),
            }
        )

    return app


app = create_app()
