#!/usr/bin/env python3
"""Minimal local Alertmanager webhook sink (loopback only).

Alertmanager posts grouped alerts here; every received payload is appended to
/data/dwz/monitoring/alerts.log for delivery tests while an external on-call
channel is being arranged. This is NOT an external notification channel.
"""
import json
import os
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from socketserver import ThreadingMixIn

HOST = "127.0.0.1"
PORT = 9095
LOG_PATH = os.environ.get("ALERT_SINK_LOG", "/data/dwz/monitoring/alerts.log")


class ThreadedHTTPServer(ThreadingMixIn, HTTPServer):
    daemon_threads = True
    allow_reuse_address = True


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        print("[alert-sink] " + fmt % args, flush=True)

    def _json(self, code, payload):
        data = json.dumps(payload).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path == "/health":
            self._json(200, {"status": "ok"})
            return
        self._json(404, {"error": "not found"})

    def do_POST(self):
        if self.path != "/alerts":
            self._json(404, {"error": "not found"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(min(length, 2 * 1024 * 1024))
            payload = json.loads(raw.decode("utf-8"))
        except Exception as exc:  # noqa: BLE001
            self._json(400, {"error": str(exc)})
            return
        record = {
            "received_at": time.strftime("%Y-%m-%dT%H:%M:%S%z"),
            "receiver": payload.get("receiver"),
            "status": payload.get("status"),
            "alerts": [
                {
                    "status": a.get("status"),
                    "labels": a.get("labels", {}),
                    "annotations": a.get("annotations", {}),
                    "startsAt": a.get("startsAt"),
                    "endsAt": a.get("endsAt"),
                }
                for a in payload.get("alerts", [])
            ],
        }
        try:
            with open(LOG_PATH, "a", encoding="utf-8") as fh:
                fh.write(json.dumps(record, ensure_ascii=False) + "\n")
        except OSError as exc:
            print("[alert-sink] cannot write log: %s" % exc, flush=True)
            self._json(500, {"error": "cannot write log"})
            return
        self._json(200, {"status": "received"})


if __name__ == "__main__":
    server = ThreadedHTTPServer((HOST, PORT), Handler)
    print("[alert-sink] listening on %s:%d, log=%s" % (HOST, PORT, LOG_PATH), flush=True)
    server.serve_forever()
