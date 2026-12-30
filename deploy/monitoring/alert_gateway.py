#!/usr/bin/env python3
"""Loopback Alertmanager notification gateway.

Receives Alertmanager webhook payloads on 127.0.0.1:9095, always appends an
audit record to alerts.log, and fans the formatted alert out to notification
channels loaded with the following priority:

  remote     GET ALERT_CONFIG_URL with a Bearer token, refreshed at most once
             per ALERT_CONFIG_TTL and cached in memory + ALERT_CONFIG_CACHE so
             alerts still go out while the backend is down (including the
             DwzBackendDown alert for that outage).
  cache      the last successful remote result from memory or the cache file,
             used even when expired if a remote refresh fails.
  local      ALERT_CHANNELS_FILE (default alert_channels.json): the fallback
             when no cache is available, or the only source (hot-read on every
             request) when ALERT_CONFIG_URL is not set.

The six supported channel types are:

  wecom      WeCom (企业微信) group robot webhook
  dingtalk   DingTalk (钉钉) group robot webhook
  feishu     Feishu / Lark (飞书) group robot webhook (interactive card)
  telegram   Telegram bot (bot_token + chat_id, optional topic_id)
  wxpusher   WxPusher (微信公众号) appToken + uids/topic_ids
  webhook    custom HTTP webhook (POST/PUT/GET, headers, optional body_template)

The group-robot / Telegram / WxPusher payload shapes follow the notification
channels of netcccyun/dnsmgr (MIT, https://github.com/netcccyun/dnsmgr); this
file is an independent Python implementation for the dwz-shorturl monitoring
stack, not a copy of the PHP project.

Security: bind only to loopback; alert_channels.json and the channel cache must
be root-readable only (0600) because they contain webhook URLs / bot tokens.
Channel URLs, bot tokens and ALERT_CONFIG_TOKEN are never written to stdout,
alerts.log or /health responses.
"""
import html
import json
import math
import os
import socket
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer
from socketserver import ThreadingMixIn

HOST = "127.0.0.1"
PORT = int(os.environ.get("ALERT_GATEWAY_PORT", "9095"))
LOG_PATH = os.environ.get("ALERT_SINK_LOG", "/data/dwz/monitoring/alerts.log")
SUPPORTED_TYPES = ("wecom", "dingtalk", "feishu", "telegram", "wxpusher", "webhook")
DEFAULT_CHANNELS_FILE = "/data/dwz/monitoring/alert_channels.json"
DEFAULT_CONFIG_CACHE = "/data/dwz/monitoring/alert_channels.cache.json"
DEFAULT_CONFIG_TTL = 15.0
DEFAULT_CONFIG_TIMEOUT = 3.0
REMOTE_FAILURE_LOG_INTERVAL = 60.0
CONFIG_MAX_BYTES = 2 * 1024 * 1024
CACHE_VERSION = 1


class ConfigError(Exception):
    pass


def log(message):
    print("[alert-gateway] " + str(message), flush=True)


def env_float(name, default, allow_zero=True):
    raw = os.environ.get(name)
    if raw is None or not raw.strip():
        return default
    try:
        value = float(raw)
    except (TypeError, ValueError):
        log("warning: invalid %s, using default %s" % (name, default))
        return default
    if not math.isfinite(value) or value < 0 or (value == 0 and not allow_zero):
        log("warning: %s out of range, using default %s" % (name, default))
        return default
    return value


CHANNELS_FILE = os.environ.get("ALERT_CHANNELS_FILE", DEFAULT_CHANNELS_FILE)
TIMEOUT = float(os.environ.get("ALERT_HTTP_TIMEOUT", "8"))
CONFIG_URL = os.environ.get("ALERT_CONFIG_URL", "").strip()
CONFIG_TOKEN = os.environ.get("ALERT_CONFIG_TOKEN", "").strip()
CONFIG_CACHE = os.environ.get("ALERT_CONFIG_CACHE", DEFAULT_CONFIG_CACHE)
CONFIG_TTL = env_float("ALERT_CONFIG_TTL", DEFAULT_CONFIG_TTL, allow_zero=True)
CONFIG_TIMEOUT = env_float("ALERT_CONFIG_TIMEOUT", DEFAULT_CONFIG_TIMEOUT, allow_zero=False)


def clip(text, limit):
    text = str(text)
    return text if len(text) <= limit else text[: max(0, limit - 3)] + "..."


def normalize_channels(items):
    if not isinstance(items, list):
        raise ConfigError("channels must be a JSON array")
    out = []
    for index, item in enumerate(items):
        if not isinstance(item, dict):
            raise ConfigError("channel #%d is not an object" % (index + 1))
        typ = str(item.get("type", "")).strip().lower()
        if typ not in SUPPORTED_TYPES:
            raise ConfigError("channel #%d has unsupported type %r" % (index + 1, typ))
        name = str(item.get("name") or ("%s-%d" % (typ, index + 1))).strip()
        merged = dict(item)
        merged["type"] = typ
        merged["name"] = name
        out.append(merged)
    return out


def load_local_channels():
    """Return (channels, file_exists) from ALERT_CHANNELS_FILE."""
    if not CHANNELS_FILE or not os.path.exists(CHANNELS_FILE):
        return [], False
    try:
        with open(CHANNELS_FILE, encoding="utf-8") as fh:
            data = json.load(fh)
    except OSError as exc:
        raise ConfigError("cannot read channels file: %s" % exc)
    except ValueError as exc:
        raise ConfigError("invalid channels JSON: %s" % exc)
    items = data.get("channels", []) if isinstance(data, dict) else data
    return normalize_channels(items), True


def cache_document(channels, fetched_at):
    return {"version": CACHE_VERSION, "fetched_at": fetched_at, "channels": channels}


def write_config_cache(channels, fetched_at):
    """Atomically replace ALERT_CONFIG_CACHE with mode 0600 (best effort)."""
    if not CONFIG_CACHE:
        return
    directory = os.path.dirname(os.path.abspath(CONFIG_CACHE))
    fd = None
    tmp_path = None
    try:
        fd, tmp_path = tempfile.mkstemp(prefix=".alert_channels.", suffix=".tmp", dir=directory)
        if hasattr(os, "fchmod"):
            try:
                os.fchmod(fd, 0o600)
            except OSError:
                pass
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fd = None
            json.dump(cache_document(channels, fetched_at), fh, ensure_ascii=False)
            fh.write("\n")
            fh.flush()
            os.fsync(fh.fileno())
        os.chmod(tmp_path, 0o600)
        os.replace(tmp_path, CONFIG_CACHE)
        tmp_path = None
        try:
            os.chmod(CONFIG_CACHE, 0o600)
        except OSError:
            pass
    except Exception as exc:  # noqa: BLE001 - cache is best effort; alerts must still send
        log("cannot write config cache: %s: %s" % (type(exc).__name__, exc))
    finally:
        if fd is not None:
            try:
                os.close(fd)
            except OSError:
                pass
        if tmp_path:
            try:
                os.unlink(tmp_path)
            except OSError:
                pass


def read_config_cache():
    """Return (channels, fetched_at) from ALERT_CONFIG_CACHE or raise ConfigError."""
    if not CONFIG_CACHE:
        raise ConfigError("cache disabled")
    if not os.path.exists(CONFIG_CACHE):
        raise ConfigError("cache missing")
    try:
        with open(CONFIG_CACHE, encoding="utf-8") as fh:
            data = json.load(fh)
    except OSError:
        raise ConfigError("cache unreadable")
    except ValueError:
        raise ConfigError("cache invalid JSON")
    if not isinstance(data, dict) or not isinstance(data.get("channels"), list):
        raise ConfigError("cache invalid structure")
    try:
        channels = normalize_channels(data["channels"])
    except ConfigError:
        raise ConfigError("cache invalid channel config")
    fetched_at = data.get("fetched_at")
    if isinstance(fetched_at, bool) or not isinstance(fetched_at, (int, float)):
        fetched_at = None
    else:
        fetched_at = float(fetched_at)
        if not math.isfinite(fetched_at) or fetched_at <= 0:
            fetched_at = None
    if fetched_at is None:
        try:
            fetched_at = os.path.getmtime(CONFIG_CACHE)
        except OSError:
            fetched_at = time.time()
    return channels, fetched_at


def parse_remote_config(payload):
    if not isinstance(payload, dict):
        raise ConfigError("invalid payload")
    if "code" in payload and payload.get("code") not in (0, "0"):
        raise ConfigError("backend error code")
    data = payload.get("data")
    if not isinstance(data, dict):
        raise ConfigError("invalid payload")
    items = data.get("channels")
    if not isinstance(items, list):
        raise ConfigError("invalid channels list")
    flattened = []
    for index, item in enumerate(items):
        if not isinstance(item, dict):
            raise ConfigError("invalid channel #%d" % (index + 1))
        config = item.get("config")
        if config is None:
            config = {}
        if not isinstance(config, dict):
            raise ConfigError("invalid channel #%d" % (index + 1))
        merged = dict(config)
        for key in ("id", "name", "type"):
            if key in item:
                merged[key] = item[key]
        flattened.append(merged)
    try:
        return normalize_channels(flattened)
    except ConfigError:
        raise ConfigError("invalid channel definition")


def _network_reason(exc):
    reason = getattr(exc, "reason", exc)
    if isinstance(reason, (socket.timeout, TimeoutError)):
        return "timeout"
    if "timed out" in str(reason).lower():
        return "timeout"
    return "connection failed"


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


# The config endpoint is local and carries a bearer token: never route it through
# an environment proxy and never follow redirects (which could leak the token).
_CONFIG_OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}), _NoRedirectHandler)


def fetch_remote_config():
    parts = urllib.parse.urlsplit(CONFIG_URL)
    if parts.scheme.lower() not in ("http", "https") or not parts.netloc:
        raise ConfigError("unsupported config URL")
    headers = {
        "Accept": "application/json",
        "Authorization": "Bearer " + CONFIG_TOKEN,
        "User-Agent": "dwz-alert-gateway/1.38",
    }
    req = urllib.request.Request(CONFIG_URL, headers=headers, method="GET")
    try:
        resp = _CONFIG_OPENER.open(req, timeout=CONFIG_TIMEOUT)
        try:
            status = getattr(resp, "status", None)
            if status is None:
                status = resp.getcode()
            raw = resp.read(CONFIG_MAX_BYTES + 1)
        finally:
            resp.close()
    except urllib.error.HTTPError as exc:
        code = exc.code
        try:
            exc.close()
        except Exception:  # noqa: BLE001
            pass
        raise ConfigError("HTTP %s" % code)
    except urllib.error.URLError as exc:
        raise ConfigError("network error: %s" % _network_reason(exc))
    except (OSError, ValueError) as exc:
        raise ConfigError("network error: %s" % _network_reason(exc))
    if status < 200 or status >= 300:
        raise ConfigError("HTTP %s" % status)
    if len(raw) > CONFIG_MAX_BYTES:
        raise ConfigError("response too large")
    try:
        payload = json.loads(raw.decode("utf-8"))
    except (ValueError, UnicodeDecodeError):
        raise ConfigError("invalid JSON")
    return parse_remote_config(payload)


class ConfigState(object):
    def __init__(self):
        self.lock = threading.RLock()
        self.attempt_at = None
        self.channels = []
        self.source = "none"
        self.fetched_at = None
        self.has_remote_cache = False
        self.config_error = None
        self.last_attempt_failed = False
        self.last_failure_log_at = 0.0

    def _log_failure(self, reason, source, cache_note):
        now = time.time()
        if now - self.last_failure_log_at < REMOTE_FAILURE_LOG_INTERVAL:
            return
        self.last_failure_log_at = now
        if source == "cache":
            using = "cache"
        elif source == "file":
            using = "local channels file"
        else:
            using = "no channels (audit log only)"
        message = "remote config unavailable (%s), using %s" % (reason, using)
        if cache_note and source != "cache":
            message += " [%s]" % cache_note
        log(message)

    def _refresh_locked(self):
        try:
            channels = fetch_remote_config()
        except Exception as exc:  # noqa: BLE001 - remote failure must never fail alerts
            reason = str(exc) if isinstance(exc, ConfigError) else type(exc).__name__
            cache_note = None
            if self.has_remote_cache:
                channels = self.channels
                fetched_at = self.fetched_at
                source = "cache"
            else:
                try:
                    channels, fetched_at = read_config_cache()
                    source = "cache"
                    self.has_remote_cache = True
                except ConfigError as cache_exc:
                    cache_note = str(cache_exc)
                    try:
                        channels, exists = load_local_channels()
                    except ConfigError as local_exc:
                        self.channels = []
                        self.source = "none"
                        self.fetched_at = None
                        self.has_remote_cache = False
                        self.config_error = str(local_exc)
                        self.last_attempt_failed = True
                        self.attempt_at = time.time()
                        self._log_failure(reason, "none", cache_note)
                        return
                    self.has_remote_cache = False
                    if exists:
                        source = "file"
                        fetched_at = None
                    else:
                        source = "none"
                        fetched_at = None
            self.channels = channels
            self.source = source
            self.fetched_at = fetched_at
            self.config_error = None
            self.last_attempt_failed = True
            self.attempt_at = time.time()
            self._log_failure(reason, source, cache_note)
            return

        fetched_at = time.time()
        self.channels = channels
        self.source = "remote"
        self.fetched_at = fetched_at
        self.has_remote_cache = True
        self.config_error = None
        self.attempt_at = fetched_at
        if self.last_attempt_failed:
            log("remote config available again, channels=%d" % len(channels))
        self.last_attempt_failed = False
        write_config_cache(channels, fetched_at)

    def snapshot(self):
        with self.lock:
            now = time.time()
            if self.attempt_at is None or now - self.attempt_at >= CONFIG_TTL:
                self._refresh_locked()
            if self.config_error is not None:
                raise ConfigError(self.config_error)
            now = time.time()
            age = None
            if self.source in ("remote", "cache") and self.fetched_at is not None:
                age = round(max(0.0, now - self.fetched_at), 1)
            return {"channels": self.channels, "source": self.source, "cache_age_seconds": age}


_CONFIG_STATE = ConfigState()


def get_config_snapshot():
    if not CONFIG_URL:
        channels, exists = load_local_channels()
        return {"channels": channels, "source": "file" if exists else "none", "cache_age_seconds": None}
    return _CONFIG_STATE.snapshot()


def load_channels():
    return get_config_snapshot()["channels"]


def safe_endpoint(url):
    """Return a log-safe scheme://host[:port]/path label without query or userinfo."""
    try:
        parts = urllib.parse.urlsplit(url)
        host = parts.hostname
        if not host:
            return "(configured)"
        if ":" in host:
            host = "[" + host + "]"
        try:
            port = parts.port
        except ValueError:
            port = None
        if port is not None:
            host = "%s:%d" % (host, port)
        return "%s://%s%s" % (parts.scheme or "?", host, parts.path or "")
    except Exception:  # noqa: BLE001
        return "(configured)"


def build_message(payload):
    alerts = payload.get("alerts")
    if not isinstance(alerts, list):
        alerts = []
    status = str(payload.get("status") or "")
    if status not in ("firing", "resolved"):
        status = "resolved" if alerts and all(a.get("status") == "resolved" for a in alerts) else "firing"
    names = []
    for alert in alerts:
        labels = alert.get("labels") or {}
        name = labels.get("alertname") or "UnknownAlert"
        if name not in names:
            names.append(name)
    if not names:
        names = ["NoAlerts"]
    prefix = "告警" if status == "firing" else "恢复"
    shown = "、".join(names[:3])
    if len(names) > 3:
        shown += " 等 %d 项" % len(names)
    title = "DWZ %s：%s" % (prefix, shown)

    md_lines, text_lines = [], []
    for alert in alerts:
        labels = alert.get("labels") or {}
        annotations = alert.get("annotations") or {}
        state = alert.get("status") or ""
        head = "%s (%s)%s" % (
            labels.get("alertname", "?"),
            labels.get("severity", "?"),
            (" [" + state + "]") if state else "",
        )
        md_lines.append("- **%s**" % head)
        text_lines.append("- " + head)
        for key in ("summary", "description"):
            value = annotations.get(key)
            if value:
                md_lines.append("  - %s: %s" % (key, value))
                text_lines.append("  - %s: %s" % (key, value))
        for key in ("instance", "job", "service"):
            if labels.get(key):
                md_lines.append("  - %s: %s" % (key, labels[key]))
                text_lines.append("  - %s: %s" % (key, labels[key]))
        if alert.get("startsAt"):
            md_lines.append("  - startsAt: %s" % alert["startsAt"])
            text_lines.append("  - startsAt: %s" % alert["startsAt"])
        ends = alert.get("endsAt") or ""
        if ends and not ends.startswith("0001-"):
            md_lines.append("  - endsAt: %s" % ends)
            text_lines.append("  - endsAt: %s" % ends)
    if not md_lines:
        md_lines = ["- (no alert details)"]
        text_lines = ["- (no alert details)"]
    return {
        "title": clip(title, 160),
        "body_md": clip("\n".join(md_lines), 3600),
        "body_text": clip("\n".join(text_lines), 3600),
        "status": status,
        "alerts": alerts,
    }


def post_json(url, payload, headers=None):
    data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
    hdrs = {"Content-Type": "application/json; charset=UTF-8"}
    if headers:
        hdrs.update(headers)
    req = urllib.request.Request(url, data=data, method="POST", headers=hdrs)
    try:
        with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
            raw = resp.read(262144).decode("utf-8", "replace")
            try:
                return resp.status, (json.loads(raw) if raw else {})
            except ValueError:
                return resp.status, raw
    except urllib.error.HTTPError as exc:
        raw = exc.read(65536).decode("utf-8", "replace")
        try:
            return exc.code, json.loads(raw)
        except ValueError:
            return exc.code, raw


def provider_ok(typ, status, body):
    if status < 200 or status >= 300:
        return False, "HTTP %s" % status
    if typ == "webhook":
        return True, "ok"
    if not isinstance(body, dict):
        return False, "provider returned non-JSON response"
    if typ in ("wecom", "dingtalk"):
        if body.get("errcode") == 0:
            return True, "ok"
        return False, str(body.get("errmsg") or body.get("msg") or "provider error")
    if typ == "feishu":
        if body.get("code") == 0 or body.get("StatusCode") == 0:
            return True, "ok"
        return False, str(body.get("msg") or body.get("StatusMessage") or "provider error")
    if typ == "telegram":
        if body.get("ok") is True:
            return True, "ok"
        return False, str(body.get("description") or "provider error")
    if typ == "wxpusher":
        if body.get("success") is True or body.get("code") == 1000:
            return True, "ok"
        return False, str(body.get("msg") or "provider error")
    return False, "unsupported channel type"


def send_channel(channel, message):
    typ = channel["type"]
    title = message["title"]
    status = message["status"]

    if typ == "wecom":
        url = str(channel.get("url") or "")
        if not url:
            return False, "url missing"
        content = "## %s\n%s" % (title, message["body_md"])
        st, body = post_json(url, {"msgtype": "markdown", "markdown": {"content": content}})
        return provider_ok(typ, st, body)

    if typ == "dingtalk":
        url = str(channel.get("url") or "")
        if not url:
            return False, "url missing"
        content = "### %s\n\n%s" % (title, message["body_md"])
        payload = {"msgtype": "markdown", "markdown": {"title": title, "text": content}}
        at = {}
        mobiles = channel.get("at_mobiles") or []
        if isinstance(mobiles, list) and mobiles:
            at["atMobiles"] = [str(m) for m in mobiles]
        if channel.get("at_all"):
            at["isAtAll"] = True
        elif at:
            at["isAtAll"] = False
        if at:
            payload["at"] = at
        st, body = post_json(url, payload)
        return provider_ok(typ, st, body)

    if typ == "feishu":
        url = str(channel.get("url") or "")
        if not url:
            return False, "url missing"
        content = message["body_md"]
        if channel.get("at_all"):
            content += "\n<at id=all></at>"
        card = {
            "msg_type": "interactive",
            "card": {
                "schema": "2.0",
                "config": {
                    "update_multi": True,
                    "style": {
                        "text_size": {
                            "normal_v2": {"default": "normal", "pc": "normal", "mobile": "heading"}
                        }
                    },
                },
                "header": {
                    "title": {"tag": "plain_text", "content": title},
                    "subtitle": {"tag": "plain_text", "content": ""},
                    "template": "red" if status == "firing" else "green",
                    "padding": "12px 12px 12px 12px",
                },
                "body": {
                    "direction": "vertical",
                    "padding": "12px 12px 12px 12px",
                    "elements": [
                        {
                            "tag": "markdown",
                            "content": content,
                            "text_align": "left",
                            "text_size": "normal_v2",
                            "margin": "0px 0px 0px 0px",
                        }
                    ],
                },
            },
        }
        st, body = post_json(url, card)
        return provider_ok(typ, st, body)

    if typ == "telegram":
        token = str(channel.get("bot_token") or "")
        chat_id = str(channel.get("chat_id") or "")
        if not token or not chat_id:
            return False, "bot_token/chat_id missing"
        base = str(channel.get("api_base") or "https://api.telegram.org").rstrip("/")
        text = "<b>%s</b>\n%s" % (html.escape(title), html.escape(message["body_text"]))
        payload = {
            "chat_id": chat_id,
            "text": text,
            "parse_mode": "HTML",
            "disable_web_page_preview": True,
        }
        try:
            topic_id = int(channel.get("topic_id") or 0)
        except (TypeError, ValueError):
            topic_id = 0
        if topic_id > 0:
            payload["message_thread_id"] = topic_id
        st, body = post_json(base + "/bot" + token + "/sendMessage", payload)
        return provider_ok(typ, st, body)

    if typ == "wxpusher":
        token = str(channel.get("app_token") or "")
        uids = channel.get("uids") or []
        topic_ids = channel.get("topic_ids") or []
        if isinstance(uids, str):
            uids = [uids]
        if isinstance(topic_ids, str):
            topic_ids = [topic_ids]
        if not token or (not uids and not topic_ids):
            return False, "app_token and uids/topic_ids required"
        base = str(channel.get("api_base") or "https://wxpusher.zjiecode.com").rstrip("/")
        payload = {
            "appToken": token,
            "content": message["body_md"],
            "summary": clip(title, 20),
            "contentType": 3,
            "uids": uids,
            "topicIds": topic_ids,
        }
        st, body = post_json(base + "/api/send/message", payload)
        return provider_ok(typ, st, body)

    if typ == "webhook":
        url = str(channel.get("url") or "")
        if not url:
            return False, "url missing"
        method = str(channel.get("method") or "POST").upper()
        headers = channel.get("headers") or {}
        if not isinstance(headers, dict):
            return False, "headers must be an object"
        headers = {str(k): str(v) for k, v in headers.items()}
        content_type = str(channel.get("content_type") or "application/json")
        template = channel.get("body_template")
        if template:
            escaped_title = json.dumps(title, ensure_ascii=False)[1:-1]
            escaped_content = json.dumps(message["body_md"], ensure_ascii=False)[1:-1]
            body_str = str(template).replace("{title}", escaped_title).replace("{content}", escaped_content).replace("{status}", status)
        else:
            body_str = json.dumps(
                {
                    "title": title,
                    "content": message["body_md"],
                    "text": message["body_text"],
                    "status": status,
                    "alerts": message["alerts"],
                },
                ensure_ascii=False,
            )
        try:
            if method == "GET":
                sep = "&" if "?" in url else "?"
                query = urllib.parse.urlencode({"title": title, "content": message["body_md"], "status": status})
                req = urllib.request.Request(url + sep + query, method="GET", headers=headers)
            else:
                hdrs = {"Content-Type": content_type}
                hdrs.update(headers)
                req = urllib.request.Request(url, data=body_str.encode("utf-8"), method=method, headers=hdrs)
            with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
                return provider_ok("webhook", resp.status, resp.read(8192).decode("utf-8", "replace"))
        except urllib.error.HTTPError as exc:
            return False, "HTTP %s" % exc.code

    return False, "unsupported channel type"


class ThreadedHTTPServer(ThreadingMixIn, HTTPServer):
    daemon_threads = True
    allow_reuse_address = True


class Handler(BaseHTTPRequestHandler):
    def log_message(self, fmt, *args):
        log(fmt % args)

    def _json(self, code, payload):
        data = json.dumps(payload, ensure_ascii=False).encode("utf-8")
        self.send_response(code)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path != "/health":
            self._json(404, {"error": "not found"})
            return
        try:
            snapshot = get_config_snapshot()
            channels = snapshot["channels"]
            self._json(200, {
                "status": "ok",
                "channels": len(channels),
                "channel_names": [c["name"] for c in channels],
                "source": snapshot["source"],
                "cache_age_seconds": snapshot["cache_age_seconds"],
            })
        except ConfigError as exc:
            self._json(200, {
                "status": "config_error",
                "channels": 0,
                "channel_names": [],
                "source": "none",
                "cache_age_seconds": None,
                "error": str(exc),
            })

    def do_POST(self):
        if self.path != "/alerts":
            self._json(404, {"error": "not found"})
            return
        try:
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(min(length, 2 * 1024 * 1024))
            payload = json.loads(raw.decode("utf-8"))
            if not isinstance(payload, dict):
                raise ValueError("payload must be an object")
        except Exception as exc:  # noqa: BLE001
            self._json(400, {"error": "bad alertmanager payload: %s" % exc})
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
            log("cannot write alert audit log: %s" % exc)
            self._json(500, {"error": "cannot write audit log"})
            return

        message = build_message(payload)
        try:
            channels = get_config_snapshot()["channels"]
        except ConfigError as exc:
            log("channel config error: %s" % exc)
            self._json(502, {"status": "config_error", "error": str(exc)})
            return

        results = []
        all_ok = True
        for channel in channels:
            try:
                ok, detail = send_channel(channel, message)
            except Exception as exc:  # noqa: BLE001 - keep gateway alive on channel failures
                ok, detail = False, type(exc).__name__ + ": " + str(getattr(exc, "reason", exc))
            results.append({"name": channel["name"], "type": channel["type"], "ok": bool(ok), "detail": clip(detail, 160)})
            log("channel=%s type=%s ok=%s detail=%s" % (channel["name"], channel["type"], ok, clip(detail, 160)))
            if not ok:
                all_ok = False
        if channels:
            log("dispatched status=%s channels=%d ok=%s" % (message["status"], len(channels), all_ok))
        if not all_ok:
            # Tell Alertmanager to retry the group; at-least-once is preferable to
            # silently losing an alert when a channel is down.
            self._json(502, {"status": "partial_failure", "channel_results": results})
            return
        self._json(200, {"status": "received", "channels": len(channels), "channel_results": results})


if __name__ == "__main__":
    server = ThreadedHTTPServer((HOST, PORT), Handler)
    if CONFIG_URL:
        log("listening on %s:%d, log=%s, config=remote endpoint=%s, cache=%s, ttl=%ss, timeout=%ss" % (
            HOST, PORT, LOG_PATH, safe_endpoint(CONFIG_URL), CONFIG_CACHE or "(disabled)", CONFIG_TTL, CONFIG_TIMEOUT))
        if not CONFIG_TOKEN:
            log("warning: ALERT_CONFIG_TOKEN is empty; remote config requests will be rejected until it is set")
        if not CONFIG_CACHE:
            log("warning: ALERT_CONFIG_CACHE is empty; remote channels are only cached in memory")
    else:
        log("listening on %s:%d, log=%s, config=file channels=%s" % (HOST, PORT, LOG_PATH, CHANNELS_FILE))
    try:
        server.serve_forever()
    except KeyboardInterrupt:
        pass
