#!/usr/bin/env bash
# End-to-end smoke test for a running DWZ deployment.
# Usage: BASE_URL=http://localhost:8088 ADMIN_PASSWORD=... bash deploy/smoke_test.sh
# Exits non-zero on the first failed assertion. No jq dependency (python3 only).
set -euo pipefail

BASE="${BASE_URL:-http://localhost:8088}"
ADMIN_USER="${ADMIN_USERNAME:-admin}"
ADMIN_PASS="${ADMIN_PASSWORD:?ADMIN_PASSWORD required}"
JAR="$(mktemp)"
HEADERS="$(mktemp)"
trap 'rm -f "$JAR" "$HEADERS"' EXIT

PASS=0
FAIL=0
ok()   { PASS=$((PASS+1)); printf '  PASS  %s\n' "$1"; }
bad()  { FAIL=$((FAIL+1)); printf '  FAIL  %s\n' "$1"; }
check(){ if [ "$1" = "1" ]; then ok "$2"; else bad "$2"; fi; }

json_get() { python3 -c 'import json,sys;d=json.load(sys.stdin);print(eval("d"+sys.argv[1]))' "$1"; }
http_code() { tail -1 "$HEADERS" | tr -d '\r' | awk '{print $2}'; }

printf '\n== DWZ E2E smoke: %s ==\n' "$BASE"

# 1. Health
code=$(curl -sS -o /tmp/dwz-health.json -D "$HEADERS" "$BASE/health" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "GET /health -> 200"
printf 'health body: %s\n' "$(head -c 200 /tmp/dwz-health.json)"

# 2. Admin login + HttpOnly cookie
login_body=$(printf '{"username":"%s","password":"%s"}' "$ADMIN_USER" "$ADMIN_PASS")
code=$(curl -sS -o /tmp/dwz-login.json -D "$HEADERS" -c "$JAR" \
  -H 'Content-Type: application/json' -X POST "$BASE/admin/api/auth/login" -d "$login_body" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "POST /admin/api/auth/login -> 200"
resp_code=$(json_get "['code']" < /tmp/dwz-login.json)
check "$([ "$resp_code" = 0 ] && echo 1 || echo 0)" "login envelope code == 0"
if grep -qi '^set-cookie: dwz_admin_token=' "$HEADERS"; then
  ok "login sets dwz_admin_token cookie"
  if grep -i '^set-cookie: dwz_admin_token=' "$HEADERS" | grep -qi 'httponly'; then
    ok "admin token cookie is HttpOnly"
  else
    bad "admin token cookie is HttpOnly"
  fi
else
  bad "login sets dwz_admin_token cookie"
fi

# 3. Authenticated /auth/me via cookie (no Authorization header)
code=$(curl -sS -o /tmp/dwz-me.json -D "$HEADERS" -b "$JAR" "$BASE/admin/api/auth/me" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "GET /auth/me with cookie -> 200"
roles=$(json_get "['data']['roles']" < /tmp/dwz-me.json)
case "$roles" in *super_admin*) ok "admin holds super_admin role";; *) bad "admin holds super_admin role";; esac

# 4. New RBAC resources are present in the permission catalog
code=$(curl -sS -o /tmp/dwz-perms.json -D "$HEADERS" -b "$JAR" "$BASE/admin/api/permissions" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "GET /permissions -> 200"
for res in webhooks violations members monitor stats.export; do
  if grep -q "\"resource\":\"$res\"\|\"resource\": \"$res\"" /tmp/dwz-perms.json; then
    ok "permission resource $res seeded"
  elif [ "$res" = "stats.export" ]; then
    if python3 -c 'import json,sys;d=json.load(sys.stdin);sys.exit(0 if any(p.get("resource")=="stats" and p.get("action")=="export" for p in (d.get("data") or [])) else 1)' < /tmp/dwz-perms.json; then
      ok "permission resource $res seeded"
    else
      bad "permission resource $res seeded"
    fi
  else
    bad "permission resource $res seeded"
  fi
done

# 5. Create a short URL via admin API, then follow the redirect
target="https://example.com/smoke-$(date +%s)"
create_body=$(printf '{"url":"%s"}' "$target")
code=$(curl -sS -o /tmp/dwz-create.json -D "$HEADERS" -b "$JAR" \
  -H 'Content-Type: application/json' -X POST "$BASE/admin/api/short-urls" -d "$create_body" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "POST /short-urls -> 200"
uid=$(json_get "['data']['uid']" < /tmp/dwz-create.json 2>/dev/null || true)
if [ -z "$uid" ]; then uid=$(json_get "['data']['code']" < /tmp/dwz-create.json 2>/dev/null || true); fi
if [ -n "$uid" ]; then
  ok "short URL created (uid=$uid)"
  # nginx rewrites /<code> to the Go backend's /r/<code> and also proxies
  # /r/<code> directly (the backend redirects password-unlocked visitors back
  # to /r/<code>, so that path must stay reachable through nginx).
  redirect=$(curl -sS -o /dev/null -D - "$BASE/$uid" | tr -d '\r' | awk 'tolower($1)=="location:"{print $2}' | head -1)
  check "$([ "$redirect" = "$target" ] && echo 1 || echo 0)" "GET /$uid redirects to target"
  r_redirect=$(curl -sS -o /dev/null -D - "$BASE/r/$uid" | tr -d '\r' | awk 'tolower($1)=="location:"{print $2}' | head -1)
  check "$([ "$r_redirect" = "$target" ] && echo 1 || echo 0)" "GET /r/$uid redirects to target"
  # PHP front-end path must also work (config.php has to be readable by php-fpm).
  php_redirect=$(curl -sS -o /dev/null -D - "$BASE/do.php?uid=$uid" | tr -d '\r' | awk 'tolower($1)=="location:"{print $2}' | head -1)
  check "$([ "$php_redirect" = "$target" ] && echo 1 || echo 0)" "GET /do.php?uid=$uid redirects to target"
else
  bad "short URL created (uid extracted)"
fi

# 6. Deep violation scan can be triggered manually
code=$(curl -sS -o /tmp/dwz-scan.json -D "$HEADERS" -b "$JAR" \
  -X POST "$BASE/admin/api/monitor/run-task" -H 'Content-Type: application/json' \
  -d '{"name":"scan_violations_deep"}' -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "POST /monitor/run-task scan_violations_deep -> 200"

# 7. Audit-log cleanup task can be triggered
code=$(curl -sS -o /tmp/dwz-auditclean.json -D "$HEADERS" -b "$JAR" \
  -X POST "$BASE/admin/api/monitor/run-task" -H 'Content-Type: application/json' \
  -d '{"name":"cleanup_audit_logs"}' -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "POST /monitor/run-task cleanup_audit_logs -> 200"

# 8. Stats export returns CSV
code=$(curl -sS -o /tmp/dwz-stats.csv -D "$HEADERS" -b "$JAR" "$BASE/admin/api/stats/export" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "GET /stats/export -> 200"
if head -c 3 /tmp/dwz-stats.csv | od -An -tx1 | grep -q 'ef bb bf'; then
  ok "stats CSV has UTF-8 BOM"
else
  bad "stats CSV has UTF-8 BOM"
fi

# 9. Manual email verification endpoint is routed. A missing route returns an
# nginx HTML 404; a routed-but-absent member returns a JSON 404 from the handler.
curl -sS -o /tmp/dwz-verify.json -D "$HEADERS" -b "$JAR" \
  -X PUT "$BASE/admin/api/members/999999/verify-email" >/dev/null
ctype=$(grep -i '^content-type:' "$HEADERS" | tail -1 | tr -d '\r')
case "$ctype" in *application/json*) ok "PUT /members/:id/verify-email route exists";; *) bad "PUT /members/:id/verify-email route exists";; esac

# 10. Public homepage still serves
code=$(curl -sS -o /dev/null -D "$HEADERS" "$BASE/" -w '%{http_code}')
check "$([ "$code" = 200 ] && echo 1 || echo 0)" "GET / -> 200"

# 11. SPA entry documents must not be heuristically cached (stale index would
# reference deleted hashed chunks after a deploy); hashed assets stay cacheable.
for entry in /admin/ /member/; do
  cc=$(curl -sS -o /dev/null -D - "$BASE$entry" | tr -d '\r' | awk 'tolower($1)=="cache-control:"{print tolower($0)}' | head -1)
  check "$(case "$cc" in *no-cache*|*no-store*) echo 1;; *) echo 0;; esac)" "GET $entry entry HTML no-cache"
done

# 12. Security headers: HSTS only over HTTPS; API responses are never cached and
# carry a request id that matches the error page / access log.
root_headers=$(curl -sS -o /dev/null -D - "$BASE/" | tr -d '\r')
for h in X-Content-Type-Options X-Frame-Options Content-Security-Policy Referrer-Policy Cross-Origin-Opener-Policy X-Permitted-Cross-Domain-Policies; do
  if printf '%s\n' "$root_headers" | grep -qi "^$h:"; then ok "homepage header $h present"; else bad "homepage header $h present"; fi
done
if printf '%s' "$BASE" | grep -q '^https://'; then
  if printf '%s\n' "$root_headers" | grep -qi '^Strict-Transport-Security:'; then ok "HTTPS response sends HSTS"; else bad "HTTPS response sends HSTS"; fi
else
  if printf '%s\n' "$root_headers" | grep -qi '^Strict-Transport-Security:'; then bad "plain HTTP response must not send HSTS"; else ok "plain HTTP response omits HSTS"; fi
fi
api_headers=$(curl -sS -o /dev/null -D - "$BASE/admin/api/auth/me" | tr -d '\r')
if printf '%s\n' "$api_headers" | grep -qiE '^cache-control:.*no-store'; then ok "admin API response Cache-Control: no-store"; else bad "admin API response Cache-Control: no-store"; fi
if printf '%s\n' "$api_headers" | grep -qiE '^x-request-id: [0-9a-f]{32}'; then ok "nginx request id propagated to API response"; else bad "nginx request id propagated to API response"; fi
# 13. P3-3: CSP must not allow inline styles any more; the shared brand CSS is
# whitelisted by hash only, scripts stay self-hosted.
csp=$(printf '%s\n' "$root_headers" | grep -i '^content-security-policy:' | head -1)
if printf '%s' "$csp" | grep -qi "unsafe-inline"; then bad "CSP must not allow unsafe-inline"; else ok "CSP has no unsafe-inline"; fi
if printf '%s' "$csp" | grep -qE "style-src 'self' 'sha256-[A-Za-z0-9+/]{43}='"; then ok "CSP style-src whitelists the shared brand CSS by hash"; else bad "CSP style-src must whitelist brand CSS by hash"; fi
if printf '%s' "$csp" | grep -q "script-src 'self'"; then ok "CSP script-src restricted to 'self'"; else bad "CSP script-src restricted to 'self'"; fi
if printf '%s' "$csp" | grep -q "object-src 'none'"; then ok "CSP object-src none"; else bad "CSP object-src none"; fi

printf '\n== Result: %d passed, %d failed ==\n' "$PASS" "$FAIL"
[ "$FAIL" -eq 0 ]
