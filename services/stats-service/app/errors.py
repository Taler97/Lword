"""Shared API error type and response envelope."""

from __future__ import annotations

from typing import Any


class ApiError(Exception):
    """An error with a contract HTTP status and numeric code."""

    def __init__(self, status_code: int, code: int, message: str):
        super().__init__(message)
        self.status_code = status_code
        self.code = code
        self.message = message


def ok(data: Any) -> dict[str, Any]:
    return {"code": 0, "message": "ok", "data": data}


def error_body(code: int, message: str) -> dict[str, Any]:
    return {"code": code, "message": message, "data": None}
