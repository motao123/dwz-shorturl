#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Python SDK + CLI 测试（v1.18，零第三方依赖，本地假公开 API 服务）。

运行：python3 tests/sdk/python_test.py
"""
import http.server
import json
import os
import socketserver
import subprocess
import sys
import threading
import unittest

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
sys.path.insert(0, os.path.join(ROOT, "sdk", "python"))

from dwz_shorturl import DwzApiError, DwzShortUrlClient  # noqa: E402

CALLS = []


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def _send(self, status, body):
        raw = json.dumps(body, ensure_ascii=False).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(raw)))
        self.end_headers()
        self.wfile.write(raw)

    def _handle(self):
        length = int(self.headers.get("Content-Length") or 0)
        raw = self.rfile.read(length) if length else b""
        body = json.loads(raw.decode("utf-8")) if raw else None
        parsed = self.path.split("?", 1)
        path = parsed[0]
        query = parsed[1] if len(parsed) > 1 else ""
        CALLS.append({
            "method": self.command, "path": path, "query": query, "body": body,
            "key": self.headers.get("X-API-Key"), "version": self.headers.get("X-DWZ-API-Version"),
        })
        if path == "/health":
            return self._send(200, {"status": "ok", "service": "dwz-backend", "version": "1.20.0"})
        if self.headers.get("X-API-Key") != "dwz_test_key":
            return self._send(401, {"code": 40100, "msg": "invalid api key"})
        if path == "/public/api/v1/short-urls" and self.command == "POST":
            return self._send(200, {"code": 0, "msg": "success", "data": {
                "id": 11, "uid": body.get("custom") or "auto01", "short_url": "https://s.example/" + (body.get("custom") or "auto01"),
                "long_url": body.get("url"), "created_at": "2026-12-20T12:00:00Z"}})
        if path == "/public/api/v1/short-urls/batch" and self.command == "POST":
            rows = [{"uid": "bulk01", "short_url": "https://s.example/bulk01", "long_url": body["urls"][0]}]
            return self._send(200, {"code": 0, "msg": "success", "data": {"results": rows, "errors": ["1: url invalid"], "total": 1}})
        if path == "/public/api/v1/short-urls" and self.command == "GET":
            return self._send(200, {"code": 0, "msg": "success", "data": {
                "list": [{"uid": "abc123", "short_url": "https://s.example/abc123", "long_url": "https://example.com", "clicks": 3}],
                "total": 1, "page": 1, "per_page": 20}})
        if path == "/public/api/v1/short-urls/abc123" and self.command == "GET":
            return self._send(200, {"code": 0, "msg": "success", "data": {"uid": "abc123", "long_url": "https://example.com", "clicks": 3}})
        if path == "/public/api/v1/short-urls/abc123/renew" and self.command == "POST":
            return self._send(200, {"code": 0, "msg": "success", "data": {"uid": "abc123", "expire_days": body.get("expire_days")}})
        if path == "/public/api/v1/short-urls/abc123" and self.command == "DELETE":
            return self._send(200, {"code": 0, "msg": "success", "data": {"deleted": True}})
        if path == "/public/api/v1/short-urls/missing":
            return self._send(404, {"code": 40400, "msg": "short url not found"})
        if path == "/public/api/v1/analytics/overview":
            return self._send(200, {"code": 0, "msg": "success", "data": {"total_urls": 2, "total_clicks": 9, "today_new": 1, "today_clicks": 3, "active_rate": 0.5}})
        if path == "/public/api/v1/analytics/trend":
            return self._send(200, {"code": 0, "msg": "success", "data": [{"label": "2026-12-20", "clicks": 3}]})
        if path == "/public/api/v1/analytics/top":
            return self._send(200, {"code": 0, "msg": "success", "data": [{"id": 11, "uid": "abc123", "short_url": "https://s.example/abc123", "clicks": 9}]})
        if path == "/public/api/v1/analytics/countries":
            return self._send(200, {"code": 0, "msg": "success", "data": [{"label": "CN", "clicks": 7}]})
        if path == "/public/api/v1/analytics/referrer-types":
            return self._send(200, {"code": 0, "msg": "success", "data": [{"label": "直接访问", "clicks": 5}]})
        if path == "/public/api/v1/analytics/clicks":
            return self._send(200, {"code": 0, "msg": "success", "data": {
                "list": [{"id": 1, "short_url_id": 11, "uid": "abc123", "short_url": "https://s.example/abc123",
                          "clicked_at": "2026-12-20T12:00:00Z", "ip": "203.0.113.0", "user_agent": "Chrome",
                          "referer": "", "country": "CN"}],
                "total": 1, "page": 1, "per_page": 20}})
        if path == "/public/api/v1/analytics/links/11":
            return self._send(200, {"code": 0, "msg": "success", "data": {"uid": "abc123", "total": 9}})
        if path == "/public/api/v1/short-urls/broken":
            return self._send(403, {"code": 40300, "msg": "missing scope", "data": {"scope": "analytics.read"}})
        return self._send(404, {"code": 40400, "msg": "unexpected path " + path})

    do_GET = _handle
    do_POST = _handle
    do_DELETE = _handle


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


class SdkTestCase(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = Server(("127.0.0.1", 0), Handler)
        cls.base = "http://127.0.0.1:%d" % cls.server.server_address[1]
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.server.server_close()

    def setUp(self):
        CALLS.clear()

    def test_client_crud_and_headers(self):
        client = DwzShortUrlClient(self.base + "/", "dwz_test_key")
        created = client.create_short_url("https://example.com/a", custom="promo01", expire_days=7)
        self.assertEqual(created["uid"], "promo01")
        first = CALLS[0]
        self.assertEqual(first["method"], "POST")
        self.assertEqual(first["path"], "/public/api/v1/short-urls")
        self.assertEqual(first["key"], "dwz_test_key")
        self.assertEqual(first["version"], "v1")
        self.assertEqual(first["body"], {"url": "https://example.com/a", "custom": "promo01", "expire_days": 7})

        got = client.get_short_url("abc123")
        self.assertEqual(got["clicks"], 3)
        self.assertEqual(CALLS[-1]["path"], "/public/api/v1/short-urls/abc123")

        listed = client.list_short_urls(page=1, per_page=20)
        self.assertEqual(listed["total"], 1)
        self.assertEqual(CALLS[-1]["query"], "page=1&per_page=20")

        renewed = client.renew_short_url("abc123", expire_days=30)
        self.assertEqual(renewed["expire_days"], 30)
        self.assertEqual(CALLS[-1]["path"], "/public/api/v1/short-urls/abc123/renew")

        client.delete_short_url("abc123")
        self.assertEqual(CALLS[-1]["method"], "DELETE")

        batch = client.batch_create_short_urls(["https://example.com/a"], domain_id=2)
        self.assertEqual(batch["total"], 1)
        self.assertEqual(CALLS[-1]["body"], {"urls": ["https://example.com/a"], "domain_id": 2})

    def test_client_analytics(self):
        client = DwzShortUrlClient(self.base, "dwz_test_key")
        self.assertEqual(client.analytics_overview()["total_clicks"], 9)
        self.assertEqual(client.analytics_trend(granularity="day", days=7)[0]["clicks"], 3)
        self.assertEqual(CALLS[-1]["query"], "granularity=day&days=7")
        self.assertEqual(client.analytics_top(limit=10)[0]["uid"], "abc123")
        self.assertEqual(CALLS[-1]["query"], "limit=10")
        self.assertEqual(client.analytics_countries(limit=5)[0]["label"], "CN")
        self.assertEqual(client.analytics_referrer_types(limit=8)[0]["label"], "直接访问")
        self.assertEqual(client.analytics_link(11)["total"], 9)
        self.assertEqual(CALLS[-1]["path"], "/public/api/v1/analytics/links/11")
        clicks = client.analytics_clicks(uid="abc123", date_from="2026-12-01", date_to="2026-12-20", page=1, per_page=20)
        self.assertEqual(clicks["total"], 1)
        self.assertEqual(clicks["list"][0]["uid"], "abc123")
        self.assertEqual(CALLS[-1]["query"], "uid=abc123&date_from=2026-12-01&date_to=2026-12-20&page=1&per_page=20")
        # /health works without an API key
        health = DwzShortUrlClient(self.base, "unused").health()
        self.assertEqual(health["status"], "ok")
        self.assertIsNone(CALLS[-1]["key"])

    def test_client_error_and_validation(self):
        with self.assertRaises(ValueError):
            DwzShortUrlClient(self.base, "")
        client = DwzShortUrlClient(self.base, "dwz_test_key")
        with self.assertRaises(DwzApiError) as ctx:
            client.get_short_url("missing")
        err = ctx.exception
        self.assertEqual(err.status, 404)
        self.assertEqual(err.code, 40400)
        self.assertIn("not found", str(err))
        with self.assertRaises(DwzApiError) as ctx2:
            client.get_short_url("broken")
        self.assertEqual(ctx2.exception.status, 403)
        self.assertEqual(ctx2.exception.data, {"scope": "analytics.read"})
        bad = DwzShortUrlClient(self.base, "wrong_key")
        with self.assertRaises(DwzApiError) as ctx3:
            bad.analytics_overview()
        self.assertEqual(ctx3.exception.status, 401)


class CliTestCase(SdkTestCase):
    def setUp(self):
        super().setUp()
        import tempfile
        self._tmp = tempfile.mkdtemp(prefix="dwz-cli-test-")
        self._cfg = os.path.join(self._tmp, "config.json")

    def _run(self, *args, env=None):
        merged = dict(os.environ)
        merged.update({"DWZ_BASE_URL": self.base, "DWZ_API_KEY": "dwz_test_key", "DWZ_CONFIG_PATH": self._cfg})
        if env:
            merged.update(env)
        return subprocess.run(
            [sys.executable, os.path.join(ROOT, "cli", "dwz.py"), *args],
            capture_output=True, text=True, env=merged, timeout=30,
        )

    def test_cli_create_get_list_analytics_delete(self):
        res = self._run("--json", "create", "https://example.com/cli", "--custom", "cli001", "--expire-days", "7")
        self.assertEqual(res.returncode, 0, res.stderr)
        payload = json.loads(res.stdout)
        self.assertEqual(payload["uid"], "cli001")
        self.assertEqual(CALLS[-1]["body"]["custom"], "cli001")

        res = self._run("get", "abc123")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("abc123", res.stdout)

        res = self._run("--json", "list", "--page", "1", "--per-page", "20")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout)["total"], 1)

        res = self._run("analytics", "overview")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("total_clicks: 9", res.stdout)

        res = self._run("--json", "analytics", "top", "--limit", "10")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout)[0]["uid"], "abc123")
        self.assertEqual(CALLS[-1]["query"], "limit=10")

        res = self._run("delete", "abc123")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(CALLS[-1]["method"], "DELETE")

    def test_cli_new_commands(self):
        # clicks subcommand maps filters onto the query string
        res = self._run("--json", "analytics", "clicks", "--uid", "abc123", "--page", "1", "--per-page", "20")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout)["list"][0]["uid"], "abc123")
        self.assertEqual(CALLS[-1]["query"], "uid=abc123&page=1&per_page=20")

        # health requires no API key
        res = self._run("--json", "health", env={"DWZ_API_KEY": ""})
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout)["status"], "ok")

        # export JSON to a file + stdout CSV
        out_json = os.path.join(self._tmp, "links.json")
        res = self._run("--json", "export", "--format", "json", "--output", out_json)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(res.stdout)["exported"], 1)
        with open(out_json, encoding="utf-8") as fh:
            rows = json.load(fh)
        self.assertEqual(rows[0]["uid"], "abc123")
        res = self._run("export", "--format", "csv")
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertIn("uid,short_url,long_url", res.stdout)
        self.assertIn("abc123", res.stdout)

        # import CSV -> batch endpoint (chunked)
        csv_path = os.path.join(self._tmp, "import.csv")
        with open(csv_path, "w", encoding="utf-8") as fh:
            fh.write("url,title\nhttps://example.com/imp1,A\nhttps://example.com/imp2,B\n")
        res = self._run("--json", "import", csv_path)
        self.assertEqual(res.returncode, 0, res.stderr)
        payload = json.loads(res.stdout)
        self.assertEqual(payload["total"], 1)
        self.assertEqual(CALLS[-1]["path"], "/public/api/v1/short-urls/batch")
        self.assertEqual(CALLS[-1]["body"]["urls"], ["https://example.com/imp1", "https://example.com/imp2"])

        # config set/get/list/unset with an isolated config file and no env overrides
        clean_env = {"DWZ_BASE_URL": "", "DWZ_API_KEY": ""}
        res = self._run("config", "set", "base_url", "https://s.example.com", env=clean_env)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertEqual(json.loads(open(self._cfg, encoding="utf-8").read())["base_url"], "https://s.example.com")
        res = self._run("--json", "config", "get", "base_url", env=clean_env)
        self.assertEqual(json.loads(res.stdout)["value"], "https://s.example.com")
        res = self._run("config", "set", "api_key", "dwz_abcdef123456", env=clean_env)
        self.assertEqual(res.returncode, 0, res.stderr)
        res = self._run("--json", "config", "list", env=clean_env)
        listed = json.loads(res.stdout)
        self.assertEqual(listed["effective"]["base_url"], "https://s.example.com")
        self.assertNotIn("dwz_abcdef123456", listed["file"]["api_key"])
        self.assertIn("api_key", listed["file"])
        res = self._run("config", "unset", "api_key", env=clean_env)
        self.assertEqual(res.returncode, 0, res.stderr)
        self.assertNotIn("api_key", json.loads(open(self._cfg, encoding="utf-8").read()))

    def test_cli_errors_and_missing_key(self):
        res = self._run("get", "missing")
        self.assertEqual(res.returncode, 1)
        self.assertIn("short url not found", res.stderr)
        self.assertIn("404", res.stderr)

        env_res = self._run("list", env={"DWZ_API_KEY": ""})
        self.assertEqual(env_res.returncode, 2)
        self.assertIn("DWZ_API_KEY", env_res.stderr)

        # --api-key overrides env
        res = self._run("--api-key", "wrong", "analytics", "overview")
        self.assertEqual(res.returncode, 1)
        self.assertIn("invalid api key", res.stderr)


if __name__ == "__main__":
    unittest.main(verbosity=2)
