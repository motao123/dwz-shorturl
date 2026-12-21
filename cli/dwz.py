#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""DWZ ShortURL 命令行管理工具（v1.20，零第三方依赖）。

基于官方 Python SDK 调用公开 API v1，用于脚本化建链、批量导入/导出与查看统计：

  export DWZ_BASE_URL=https://s.example.com
  export DWZ_API_KEY=dwz_xxxxxxxxxxxxxxxx

  python3 cli/dwz.py create https://example.com/a --custom promo01
  python3 cli/dwz.py batch https://example.com/a https://example.com/b
  python3 cli/dwz.py list --page 1 --per-page 20
  python3 cli/dwz.py get promo01
  python3 cli/dwz.py renew promo01 --expire-days 30
  python3 cli/dwz.py delete promo01
  python3 cli/dwz.py export --format csv --output links.csv
  python3 cli/dwz.py import links.csv
  python3 cli/dwz.py health
  python3 cli/dwz.py config set base-url https://s.example.com
  python3 cli/dwz.py config set api-key dwz_xxx
  python3 cli/dwz.py config get
  python3 cli/dwz.py analytics overview
  python3 cli/dwz.py analytics trend --days 7 --granularity day
  python3 cli/dwz.py analytics top --limit 10
  python3 cli/dwz.py analytics clicks --uid promo01 --per-page 50
  python3 cli/dwz.py analytics link 42

配置优先级：命令行参数 > 环境变量（DWZ_BASE_URL / DWZ_API_KEY）> 配置文件
（~/.config/dwz-shorturl/config.json，可用 DWZ_CONFIG_PATH 覆盖）> 默认值。
`config get/set/unset/list` 管理本机 CLI 配置（不是服务端系统配置；系统配置
需管理员在管理台修改，API 密钥不授予系统配置权限）。

加 --json（或设置 DWZ_CLI_JSON=1）输出完整 JSON，便于与 jq 等工具组合；
API 失败时在 stderr 打印错误信息并以非零码退出。
"""
from __future__ import annotations

import argparse
import csv
import io
import json
import os
import sys

_HERE = os.path.dirname(os.path.abspath(__file__))
_SDK_DIR = os.path.normpath(os.path.join(_HERE, "..", "sdk", "python"))
if _SDK_DIR not in sys.path:
    sys.path.insert(0, _SDK_DIR)

from dwz_shorturl import DwzApiError, DwzShortUrlClient  # noqa: E402

CONFIG_KEYS = ("base_url", "api_key", "timeout")


def _config_path() -> str:
    override = os.environ.get("DWZ_CONFIG_PATH", "").strip()
    if override:
        return override
    return os.path.join(os.path.expanduser("~"), ".config", "dwz-shorturl", "config.json")


def _load_file_config() -> dict:
    path = _config_path()
    try:
        with open(path, "r", encoding="utf-8") as fh:
            data = json.load(fh)
        return data if isinstance(data, dict) else {}
    except (OSError, ValueError):
        return {}


def _save_file_config(cfg: dict) -> str:
    path = _config_path()
    parent = os.path.dirname(os.path.abspath(path))
    if parent:
        os.makedirs(parent, exist_ok=True)
    tmp = path + ".tmp"
    with open(tmp, "w", encoding="utf-8") as fh:
        json.dump(cfg, fh, ensure_ascii=False, indent=2, sort_keys=True)
    try:
        os.chmod(tmp, 0o600)
    except OSError:
        pass
    os.replace(tmp, path)
    return path


def _mask_secret(value: str) -> str:
    if not value:
        return ""
    if len(value) <= 8:
        return "*" * len(value)
    return value[:4] + "*" * (len(value) - 8) + value[-4:]


def _common_parser() -> argparse.ArgumentParser:
    # default=argparse.SUPPRESS：同一组参数同时挂在根命令与每个子命令上，
    # 若子命令里写死默认值，会把用户在子命令之前传入的 --json/--base-url 覆盖回默认。
    # 统一在 main() 解析完成后补齐缺省值，这样 --json 放在子命令前后都生效。
    p = argparse.ArgumentParser(add_help=False)
    p.add_argument("--base-url", default=argparse.SUPPRESS, help="服务地址（默认 $DWZ_BASE_URL / 配置文件 / http://localhost）")
    p.add_argument("--api-key", default=argparse.SUPPRESS, help="API 密钥（默认 $DWZ_API_KEY / 配置文件）")
    p.add_argument("--json", action="store_true", default=argparse.SUPPRESS, help="输出完整 JSON")
    p.add_argument("--timeout", type=float, default=argparse.SUPPRESS, help="请求超时秒数（默认 15）")
    return p


def _apply_defaults(args: argparse.Namespace) -> None:
    file_cfg = _load_file_config()
    env_base = os.environ.get("DWZ_BASE_URL", "").strip()
    env_key = os.environ.get("DWZ_API_KEY", "").strip()
    file_timeout = file_cfg.get("timeout")
    try:
        timeout_val = float(file_timeout) if file_timeout is not None else 15.0
    except (TypeError, ValueError):
        timeout_val = 15.0
    defaults = {
        "base_url": env_base or str(file_cfg.get("base_url") or "http://localhost"),
        "api_key": env_key or str(file_cfg.get("api_key") or ""),
        "json": os.environ.get("DWZ_CLI_JSON", "") in ("1", "true", "yes"),
        "timeout": timeout_val,
    }
    for key, value in defaults.items():
        if not hasattr(args, key):
            setattr(args, key, value)


def build_parser() -> argparse.ArgumentParser:
    common = _common_parser()
    parser = argparse.ArgumentParser(
        prog="dwz",
        description="DWZ ShortURL 命令行管理工具（公开 API v1）",
        parents=[common],
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_create = sub.add_parser("create", parents=[common], help="创建单条短链")
    p_create.add_argument("url", help="目标长网址")
    p_create.add_argument("--custom", default=None, help="自定义短码（3-16 位小写字母、数字、连字符或下划线）")
    p_create.add_argument("--expire-days", type=int, default=None, help="有效期天数（0/1/7/30/365）")
    p_create.add_argument("--password", default=None, help="访问密码")
    p_create.add_argument("--domain-id", type=int, default=None, help="绑定域名 ID")
    p_create.add_argument("--start-at", default=None, help="生效时间（YYYY-MM-DD HH:MM:SS 或 RFC3339）")
    p_create.add_argument("--max-visits", type=int, default=None, help="最大访问次数（1 = 一次性链接）")

    p_batch = sub.add_parser("batch", parents=[common], help="批量创建短链（1-100 条）")
    p_batch.add_argument("urls", nargs="+", help="目标长网址列表")
    p_batch.add_argument("--domain-id", type=int, default=None, help="绑定域名 ID")

    p_list = sub.add_parser("list", parents=[common], help="分页列出短链")
    p_list.add_argument("--page", type=int, default=None)
    p_list.add_argument("--per-page", type=int, default=None)

    p_get = sub.add_parser("get", parents=[common], help="查看单条短链")
    p_get.add_argument("uid", help="短码 uid")

    p_renew = sub.add_parser("renew", parents=[common], help="为已过期短链续期")
    p_renew.add_argument("uid", help="短码 uid")
    p_renew.add_argument("--expire-days", type=int, default=30, help="续期天数（默认 30）")

    p_delete = sub.add_parser("delete", parents=[common], help="删除单条短链")
    p_delete.add_argument("uid", help="短码 uid")

    p_export = sub.add_parser("export", parents=[common], help="导出全部短链（CSV / JSON）")
    p_export.add_argument("--format", choices=["csv", "json"], default="csv", help="导出格式（默认 csv）")
    p_export.add_argument("--output", "-o", default=None, help="输出文件路径（省略则写到标准输出）")
    p_export.add_argument("--per-page", type=int, default=100, help="分页大小（1-100，默认 100）")
    p_export.add_argument("--max-items", type=int, default=100000, help="最多导出条数（安全上限）")

    p_import = sub.add_parser("import", parents=[common], help="从 CSV / JSON 文件批量导入短链（每批最多 100 条）")
    p_import.add_argument("file", help="CSV（可带 url 表头，或首列即网址）或 JSON（字符串数组 / [{url,long_url,target,link}]）")
    p_import.add_argument("--domain-id", type=int, default=None, help="绑定域名 ID")

    p_health = sub.add_parser("health", parents=[common], help="服务健康检查（GET /health，无需 API 密钥）")

    p_config = sub.add_parser("config", parents=[common], help="管理本机 CLI 配置（base_url / api_key / timeout）")
    csub = p_config.add_subparsers(dest="config_command", required=True)
    p_cget = csub.add_parser("get", parents=[common], help="读取生效配置（或单个键）")
    p_cget.add_argument("key", nargs="?", choices=CONFIG_KEYS, default=None)
    csub.add_parser("list", parents=[common], help="列出配置文件与生效配置（密钥脱敏）")
    p_cset = csub.add_parser("set", parents=[common], help="写入配置文件")
    p_cset.add_argument("key", choices=CONFIG_KEYS)
    p_cset.add_argument("value")
    p_cunset = csub.add_parser("unset", parents=[common], help="从配置文件删除一个键")
    p_cunset.add_argument("key", choices=CONFIG_KEYS)

    p_analytics = sub.add_parser("analytics", parents=[common], help="只读统计（需 analytics.read 权限）")
    asub = p_analytics.add_subparsers(dest="analytics_command", required=True)
    asub.add_parser("overview", parents=[common], help="统计概览")
    p_trend = asub.add_parser("trend", parents=[common], help="点击趋势")
    p_trend.add_argument("--granularity", choices=["hour", "day", "month"], default=None)
    p_trend.add_argument("--days", type=int, default=None)
    p_trend.add_argument("--date-from", default=None)
    p_trend.add_argument("--date-to", default=None)
    p_top = asub.add_parser("top", parents=[common], help="点击 Top N")
    p_top.add_argument("--limit", type=int, default=None)
    p_countries = asub.add_parser("countries", parents=[common], help="国家/地区分布")
    p_countries.add_argument("--limit", type=int, default=None)
    p_referrers = asub.add_parser("referrers", parents=[common], help="来源类型分布")
    p_referrers.add_argument("--limit", type=int, default=None)
    p_clicks = asub.add_parser("clicks", parents=[common], help="点击明细分页（Bot 已排除）")
    p_clicks.add_argument("--uid", default=None, help="按短码过滤")
    p_clicks.add_argument("--link-id", type=int, default=None, help="按短链数字 ID 过滤")
    p_clicks.add_argument("--date-from", default=None, help="开始日期 YYYY-MM-DD")
    p_clicks.add_argument("--date-to", default=None, help="结束日期 YYYY-MM-DD")
    p_clicks.add_argument("--page", type=int, default=None)
    p_clicks.add_argument("--per-page", type=int, default=None)
    p_link = asub.add_parser("link", parents=[common], help="单链统计")
    p_link.add_argument("id", type=int, help="短链数字 ID")
    return parser


def _emit(data, as_json: bool) -> None:
    if as_json:
        print(json.dumps(data, ensure_ascii=False, indent=2))
        return
    if isinstance(data, dict):
        for key in ("uid", "short_url", "long_url", "expired_at", "created_at"):
            if key in data and data[key] is not None:
                print("%s: %s" % (key, data[key]))
        if "results" in data and isinstance(data["results"], list):
            for row in data["results"]:
                if isinstance(row, dict):
                    print("%s\t%s" % (row.get("uid", ""), row.get("short_url", "")))
            errors = data.get("errors") or []
            print("成功 %d 条，失败 %d 条" % (len([r for r in data["results"] if isinstance(r, dict) and r.get("short_url")]), len(errors)))
            for err in errors:
                print("  ! %s" % err, file=sys.stderr)
            return
        if "list" in data and isinstance(data["list"], list):
            for row in data["list"]:
                if isinstance(row, dict):
                    print("%s\t%s\t%s\tclicks=%s" % (row.get("uid", ""), row.get("short_url", ""), row.get("long_url", ""), row.get("clicks", 0)))
            print("共 %s 条（page=%s, per_page=%s）" % (data.get("total"), data.get("page"), data.get("per_page")))
            return
        # Fallback readable key: value lines for generic analytics payloads.
        for key, value in data.items():
            if isinstance(value, (dict, list)):
                print("%s: %s" % (key, json.dumps(value, ensure_ascii=False)))
            else:
                print("%s: %s" % (key, value))
        return
    if isinstance(data, list):
        for row in data:
            print(json.dumps(row, ensure_ascii=False))
        return
    if data is not None:
        print(data)


def _fetch_all_links(client: DwzShortUrlClient, per_page: int = 100, max_items: int = 100000) -> list:
    per_page = max(1, min(100, int(per_page or 100)))
    items = []
    page = 1
    while len(items) < max_items:
        data = client.list_short_urls(page=page, per_page=per_page) or {}
        rows = data.get("list") or []
        if not rows:
            break
        items.extend(rows)
        total = int(data.get("total") or 0)
        if len(items) >= total or len(rows) < per_page:
            break
        page += 1
    return items[:max_items]


def _load_import_urls(path: str) -> list:
    with open(path, "r", encoding="utf-8-sig") as fh:
        content = fh.read().strip()
    if not content:
        raise ValueError("导入文件为空")
    if content[0] in "[{":
        doc = json.loads(content)
        if isinstance(doc, dict):
            doc = doc.get("links") or doc.get("data") or doc.get("items") or []
        urls = []
        for row in doc if isinstance(doc, list) else []:
            if isinstance(row, str):
                val = row.strip()
            elif isinstance(row, dict):
                val = str(row.get("url") or row.get("long_url") or row.get("longurl") or row.get("target") or row.get("link") or "").strip()
            else:
                val = ""
            if val:
                urls.append(val)
        return urls
    rows = list(csv.reader(io.StringIO(content)))
    if not rows:
        return []
    start = 0
    first = [c.strip().lower() for c in rows[0]]
    if first and first[0] in ("url", "long_url", "target", "link"):
        start = 1
    urls = []
    for row in rows[start:]:
        if row and row[0].strip() and not row[0].strip().startswith("#"):
            urls.append(row[0].strip())
    return urls


def _handle_config(args, parser) -> int:
    file_cfg = _load_file_config()
    cmd = args.config_command
    if cmd == "set":
        value = args.value
        if args.key == "timeout":
            try:
                value = float(value)
                if value <= 0:
                    raise ValueError
            except ValueError:
                print("错误：timeout 必须为正数", file=sys.stderr)
                return 2
        file_cfg[args.key] = value
        path = _save_file_config(file_cfg)
        _emit({"config_path": path, "key": args.key, "value": _mask_secret(str(value)) if args.key == "api_key" else value}, args.json)
        return 0
    if cmd == "unset":
        existed = args.key in file_cfg
        file_cfg.pop(args.key, None)
        path = _save_file_config(file_cfg)
        _emit({"config_path": path, "key": args.key, "removed": existed}, args.json)
        return 0
    # get / list
    effective = {"base_url": args.base_url, "api_key": args.api_key, "timeout": args.timeout}
    if cmd == "get" and args.key:
        _emit({"key": args.key, "value": effective[args.key], "config_path": _config_path()}, args.json)
        return 0
    masked_file = dict(file_cfg)
    if "api_key" in masked_file:
        masked_file["api_key"] = _mask_secret(str(masked_file["api_key"]))
    _emit({
        "config_path": _config_path(),
        "effective": {
            "base_url": effective["base_url"],
            "api_key": _mask_secret(str(effective["api_key"])),
            "timeout": effective["timeout"],
        },
        "file": masked_file,
    }, args.json)
    return 0


def main(argv=None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    _apply_defaults(args)

    if args.command == "config":
        return _handle_config(args, parser)

    need_key = args.command not in ("health",)
    if need_key and not args.api_key:
        print("错误：缺少 API 密钥，请通过 --api-key、环境变量 DWZ_API_KEY 或 `dwz config set api_key <key>` 提供", file=sys.stderr)
        return 2
    try:
        client = DwzShortUrlClient(args.base_url, args.api_key or "not-needed", timeout=args.timeout)
    except ValueError as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 2
    try:
        if args.command == "health":
            data = client.health()
        elif args.command == "create":
            opts = {
                "custom": args.custom,
                "expire_days": args.expire_days,
                "password": args.password,
                "domain_id": args.domain_id,
                "start_at": args.start_at,
                "max_visits": args.max_visits,
            }
            data = client.create_short_url(args.url, **{k: v for k, v in opts.items() if v is not None})
        elif args.command == "batch":
            opts = {"domain_id": args.domain_id}
            data = client.batch_create_short_urls(args.urls, **{k: v for k, v in opts.items() if v is not None})
        elif args.command == "list":
            data = client.list_short_urls(page=args.page, per_page=args.per_page)
        elif args.command == "get":
            data = client.get_short_url(args.uid)
        elif args.command == "renew":
            data = client.renew_short_url(args.uid, expire_days=args.expire_days)
        elif args.command == "delete":
            data = client.delete_short_url(args.uid)
        elif args.command == "export":
            links = _fetch_all_links(client, per_page=args.per_page, max_items=args.max_items)
            if args.format == "json":
                text = json.dumps(links, ensure_ascii=False, indent=2) + "\n"
            else:
                buf = io.StringIO()
                writer = csv.writer(buf, lineterminator="\n")
                writer.writerow(["uid", "short_url", "long_url", "title", "clicks", "status", "created_at"])
                for row in links:
                    writer.writerow([
                        row.get("uid", ""), row.get("short_url", ""), row.get("long_url", ""),
                        row.get("title") or "", row.get("clicks", 0), row.get("status", ""), row.get("created_at", ""),
                    ])
                text = buf.getvalue()
            if args.output:
                with open(args.output, "w", encoding="utf-8-sig" if args.format == "csv" else "utf-8", newline="") as fh:
                    fh.write(text)
                _emit({"exported": len(links), "format": args.format, "output": args.output}, args.json)
            else:
                sys.stdout.write(text)
            return 0
        elif args.command == "import":
            urls = _load_import_urls(args.file)
            if not urls:
                print("错误：导入文件中没有可导入的网址", file=sys.stderr)
                return 2
            results = []
            errors = []
            for start in range(0, len(urls), 100):
                chunk = urls[start:start + 100]
                opts = {"domain_id": args.domain_id}
                res = client.batch_create_short_urls(chunk, **{k: v for k, v in opts.items() if v is not None}) or {}
                results.extend(res.get("results") or [])
                errors.extend(res.get("errors") or [])
            data = {"results": results, "errors": errors, "total": len(results)}
        elif args.command == "analytics":
            cmd = args.analytics_command
            if cmd == "overview":
                data = client.analytics_overview()
            elif cmd == "trend":
                data = client.analytics_trend(
                    granularity=args.granularity, days=args.days, date_from=args.date_from, date_to=args.date_to
                )
            elif cmd == "top":
                data = client.analytics_top(limit=args.limit)
            elif cmd == "countries":
                data = client.analytics_countries(limit=args.limit)
            elif cmd == "referrers":
                data = client.analytics_referrer_types(limit=args.limit)
            elif cmd == "clicks":
                data = client.analytics_clicks(
                    uid=args.uid, link_id=args.link_id, date_from=args.date_from, date_to=args.date_to,
                    page=args.page, per_page=args.per_page,
                )
            else:
                data = client.analytics_link(args.id)
        else:  # pragma: no cover - argparse enforces required subcommands
            parser.print_help()
            return 2
    except DwzApiError as exc:
        print("错误：%s（HTTP %s%s）" % (exc, exc.status, "" if exc.code is None else ", code=%s" % exc.code), file=sys.stderr)
        return 1
    except (OSError, ValueError) as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 2
    _emit(data, args.json)
    return 0


if __name__ == "__main__":
    sys.exit(main())
