"""数据访问层：SQL 只出现在这里，service 不写 SQL。

表来自 `db/baseline/01-svc_user.sql`：
  users(id, user_uid, email, password_hash, nickname, created_at, updated_at)
  user_settings(id, user_id UNIQUE, daily_new_words, current_book_id, auto_popup_discern, hint_enabled, fsrs_model_kind, ...)
"""

from __future__ import annotations

import uuid
from typing import Any

from app import db

# 允许 PUT /me/settings 改的列（白名单；不在这里的键直接忽略）
SETTING_COLUMNS = ("daily_new_words", "current_book_id", "auto_popup_discern", "hint_enabled", "fsrs_model_kind")


class UserRepo:
    async def create_user(self, email: str, password_hash: str, nickname: str | None) -> dict:
        """建用户 + 默认设置（同一事务）；uid 在拿到 id 后再回填。"""
        async with db.transaction() as conn:
            # user_uid 是 NOT NULL + UNIQUE，但对外 ID 依赖自增 id，所以先插哨兵再回填
            sentinel = f"t{uuid.uuid4().hex[:16]}"
            row = await conn.fetchrow(
                """INSERT INTO users (user_uid, email, password_hash, nickname)
                   VALUES ($1, $2, $3, $4) RETURNING id""",
                sentinel,
                email,
                password_hash,
                nickname,
            )
            user_id = int(row["id"])
            uid = f"u_{user_id:06d}"
            await conn.execute("UPDATE users SET user_uid = $2 WHERE id = $1", user_id, uid)
            await conn.execute("INSERT INTO user_settings (user_id) VALUES ($1)", user_id)
            found = await conn.fetchrow(
                """SELECT id, user_uid, email, nickname, created_at FROM users WHERE id = $1""",
                user_id,
            )
        return dict(found)

    async def by_email(self, email: str) -> dict | None:
        row = await db.fetch_one(
            "SELECT id, user_uid, email, password_hash, nickname FROM users WHERE email = $1", email
        )
        return dict(row) if row else None

    async def by_id(self, user_id: int) -> dict | None:
        row = await db.fetch_one(
            "SELECT id, user_uid, email, nickname, created_at FROM users WHERE id = $1", user_id
        )
        return dict(row) if row else None

    async def settings(self, user_id: int) -> dict | None:
        row = await db.fetch_one("SELECT * FROM user_settings WHERE user_id = $1", user_id)
        return dict(row) if row else None

    async def update_settings(self, user_id: int, patch: dict[str, Any]) -> dict:
        sets: list[str] = []
        args: list[Any] = [user_id]
        for key in SETTING_COLUMNS:
            if key in patch:
                args.append(patch[key])
                sets.append(f"{key} = ${len(args)}")
        async with db.transaction() as conn:
            if sets:
                await conn.execute(
                    f"UPDATE user_settings SET {', '.join(sets)}, updated_at = now() WHERE user_id = $1",
                    *args,
                )
            row = await conn.fetchrow("SELECT * FROM user_settings WHERE user_id = $1", user_id)
        return dict(row)


REPO = UserRepo()
