"""统一响应信封与错误码。

口径来源：docs/02-接口契约.md
  {code, message, data}
  1xxxx 参数错误 / 2xxxx 未鉴权 / 3xxxx 无权限 / 4xxxx 不存在 / 5xxxx 冲突 / 9xxxx 内部错误
"""

from __future__ import annotations

from typing import Any

CODE_OK = 0

# --- 参数 ---
ERR_BAD_REQUEST = 10001
ERR_BAD_STATE = 10002          # 词不在本次会话 / 会话类型不对
ERR_QUOTA = 10003              # 内部 batch 超上限

# --- 鉴权 ---
ERR_UNAUTHORIZED = 20001
ERR_TOKEN_EXPIRED = 20002

# --- 权限 ---
ERR_FORBIDDEN = 30001

# --- 不存在 ---
ERR_NOT_FOUND = 40001
ERR_BOOK_NOT_FOUND = 40002
ERR_STATE_NOT_FOUND = 40003

# --- 冲突 ---
ERR_CONFLICT = 50001
ERR_DUPLICATE = 50002

# --- 内部 ---
ERR_INTERNAL = 90001

_HTTP_BY_CODE = {
    ERR_BAD_REQUEST: 400,
    ERR_BAD_STATE: 409,
    ERR_QUOTA: 400,
    ERR_UNAUTHORIZED: 401,
    ERR_TOKEN_EXPIRED: 401,
    ERR_FORBIDDEN: 403,
    ERR_NOT_FOUND: 404,
    ERR_BOOK_NOT_FOUND: 404,
    ERR_STATE_NOT_FOUND: 404,
    ERR_CONFLICT: 409,
    ERR_DUPLICATE: 409,
    ERR_INTERNAL: 500,
}


class ApiError(Exception):
    """业务错误。抛它，异常处理器统一转成信封。"""

    def __init__(self, code: int, message: str, http_status: int | None = None) -> None:
        super().__init__(message)
        self.code = code
        self.message = message
        self.http_status = http_status or _HTTP_BY_CODE.get(code, 400)


def ok(data: Any = None, message: str = "ok") -> dict[str, Any]:
    return {"code": CODE_OK, "message": message, "data": data}


def fail(code: int, message: str) -> dict[str, Any]:
    return {"code": code, "message": message, "data": None}