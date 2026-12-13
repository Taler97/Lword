"""请求级时区（docs/08 D-2）。

为什么用 ContextVar 而不是给每个 service 函数加参数：
"用户本地时区的次日 00:00" 会渗透到抽词、提交、streak 等所有涉及日期的函数里，
参数一路往下传会把 domain 层污染成时区管道。ContextVar 只在这里读写，业务函数无感。
中间件把 `X-User-TZ` 塞进来，没带就回落 `SRS_DEFAULT_TZ`（默认 Asia/Shanghai）。
"""

from __future__ import annotations

from contextvars import ContextVar

_TZ_HEADER_VALUE: ContextVar[str | None] = ContextVar("user_tz", default=None)


def set_user_tz(name: str | None) -> None:
    _TZ_HEADER_VALUE.set(name)


def current_user_tz() -> str | None:
    return _TZ_HEADER_VALUE.get()