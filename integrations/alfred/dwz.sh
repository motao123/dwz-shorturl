#!/bin/bash
# Alfred workflow script: turn a URL (arg or clipboard) into a short link with DWZ ShortURL.
# Requires: curl, jq (brew install jq). Configure DWZ_BASE_URL / DWZ_API_KEY below or via environment.
set -euo pipefail

DWZ_BASE_URL="${DWZ_BASE_URL:-https://s.example.com}"
DWZ_API_KEY="${DWZ_API_KEY:-dwz_replace_me}"

URL="${1:-}"
if [ -z "$URL" ]; then
  URL="$(pbpaste)"
fi
if [ -z "$URL" ]; then
  echo "剪贴板中没有网址"
  exit 1
fi

RESP="$(curl -fsS --max-time 15 -X POST "${DWZ_BASE_URL%/}/public/api/v1/short-urls" \
  -H "Content-Type: application/json" \
  -H "X-API-Key: ${DWZ_API_KEY}" \
  -H "X-DWZ-API-Version: v1" \
  --data "$(jq -cn --arg url "$URL" '{url: $url}')")"

SHORT="$(printf '%s' "$RESP" | jq -r '.data.short_url // empty')"
if [ -z "$SHORT" ]; then
  echo "创建失败：$(printf '%s' "$RESP" | jq -r '.msg // "unknown error"')"
  exit 1
fi
printf '%s' "$SHORT" | pbcopy
echo "已复制短链：$SHORT"
