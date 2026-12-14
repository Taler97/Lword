"""业务编排：注册 / 登录 / 资料 / 设置 / 内部验签。不写 SQL（交给 repo）。"""

from __future__ import annotations

from typing import Any

from app.config import get_settings
from app.errors import ERR_CONFLICT, ERR_NOT_FOUND, ERR_UNAUTHORIZED, ApiError
from app.schemas import iso, settings_payload
from app.security import create_token, decode_token, hash_password, verify_password


def public_user(row: dict) -> dict:
    return {
        "user_id": row["user_uid"],
        "email": row["email"],
        "nickname": row.get("nickname"),
        "created_at": iso(row.get("created_at")),
    }


def _issue(row: dict) -> dict:
    s = get_settings()
    token = create_token(int(row["id"]), s.jwt_secret, s.token_ttl_hours)
    return {"token": token, "token_type": "Bearer", "expires_in": s.token_ttl_hours * 3600, "user": public_user(row)}


async def register(repo, *, email: str, password: str, nickname: str | None) -> dict:
    if await repo.by_email(email):
        raise ApiError(ERR_CONFLICT, "邮箱已注册", 409)
    row = await repo.create_user(email, hash_password(password), nickname)
    return _issue(row)


async def login(repo, *, email: str, password: str) -> dict:
    row = await repo.by_email(email.strip().lower())
    # 不区分「用户不存在」和「密码错」，避免枚举邮箱
    if not row or not verify_password(row["password_hash"], password):
        raise ApiError(ERR_UNAUTHORIZED, "邮箱或密码错误", 401)
    return _issue(row)


async def me(repo, user_id: int) -> dict:
    row = await repo.by_id(user_id)
    if not row:
        raise ApiError(ERR_NOT_FOUND, "用户不存在", 404)
    return public_user(row)


async def user_settings(repo, user_id: int) -> dict:
    row = await repo.settings(user_id)
    if not row:
        raise ApiError(ERR_NOT_FOUND, "用户设置不存在", 404)
    return settings_payload(row)


async def update_settings(repo, user_id: int, patch: dict[str, Any]) -> dict:
    row = await repo.settings(user_id)
    if not row:
        raise ApiError(ERR_NOT_FOUND, "用户设置不存在", 404)
    cleaned = {k: v for k, v in patch.items() if v is not None}
    return settings_payload(await repo.update_settings(user_id, cleaned))


async def fsrs_model_status(repo, user_id: int) -> dict:
    """当前模型 + 训练进度。

    P2 之前：训练是离线的（docs/07），本服务只回设置里的模型档位；
    `training.status` 固定 `not_started`，等训练管线接上再改。
    """
    row = await repo.settings(user_id)
    if not row:
        raise ApiError(ERR_NOT_FOUND, "用户设置不存在", 404)
    return {
        "model_kind": row["fsrs_model_kind"],
        "training": {"status": "not_started", "params_version": None},
    }


async def verify_token(repo, token: str) -> dict:
    """内部接口：校验 token 并确认用户仍存在（供其他服务兜底校验）。"""
    s = get_settings()
    payload = decode_token(token, s.jwt_secret)
    sub = payload.get("sub")
    try:
        user_id = int(str(sub))
    except (TypeError, ValueError):
        raise ApiError(ERR_UNAUTHORIZED, "token 的 sub 非法", 401) from None
    row = await repo.by_id(user_id)
    if not row:
        raise ApiError(ERR_UNAUTHORIZED, "token 对应用户不存在", 401)
    return {"user_id": row["id"], "user_uid": row["user_uid"]}


async def internal_settings(repo, user_id: int) -> dict:
    row = await repo.settings(user_id)
    if not row:
        raise ApiError(ERR_NOT_FOUND, "用户设置不存在", 404)
    return settings_payload(row)
