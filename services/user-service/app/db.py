"""PostgreSQL 连接池（asyncpg，可选依赖）。

会话时区显式设 UTC：本机 PG 默认 Asia/Shanghai 时，`now()` 与 Python 差 8 小时（D-10 同款坑）。
"""

from __future__ import annotations

import logging
from contextlib import asynccontextmanager
from typing import Any

try:
    import asyncpg
except ModuleNotFoundError:  # pragma: no cover
    asyncpg = None  # type: ignore[assignment]

log = logging.getLogger("user.db")

_pool: Any = None


async def init_pool(dsn: str):
    global _pool
    if _pool is not None:
        return _pool
    if asyncpg is None:
        raise RuntimeError("USER_DATABASE_URL 已配置，但缺少 asyncpg：pip install asyncpg")
    _pool = await asyncpg.create_pool(dsn, min_size=1, max_size=5, command_timeout=5.0, server_settings={"timezone": "UTC"})
    log.info("svc_user 连接池就绪")
    return _pool


async def close_pool() -> None:
    global _pool
    if _pool is not None:
        await _pool.close()
        _pool = None


def is_ready() -> bool:
    return _pool is not None


def pool():
    if _pool is None:
        raise RuntimeError("连接池未初始化：应在 app 启动时调用 init_pool()")
    return _pool


@asynccontextmanager
async def transaction():
    async with pool().acquire() as conn:
        async with conn.transaction():
            yield conn


async def fetch_one(sql: str, *args: Any):
    async with pool().acquire() as conn:
        return await conn.fetchrow(sql, *args)


async def execute(sql: str, *args: Any) -> str:
    async with pool().acquire() as conn:
        return await conn.execute(sql, *args)
