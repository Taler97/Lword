"""内存版 UserRepo：接口与 app.repo.UserRepo 一致，方便不连库跑接口测试。"""

from __future__ import annotations

from datetime import datetime, timezone
from typing import Any

from app.repo import SETTING_COLUMNS


class FakeRepo:
    def __init__(self) -> None:
        self.users: dict[int, dict] = {}
        self.settings_rows: dict[int, dict] = {}
        self._seq = 0

    def _now(self) -> datetime:
        return datetime.now(timezone.utc).replace(tzinfo=None)

    async def create_user(self, email: str, password_hash: str, nickname: str | None) -> dict:
        self._seq += 1
        user_id = self._seq
        uid = f"u_{user_id:06d}"
        self.users[user_id] = {
            "id": user_id,
            "user_uid": uid,
            "email": email,
            "password_hash": password_hash,
            "nickname": nickname,
            "created_at": self._now(),
        }
        self.settings_rows[user_id] = {
            "id": user_id,
            "user_id": user_id,
            "daily_new_words": 20,
            "current_book_id": None,
            "auto_popup_discern": True,
            "hint_enabled": True,
            "fsrs_model_kind": "universal",
            "updated_at": self._now(),
        }
        return dict(self.users[user_id])

    async def by_email(self, email: str) -> dict | None:
        for row in self.users.values():
            if row["email"] == email:
                return dict(row)
        return None

    async def by_id(self, user_id: int) -> dict | None:
        row = self.users.get(user_id)
        return dict(row) if row else None

    async def settings(self, user_id: int) -> dict | None:
        row = self.settings_rows.get(user_id)
        return dict(row) if row else None

    async def update_settings(self, user_id: int, patch: dict[str, Any]) -> dict:
        row = self.settings_rows[user_id]
        for key in SETTING_COLUMNS:
            if key in patch:
                row[key] = patch[key]
        row["updated_at"] = self._now()
        return dict(row)
