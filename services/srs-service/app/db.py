"""数据库连接池（asyncpg）。

库里的时间列是 `timestamp without time zone`，约定**存的就是 UTC**。
读写时统一用 naive UTC datetime，转换只在 domain/schedule.py 里做。
"""

from __future__ import annotations

import logging
from contextvars import ContextVar
from typing import Any

try:  # 只有真正连库时才需要 asyncpg；纯逻辑测试不该被依赖卡住
    import asyncpg
except ModuleNotFoundError:  # pragma: no cover
    asyncpg = None  # type: ignore[assignment]

from app.config import get_settings

log = logging.getLogger("srs.db")

_pool: asyncpg.Pool | None = None

# 事务打开时，把当前连接挂在这里；fetch_*/execute 优先复用它（repo 层零改动）
_current_conn: ContextVar[Any] = ContextVar("srs_db_current_conn", default=None)


async def _init_connection(conn: asyncpg.Connection) -> None:
    # 全库时间戳约定是"naive UTC"（docs/06 §2）。PG 的 now()/current_date 却按会话时区算，
    # 库里一旦有 SQL 用 now()（DDL 默认值、触发器、运维手工 UPDATE），就会写进本地时间，
    # 和 app 写的 UTC 混在一起。所以每条连接钉死 UTC，让两边同一套时钟。
    await conn.execute("SET TIME ZONE 'UTC'")
    # jsonb 直接以 str 出，避免 asyncpg 自动解析成 list 后再序列化一次
    await conn.set_type_codec(
        "jsonb", encoder=_json_encode, decoder=_json_decode, schema="pg_catalog"
    )


def _json_encode(value: Any) -> str:
    import json

    return json.dumps(value, ensure_ascii=False)


def _json_decode(value: str) -> Any:
    import json

    return json.loads(value)


async def init_pool() -> asyncpg.Pool | None:
    """启动时建池。连不上默认**不**把进程打死（便于本地只跑 /healthz）。

    要"连不上就退出"的生产行为，把 `SRS_STRICT_STARTUP=true` 打开即可。
    """
    global _pool
    if asyncpg is None:
        log.error("缺少 asyncpg 依赖，数据库功能不可用：pip install asyncpg")
        if get_settings().strict_startup:
            raise RuntimeError("缺少 asyncpg 依赖：pip install asyncpg")
        return None
    if _pool is not None:
        return _pool
    s = get_settings()
    try:
        _pool = await asyncpg.create_pool(
            dsn=s.database_url,
            min_size=s.db_min_size,
            max_size=s.db_max_size,
            command_timeout=s.db_command_timeout,
            # 会话时区必须是启动参数，不能只在 init 里 SET：asyncpg 还连接池时会 RESET ALL，
            # 连接一旦回池，SET TIME ZONE 就被抹掉，下一个借到它的人又回到本地时区。
            server_settings={"timezone": "UTC"},
            init=_init_connection,
        )
    except Exception as exc:  # noqa: BLE001 - 启动期任何连接错误都归到这里
        log.error("数据库连接失败（%s）；如需启动即失败请设 SRS_STRICT_STARTUP=true", exc)
        if s.strict_startup:
            raise
        return None
    return _pool


def is_ready() -> bool:
    return _pool is not None


async def close_pool() -> None:
    global _pool
    if _pool is not None:
        await _pool.close()
        _pool = None


def pool() -> asyncpg.Pool:
    if _pool is None:
        raise RuntimeError("连接池尚未初始化：应在 app 启动时调用 init_pool()")
    return _pool


async def fetch_all(sql: str, *args: Any) -> list[asyncpg.Record]:
    conn = _current_conn.get()
    if conn is not None:
        return await conn.fetch(sql, *args)
    async with pool().acquire() as c:
        return await c.fetch(sql, *args)


async def fetch_one(sql: str, *args: Any) -> asyncpg.Record | None:
    conn = _current_conn.get()
    if conn is not None:
        return await conn.fetchrow(sql, *args)
    async with pool().acquire() as c:
        return await c.fetchrow(sql, *args)


async def fetch_val(sql: str, *args: Any) -> Any:
    conn = _current_conn.get()
    if conn is not None:
        return await conn.fetchval(sql, *args)
    async with pool().acquire() as c:
        return await c.fetchval(sql, *args)


async def execute(sql: str, *args: Any) -> str:
    conn = _current_conn.get()
    if conn is not None:
        return await conn.execute(sql, *args)
    async with pool().acquire() as c:
        return await c.execute(sql, *args)


def transaction():
    """用法：`async with transaction() as conn:`

    进入后，本协程内的 fetch_*/execute 自动复用这条连接（ContextVar 传递），
    所以 repo 层不用改签名，多写操作就落在同一个事务里。

    连接池没初始化（纯逻辑单测 / FakeRepo）时退化成空事务，不改变行为。
    """
    if not is_ready():
        return _NullTx()
    return _TxContext()


class _NullTx:
    async def __aenter__(self) -> None:
        return None

    async def __aexit__(self, exc_type, exc, tb) -> None:
        return None


class _TxContext:
    async def __aenter__(self) -> asyncpg.Connection:
        self._conn = await pool().acquire()
        self._tx = self._conn.transaction()
        await self._tx.start()
        self._token = _current_conn.set(self._conn)
        return self._conn

    async def __aexit__(self, exc_type, exc, tb) -> None:
        try:
            if exc_type is None:
                await self._tx.commit()
            else:
                await self._tx.rollback()
        finally:
            _current_conn.reset(self._token)
            await pool().release(self._conn)