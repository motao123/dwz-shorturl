# -*- coding: utf-8 -*-
"""DWZ ShortURL 官方 Python SDK（零第三方依赖，仅用标准库 urllib）。

用法::

    from dwz_shorturl import DwzShortUrlClient

    client = DwzShortUrlClient("https://s.example.com", api_key="dwz_xxx")
    link = client.create_short_url("https://example.com/a", custom="promo01")
    print(link["short_url"])

    # 只读统计需要 API Key 具备 analytics.read 权限
    print(client.analytics_overview())

所有方法走规范公开 API 前缀 ``/public/api/v1`` 并携带 ``X-API-Key`` 与
``X-DWZ-API-Version: v1``；业务失败抛出 :class:`DwzApiError`（含 HTTP 状态、
业务 code 与原始 data）。
"""
from __future__ import annotations

import json
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Dict, List, Mapping, Optional

API_PREFIX = "/public/api/v1"
API_VERSION = "v1"

__all__ = ["API_PREFIX", "DwzApiError", "DwzShortUrlClient"]


class DwzApiError(Exception):
    """公开 API 业务/HTTP 错误。"""

    def __init__(
        self,
        message: str,
        *,
        code: Optional[int] = None,
        status: Optional[int] = None,
        data: Any = None,
    ) -> None:
        super().__init__(message or "DWZ API request failed")
        self.code = code
        self.status = status
        self.data = data


def _compact(options: Mapping[str, Any]) -> Dict[str, Any]:
    """Drop None values so optional fields are not sent as null."""
    return {k: v for k, v in options.items() if v is not None}


class DwzShortUrlClient:
    """DWZ ShortURL 公开 API v1 客户端。"""

    def __init__(self, base_url: str = "http://localhost", api_key: str = "", timeout: float = 15.0) -> None:
        if not api_key:
            raise ValueError("api_key is required")
        self.base_url = str(base_url).rstrip("/")
        self.api_key = str(api_key)
        self.timeout = float(timeout)

    # ---- transport -----------------------------------------------------
    def request(
        self,
        method: str,
        path: str,
        query: Optional[Mapping[str, Any]] = None,
        body: Optional[Mapping[str, Any]] = None,
    ) -> Any:
        qs = ""
        if query:
            params = {k: v for k, v in query.items() if v is not None and v != ""}
            if params:
                qs = "?" + urllib.parse.urlencode(params)
        url = self.base_url + API_PREFIX + path + qs
        headers = {
            "X-API-Key": self.api_key,
            "Accept": "application/json",
            "X-DWZ-API-Version": API_VERSION,
        }
        data: Optional[bytes] = None
        if body is not None:
            data = json.dumps(body, ensure_ascii=False).encode("utf-8")
            headers["Content-Type"] = "application/json"
        req = urllib.request.Request(url, data=data, headers=headers, method=method.upper())
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read().decode("utf-8", "replace")
                status = resp.status
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", "replace")
            status = exc.code
        except urllib.error.URLError as exc:
            raise DwzApiError("网络请求失败：%s" % exc.reason, status=0) from exc
        try:
            payload = json.loads(raw) if raw else None
        except ValueError:
            payload = None
        if status < 200 or status >= 300 or not isinstance(payload, dict) or payload.get("code") != 0:
            msg = payload.get("msg") if isinstance(payload, dict) and payload.get("msg") else "HTTP %s" % status
            code = payload.get("code") if isinstance(payload, dict) else None
            err_data = payload.get("data") if isinstance(payload, dict) else None
            raise DwzApiError(msg, code=code, status=status, data=err_data)
        return payload.get("data")

    # ---- short URLs ----------------------------------------------------
    def create_short_url(self, url: str, **options: Any) -> Dict[str, Any]:
        """创建单条短链：POST /short-urls（scope short_urls.create）。"""
        body = {"url": url}
        body.update(_compact(options))
        return self.request("POST", "/short-urls", body=body)

    def batch_create_short_urls(self, urls: List[str], **options: Any) -> Dict[str, Any]:
        """批量创建短链：POST /short-urls/batch。"""
        body = {"urls": list(urls)}
        body.update(_compact(options))
        return self.request("POST", "/short-urls/batch", body=body)

    def list_short_urls(self, page: Optional[int] = None, per_page: Optional[int] = None) -> Dict[str, Any]:
        """分页列出本密钥创建的短链：GET /short-urls。"""
        return self.request("GET", "/short-urls", query={"page": page, "per_page": per_page})

    def get_short_url(self, uid: str) -> Dict[str, Any]:
        """查看本密钥创建的单条短链：GET /short-urls/{uid}。"""
        return self.request("GET", "/short-urls/" + urllib.parse.quote(str(uid), safe=""))

    def renew_short_url(self, uid: str, expire_days: int = 30) -> Dict[str, Any]:
        """续期短链：POST /short-urls/{uid}/renew。"""
        return self.request(
            "POST",
            "/short-urls/" + urllib.parse.quote(str(uid), safe="") + "/renew",
            body={"expire_days": int(expire_days)},
        )

    def delete_short_url(self, uid: str) -> Any:
        """删除本密钥创建的单条短链：DELETE /short-urls/{uid}。"""
        return self.request("DELETE", "/short-urls/" + urllib.parse.quote(str(uid), safe=""))

    # ---- read-only analytics (scope analytics.read) ---------------------
    def analytics_overview(self) -> Dict[str, Any]:
        """工作区统计概览：GET /analytics/overview。"""
        return self.request("GET", "/analytics/overview")

    def analytics_trend(
        self,
        granularity: Optional[str] = None,
        days: Optional[int] = None,
        date_from: Optional[str] = None,
        date_to: Optional[str] = None,
    ) -> Any:
        """点击趋势：GET /analytics/trend（granularity=hour|day|month）。"""
        return self.request(
            "GET",
            "/analytics/trend",
            query={"granularity": granularity, "days": days, "date_from": date_from, "date_to": date_to},
        )

    def analytics_top(self, limit: Optional[int] = None) -> Any:
        """点击 Top N（脱敏投影）：GET /analytics/top。"""
        return self.request("GET", "/analytics/top", query={"limit": limit})

    def analytics_countries(self, limit: Optional[int] = None) -> Any:
        """国家/地区分布：GET /analytics/countries。"""
        return self.request("GET", "/analytics/countries", query={"limit": limit})

    def analytics_referrer_types(self, limit: Optional[int] = None) -> Any:
        """来源类型分布：GET /analytics/referrer-types。"""
        return self.request("GET", "/analytics/referrer-types", query={"limit": limit})

    def analytics_link(self, link_id: int) -> Dict[str, Any]:
        """单链统计：GET /analytics/links/{id}。"""
        return self.request("GET", "/analytics/links/%d" % int(link_id))

    def analytics_clicks(
        self,
        uid: Optional[str] = None,
        link_id: Optional[int] = None,
        date_from: Optional[str] = None,
        date_to: Optional[str] = None,
        page: Optional[int] = None,
        per_page: Optional[int] = None,
    ) -> Dict[str, Any]:
        """人类点击明细分页（Bot 已排除）：GET /analytics/clicks（scope analytics.read）。"""
        return self.request(
            "GET",
            "/analytics/clicks",
            query={
                "uid": uid,
                "link_id": link_id,
                "date_from": date_from,
                "date_to": date_to,
                "page": page,
                "per_page": per_page,
            },
        )

    def health(self) -> Dict[str, Any]:
        """读取服务健康检查 GET /health（无需 API 密钥，返回 status/version 等原始 JSON）。"""
        url = self.base_url + "/health"
        req = urllib.request.Request(url, headers={"Accept": "application/json"}, method="GET")
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                raw = resp.read().decode("utf-8", "replace")
                status = resp.status
        except urllib.error.HTTPError as exc:
            raw = exc.read().decode("utf-8", "replace")
            status = exc.code
        except urllib.error.URLError as exc:
            raise DwzApiError("网络请求失败：%s" % exc.reason, status=0) from exc
        try:
            payload = json.loads(raw) if raw else {}
        except ValueError:
            payload = {"raw": raw}
        if status < 200 or status >= 300:
            raise DwzApiError("健康检查失败：HTTP %s" % status, status=status, data=payload)
        return payload if isinstance(payload, dict) else {"data": payload}
