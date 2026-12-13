"""HTTP 层：只做「拆请求 → 调 service → 装信封」，业务逻辑不放这里（与 srs-service 同一分层）。"""

from __future__ import annotations

from typing import Any

from fastapi import APIRouter, Depends, Header, Request

from app import db, service
from app.config import get_settings as load_settings
from app.errors import ERR_FORBIDDEN, ERR_UNAUTHORIZED, ApiError
from app.schemas import LoginRequest, RegisterRequest, SettingsPatch
from app.security import decode_token

router = APIRouter()


def ok(data: Any = None) -> dict:
    return {"code": 0, "message": "ok", "data": data}


def _repo(request: Request):
    return request.app.state.repo


async def current_user(
    request: Request,
    authorization: str | None = Header(default=None),
    x_user_id: str | None = Header(default=None),
) -> dict:
    """解析身份。为了本地联调保留 `USER_INSECURE_DEV_AUTH=true` 时的 X-User-Id 直通。"""
    s = load_settings()
    if s.insecure_dev_auth and x_user_id:
        return {"id": int(x_user_id)}
    if not authorization or not authorization.lower().startswith("bearer "):
        raise ApiError(ERR_UNAUTHORIZED, "缺少 Authorization: Bearer <token>", 401)
    payload = decode_token(authorization.split(" ", 1)[1].strip(), s.jwt_secret)
    try:
        return {"id": int(str(payload.get("sub")))}
    except (TypeError, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 的 sub 非法", 401) from None


async def _check_internal(x_service: str | None, x_internal_token: str | None) -> None:
    """内部接口：必须有 X-Service；配置了 USER_INTERNAL_TOKEN 时还要对齐口令。"""
    s = load_settings()
    if not x_service:
        raise ApiError(ERR_FORBIDDEN, "缺少 X-Service 头", 403)
    if s.internal_token and x_internal_token != s.internal_token:
        raise ApiError(ERR_FORBIDDEN, "内部口令不正确", 403)


@router.get("/healthz")
async def healthz() -> dict:
    return ok({"status": "ok", "db": db.is_ready(), "service": "user-service"})


@router.post("/auth/register")
async def register(request: Request, body: RegisterRequest) -> dict:
    data = await service.register(_repo(request), email=body.email, password=body.password, nickname=body.nickname)
    return ok(data)


@router.post("/auth/login")
async def login(request: Request, body: LoginRequest) -> dict:
    return ok(await service.login(_repo(request), email=body.email, password=body.password))


@router.get("/me")
async def me(request: Request, identity: dict = Depends(current_user)) -> dict:
    return ok(await service.me(_repo(request), identity["id"]))


@router.get("/me/settings")
async def get_my_settings(request: Request, identity: dict = Depends(current_user)) -> dict:
    return ok(await service.user_settings(_repo(request), identity["id"]))


@router.put("/me/settings")
async def update_settings(request: Request, body: SettingsPatch, identity: dict = Depends(current_user)) -> dict:
    data = await service.update_settings(_repo(request), identity["id"], body.model_dump(exclude_unset=True))
    return ok(data)


@router.get("/me/fsrs-model-status")
async def fsrs_model_status(request: Request, identity: dict = Depends(current_user)) -> dict:
    return ok(await service.fsrs_model_status(_repo(request), identity["id"]))


@router.post("/internal/auth/verify")
async def internal_verify(
    request: Request,
    body: dict,
    x_service: str | None = Header(default=None),
    x_internal_token: str | None = Header(default=None),
) -> dict:
    await _check_internal(x_service, x_internal_token)
    token = str((body or {}).get("token") or "").strip()
    if not token:
        raise ApiError(ERR_UNAUTHORIZED, "缺少 token", 401)
    return ok(await service.verify_token(_repo(request), token))


@router.get("/internal/settings/{user_id}")
async def internal_settings(
    request: Request,
    user_id: int,
    x_service: str | None = Header(default=None),
    x_internal_token: str | None = Header(default=None),
) -> dict:
    await _check_internal(x_service, x_internal_token)
    return ok(await service.internal_settings(_repo(request), user_id))
