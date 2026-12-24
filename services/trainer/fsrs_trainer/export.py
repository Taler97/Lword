"""HTTP clients for the only two service calls in the offline flow.

1. GET /srs/internal/reviews/export  (read-only export, paginated)
2. POST /train/internal/models/import (store a candidate; never activates it)
"""

from __future__ import annotations

from datetime import datetime, timezone
from typing import Any, Mapping

import httpx


class ExportError(RuntimeError):
    """The remote export/import call failed or returned an unexpected shape."""


def _format_time(value: str | datetime) -> str:
    if isinstance(value, datetime):
        if value.tzinfo is None:
            value = value.replace(tzinfo=timezone.utc)
        return value.astimezone(timezone.utc).isoformat().replace("+00:00", "Z")
    if isinstance(value, str) and value.strip():
        return value.strip()
    raise ValueError("time must be an RFC3339 string or datetime")


def _json_body(response: httpx.Response) -> Mapping[str, Any]:
    if response.status_code >= 400:
        detail = ""
        try:
            body = response.json()
            if isinstance(body, Mapping):
                detail = f" code={body.get('code')} message={str(body.get('message', ''))[:300]}"
        except ValueError:
            pass
        raise ExportError(f"HTTP {response.status_code} from {response.request.url.host}{response.request.url.path}{detail}")
    try:
        body = response.json()
    except ValueError as exc:
        raise ExportError("response was not JSON") from exc
    if not isinstance(body, Mapping):
        raise ExportError("response JSON must be an object")
    if body.get("code") != 0:
        raise ExportError(f"remote service rejected call: code={body.get('code')} message={str(body.get('message', ''))[:300]}")
    return body


def fetch_reviews(
    *,
    reviews_url: str,
    token: str,
    user_id: int,
    since: str | datetime,
    until: str | datetime | None = None,
    page_size: int = 1000,
    timeout: float = 60.0,
    client: httpx.Client | None = None,
) -> dict[str, Any]:
    """Page through the SRS export and return one downloaded payload.

    Page numbering is 1-based and the service total is authoritative.  A total
    that changes mid-pagination aborts instead of combining two snapshots.
    """
    if isinstance(user_id, bool) or not isinstance(user_id, int) or user_id <= 0:
        raise ValueError("user_id must be a positive integer for the SRS export API")
    if not 1 <= page_size <= 1000:
        raise ValueError("page_size must be between 1 and 1000")
    if not token:
        raise ValueError("a service token is required for the SRS export API")
    if not reviews_url:
        raise ValueError("reviews_url is required")
    headers = {"Authorization": f"Bearer {token}"}
    owns_client = client is None
    if client is None:
        client = httpx.Client(timeout=timeout, follow_redirects=False)
    try:
        page = 1
        records: list[dict[str, Any]] = []
        expected_total: int | None = None
        while True:
            params: dict[str, Any] = {
                "user_id": user_id,
                "since": _format_time(since),
                "page": page,
                "page_size": page_size,
            }
            if until is not None:
                params["until"] = _format_time(until)
            response = client.get(reviews_url, params=params, headers=headers)
            body = _json_body(response)
            data = body.get("data")
            if not isinstance(data, Mapping):
                raise ExportError("export response is missing data")
            batch = data.get("records")
            total = data.get("total")
            response_page = data.get("page", page)
            if not isinstance(batch, list) or isinstance(total, bool) or not isinstance(total, int) or total < 0:
                raise ExportError("export data must contain records[] and integer total")
            if response_page != page:
                raise ExportError(f"export returned page {response_page!r}, requested {page}")
            if expected_total is None:
                expected_total = total
            elif total != expected_total:
                raise ExportError(
                    f"export total changed during pagination ({expected_total} -> {total}); retry from page 1"
                )
            records.extend(batch)
            if len(records) >= expected_total:
                break
            if not batch:
                raise ExportError(f"export ended at page {page} with {len(records)}/{expected_total} records")
            page += 1
            if page > 10000:
                raise ExportError("export pagination exceeded 10000 pages")
        if len(records) != expected_total:
            raise ExportError(f"export returned {len(records)} records but total is {expected_total}")
        return {
            "user_id": user_id,
            "since": _format_time(since),
            "until": _format_time(until) if until is not None else None,
            "records": records,
            "total": expected_total,
        }
    finally:
        if owns_client:
            client.close()


def import_model(
    *,
    import_url: str,
    token: str,
    payload: Mapping[str, Any],
    timeout: float = 30.0,
    client: httpx.Client | None = None,
) -> dict[str, Any]:
    """POST model.json to train-service; the response is a non-active candidate."""
    if not token:
        raise ValueError("a service token is required for model import")
    owns_client = client is None
    if client is None:
        client = httpx.Client(timeout=timeout, follow_redirects=False)
    try:
        response = client.post(
            import_url,
            json=dict(payload),
            headers={"Authorization": f"Bearer {token}"},
        )
        body = _json_body(response)
        data = body.get("data")
        if not isinstance(data, Mapping):
            raise ExportError("import response is missing data")
        return dict(data)
    finally:
        if owns_client:
            client.close()
