"""可选 PostgreSQL 连接（只在 `TRAIN_DATABASE_URL` 有值时启用）。

没有库也能跑：参数留在进程内 + JSON 文件，接口形状不变。
有库时读写 `svc_train` 的三张表：

  - `fsrs_params_universal`  通用冷参数（version 递增，不覆盖旧行）
  - `user_fsrs_models`       用户个性化权重（`is_active` 决定是否启用）
  - `training_tasks`         离线训练任务（P2 用，本服务暂不写）
"""

from __future__ import annotations

import logging
from contextlib import asynccontextmanager
from typing import Any

try:  # asyncpg 是可选依赖
    import asyncpg
except ModuleNotFoundError:  # pragma: no cover
    asyncpg = None  # type: ignore[assignment]

log = logging.getLogger("train.db")

_pool: Any = None


async def init_pool(dsn: str):
    global _pool
    if _pool is not None:
        return _pool
    if asyncpg is None:
        raise RuntimeError("TRAIN_DATABASE_URL 已配置，但缺少 asyncpg：pip install asyncpg")
    # 与 srs-service 同样的坑：会话时区不是 UTC 时，PG 的 now() 与 Python 差 8 小时（D-10）
    _pool = await asyncpg.create_pool(
        dsn, min_size=1, max_size=5, command_timeout=5.0,
        server_settings={"timezone": "UTC"},
    )
    log.info("svc_train 连接池就绪")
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


async def fetch_one(sql: str, *args: Any):
    async with pool().acquire() as conn:
        return await conn.fetchrow(sql, *args)


async def fetch_all(sql: str, *args: Any) -> list:
    async with pool().acquire() as conn:
        return await conn.fetch(sql, *args)


async def fetch_val(sql: str, *args: Any) -> Any:
    async with pool().acquire() as conn:
        return await conn.fetchval(sql, *args)


async def execute(sql: str, *args: Any) -> str:
    async with pool().acquire() as conn:
        return await conn.execute(sql, *args)


@asynccontextmanager
async def transaction():
    """一个连接上的事务：`user_fsrs_models` + `training_tasks` 必须同生同死。"""
    async with pool().acquire() as conn:
        async with conn.transaction():
            yield conn