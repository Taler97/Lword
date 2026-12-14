"""请求体 / 内部类型。响应统一走 api.envelope（code/message/data）。"""

from __future__ import annotations

import re
from datetime import datetime, timezone
from typing import Literal

from pydantic import BaseModel, Field, field_validator

_EMAIL_RE = re.compile(r"^[^@\s]+@[^@\s]+\.[^@\s]+$")


class RegisterRequest(BaseModel):
    email: str = Field(min_length=3, max_length=128)
    password: str = Field(min_length=6, max_length=128)
    nickname: str | None = Field(default=None, max_length=64)

    @field_validator("email")
    @classmethod
    def _email(cls, value: str) -> str:
        value = value.strip().lower()
        if not _EMAIL_RE.match(value):
            raise ValueError("邮箱格式不正确")
        return value


class LoginRequest(BaseModel):
    email: str
    password: str


class SettingsPatch(BaseModel):
    daily_new_words: int | None = Field(default=None, ge=5, le=50)
    current_book_id: int | None = None
    auto_popup_discern: bool | None = None
    hint_enabled: bool | None = None
    fsrs_model_kind: Literal["universal", "personalized"] | None = None


def iso(value: datetime | None) -> str | None:
    """库里是 naive UTC（timestamp without time zone），序列化成带 Z 的 ISO 8601。"""
    if value is None:
        return None
    if value.tzinfo is not None:
        value = value.astimezone(timezone.utc).replace(tzinfo=None)
    return value.isoformat(timespec="milliseconds") + "Z"


def settings_payload(row: dict) -> dict:
    return {
        "daily_new_words": row["daily_new_words"],
        "current_book_id": row["current_book_id"],
        "auto_popup_discern": row["auto_popup_discern"],
        "hint_enabled": row["hint_enabled"],
        "fsrs_model_kind": row["fsrs_model_kind"],
        "updated_at": iso(row.get("updated_at")),
    }
