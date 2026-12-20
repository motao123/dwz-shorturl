#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""DWZ ShortURL 命令行管理工具（v1.18，零第三方依赖）。

基于官方 Python SDK 调用公开 API v1，用于脚本化建链、批量导入/清理与查看统计：

  export DWZ_BASE_URL=https://s.example.com
  export DWZ_API_KEY=dwz_xxxxxxxxxxxxxxxx

  python3 cli/dwz.py create https://example.com/a --custom promo01
  python3 cli/dwz.py batch https://example.com/a https://example.com/b
  python3 cli/dwz.py list --page 1 --per-page 20
  python3 cli/dwz.py get promo01
  python3 cli/dwz.py renew promo01 --expire-days 30
  python3 cli/dwz.py delete promo01
  python3 cli/dwz.py analytics overview
  python3 cli/dwz.py analytics trend --days 7 --granularity day
  python3 cli/dwz.py analytics top --limit 10
  python3 cli/dwz.py analytics link 42

加 --json（或设置 DWZ_CLI_JSON=1）输出完整 JSON，便于与 jq 等工具组合；
API 失败时在 stderr 打印错误信息并以非零码退出。
"""
from __future__ import annotations

import argparse
import json
import os
import sys

_HERE = os.path.dirname(os.path.abspath(__file__))
_SDK_DIR = os.path.normpath(os.path.join(_HERE, "..", "sdk", "python"))
if _SDK_DIR not in sys.path:
    sys.path.insert(0, _SDK_DIR)

from dwz_shorturl import DwzApiError, DwzShortUrlClient  # noqa: E402


def _common_parser() -> argparse.ArgumentParser:
    # default=argparse.SUPPRESS：同一组参数同时挂在根命令与每个子命令上，
    # 若子命令里写死默认值，会把用户在子命令之前传入的 --json/--base-url 覆盖回默认。
    # 统一在 main() 解析完成后补齐缺省值，这样 --json 放在子命令前后都生效。
    p = argparse.ArgumentParser(add_help=False)
    p.add_argument("--base-url", default=argparse.SUPPRESS, help="服务地址（默认 $DWZ_BASE_URL 或 http://localhost）")
    p.add_argument("--api-key", default=argparse.SUPPRESS, help="API 密钥（默认 $DWZ_API_KEY）")
    p.add_argument("--json", action="store_true", default=argparse.SUPPRESS, help="输出完整 JSON")
    p.add_argument("--timeout", type=float, default=argparse.SUPPRESS, help="请求超时秒数（默认 15）")
    return p


def _apply_defaults(args: argparse.Namespace) -> None:
    defaults = {
        "base_url": os.environ.get("DWZ_BASE_URL", "http://localhost"),
        "api_key": os.environ.get("DWZ_API_KEY", ""),
        "json": os.environ.get("DWZ_CLI_JSON", "") in ("1", "true", "yes"),
        "timeout": 15.0,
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
    p_create.add_argument("--custom", default=None, help="自定义短码（6-8 位 a-z0-5）")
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


def main(argv=None) -> int:
    parser = build_parser()
    args = parser.parse_args(argv)
    _apply_defaults(args)
    if not args.api_key:
        print("错误：缺少 API 密钥，请通过 --api-key 或环境变量 DWZ_API_KEY 提供", file=sys.stderr)
        return 2
    try:
        client = DwzShortUrlClient(args.base_url, args.api_key, timeout=args.timeout)
    except ValueError as exc:
        print("错误：%s" % exc, file=sys.stderr)
        return 2
    try:
        if args.command == "create":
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
            else:
                data = client.analytics_link(args.id)
        else:  # pragma: no cover - argparse enforces required subcommands
            parser.print_help()
            return 2
    except DwzApiError as exc:
        print("错误：%s（HTTP %s%s）" % (exc, exc.status, "" if exc.code is None else ", code=%s" % exc.code), file=sys.stderr)
        return 1
    _emit(data, args.json)
    return 0


if __name__ == "__main__":
    sys.exit(main())
